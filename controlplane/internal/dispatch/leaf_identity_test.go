package dispatch_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/dispatch"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/events"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/reconcile"
)

type leafIdentityClient struct {
	*fakePodClient
	calls      []string
	secretName string
	secretData map[string][]byte
	secretErr  error
	deleteErr  error
	mountName  string
}

func (c *leafIdentityClient) CreateSecret(_ context.Context, name, _ string, data map[string][]byte) error {
	c.calls = append(c.calls, "CreateSecret")
	if c.secretErr != nil {
		return c.secretErr
	}
	if c.secretName == name {
		return dispatch.ErrSecretAlreadyExists
	}
	c.secretName, c.secretData = name, data
	return nil
}

func (c *leafIdentityClient) DeleteSecret(_ context.Context, name, _ string) error {
	c.calls = append(c.calls, "DeleteSecret")
	if c.deleteErr != nil {
		return c.deleteErr
	}
	if name == c.secretName {
		c.secretName, c.secretData = "", nil
	}
	return nil
}

func (c *leafIdentityClient) CreatePod(ctx context.Context, spec dispatch.PodSpec) (dispatch.PodRecord, error) {
	c.calls = append(c.calls, "CreatePod")
	c.mountName = spec.LeafIdentitySecretName
	return c.fakePodClient.CreatePod(ctx, spec)
}

func (c *leafIdentityClient) DeletePodByUID(ctx context.Context, name, uid string) error {
	c.calls = append(c.calls, "DeletePod")
	return c.fakePodClient.DeletePodByUID(ctx, name, uid)
}

type testLeafIssuer struct {
	*reconcile.LeafIssuer
	err   error
	first reconcile.LeafBundle
}

func (i *testLeafIssuer) Issue(attemptID string, fence int64) (dispatch.LeafMaterial, error) {
	if i.err != nil {
		return dispatch.LeafMaterial{}, i.err
	}
	b, err := i.IssueUnbound(attemptID, fence)
	if i.first.CertPEM == "" {
		i.first = b
	}
	return dispatch.LeafMaterial{CertPEM: b.CertPEM, LeafKeyPEM: b.LeafKeyPEM, TrustCAPEM: b.TrustCAPEM}, err
}

func TestDispatchCreatesLeafIdentitySecretBeforePodWithoutCAKey(t *testing.T) {
	const taskID, attemptID = "tsk_leaf", "att_INIT_leaf"
	secretFailure := errors.New("secret write failed")
	issuerFailure := errors.New("issuer failed")
	for _, tc := range []struct {
		name        string
		err         error
		lostReceipt bool
		wantCalls   []string
	}{
		{"success", nil, false, []string{"CreateSecret", "CreatePod"}},
		{"secret_failure", secretFailure, false, []string{"CreateSecret"}},
		{"issuer_failure", issuerFailure, false, nil},
		{"recovery_reuses_secret", nil, true, []string{"CreateSecret", "CreatePod", "CreateSecret", "CreatePod"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := seedDispatchDB(t, taskID)
			client := &leafIdentityClient{fakePodClient: newFakePodClient()}
			leafIssuer, err := reconcile.NewLeafIssuer()
			if err != nil {
				t.Fatal(err)
			}
			issuer := &testLeafIssuer{LeafIssuer: leafIssuer}
			if tc.err == secretFailure {
				client.secretErr = tc.err
			} else {
				issuer.err = tc.err
			}
			client.failFirstCreate = tc.lostReceipt
			d := dispatch.NewDispatcher(db.Handle, events.NewBroker(), client, dispatch.WithLeafIdentity(client, issuer))
			ctx := context.Background()
			intent, err := d.CommitLaunchIntent(ctx, taskID, attemptID, "omo-worker:v1")
			if err != nil {
				t.Fatalf("commit intent: %v", err)
			}
			_, err = d.SendCreateOrRecover(ctx, taskID, attemptID)
			if tc.lostReceipt {
				if err == nil {
					t.Fatal("expected the first Pod create response to be lost")
				}
				_, err = d.SendCreateOrRecover(ctx, taskID, attemptID)
			}
			if !slices.Equal(client.calls, tc.wantCalls) {
				t.Errorf("call order = %v, want %v", client.calls, tc.wantCalls)
			}
			if !errors.Is(err, tc.err) {
				t.Fatalf("dispatch error = %v, want %v", err, tc.err)
			}
			if tc.err != nil {
				return
			}
			if client.secretName != "omo-leaf-att-init-leaf" || client.secretName != client.mountName {
				t.Errorf("Secret name = %q, Pod volume secretName = %q", client.secretName, client.mountName)
			}
			caKey := issuer.CAPrivateKeyPEM()
			for key, value := range client.secretData {
				if strings.Contains(string(value), caKey) {
					t.Errorf("Secret field %q leaked the issuing CA private key", key)
				}
			}
			b := issuer.first
			if len(client.secretData) != 3 || string(client.secretData["leaf.crt"]) != b.CertPEM ||
				string(client.secretData["leaf.key"]) != b.LeafKeyPEM || string(client.secretData["ca.crt"]) != b.TrustCAPEM {
				t.Error("Secret does not contain exactly the worker certificate, worker key, and CA trust certificate")
			}
			if err := issuer.Verify(string(client.secretData["leaf.crt"]), attemptID, intent.Fence, ""); err != nil {
				t.Errorf("issued leaf identity does not match the attempt and fence: %v", err)
			}
		})
	}
}

func TestCleanupLatePodRetriesLeafSecretDeletion(t *testing.T) {
	failure := errors.New("secret delete failed")
	client := &leafIdentityClient{fakePodClient: newFakePodClient(), secretName: "omo-leaf-att-late", deleteErr: failure}
	ctx := context.Background()
	d := dispatch.NewDispatcher(nil, nil, client, dispatch.WithLeafIdentity(client, nil))
	pod := dispatch.PodRecord{Name: "worker", UID: "uid", AttemptID: "att_late"}
	client.pods[pod.Name] = pod

	if claimed, err := d.CleanupLatePod(ctx, pod); claimed || !errors.Is(err, failure) {
		t.Fatalf("cleanup after Secret delete error = (%v, %v)", claimed, err)
	}
	client.deleteErr = nil
	if claimed, err := d.CleanupLatePod(ctx, pod); !claimed || err != nil {
		t.Fatalf("cleanup retry = (%v, %v)", claimed, err)
	}
	if claimed, err := d.CleanupLatePod(ctx, pod); claimed || err != nil {
		t.Fatalf("cleanup already claimed = (%v, %v)", claimed, err)
	}
	if client.secretName != "" || len(client.pods) != 0 {
		t.Error("cleanup left the Pod or its leaf Secret")
	}
	if want := []string{"DeletePod", "DeleteSecret", "DeletePod", "DeleteSecret"}; !slices.Equal(client.calls, want) {
		t.Errorf("call order = %v, want %v", client.calls, want)
	}
}
