package kube

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/dispatch"
)

func TestAttemptSecretLifecycleUsesNamespaceAndUIDPreconditions(t *testing.T) {
	const attemptID = "att_init_123"
	const name = "omo-leaf-att-init-123"
	const ns = "/api/v1/namespaces/worker-ns"
	const podPath = ns + "/pods/worker"
	const secretPath = ns + "/secrets/" + name
	data := map[string][]byte{"leaf.crt": []byte("leaf cert"), "leaf.key": []byte("leaf key"), "ca.crt": []byte("public CA cert")}

	// Protect fake Kubernetes state across request handlers.
	var mu sync.Mutex
	var secret secretBody
	podExists := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.Method + " " + r.URL.Path {
		case http.MethodPost + " " + ns + "/secrets":
			if secret.Metadata.UID != "" {
				writeStatus(w, http.StatusConflict, "AlreadyExists", "same secret name")
				return
			}
			if err := json.NewDecoder(r.Body).Decode(&secret); err != nil {
				t.Errorf("decode create body: %v", err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if secret.Kind != "Secret" || secret.APIVersion != "v1" || secret.Type != "Opaque" ||
				secret.Metadata.Name != name || secret.Metadata.Labels["omo.dev/attempt-id"] != attemptID {
				t.Error("create body lacks the expected Secret type or attempt metadata")
			}
			for key, value := range data {
				if string(secret.Data[key]) != string(value) {
					t.Errorf("incorrect encoding of Secret field %q", key)
				}
			}
			secret.Metadata.UID = "secret-uid"
			w.WriteHeader(http.StatusCreated)
		case http.MethodGet + " " + podPath:
			if !podExists {
				writeStatus(w, http.StatusNotFound, "NotFound", "Pod deleted")
				return
			}
			_ = json.NewEncoder(w).Encode(podJSON("worker", "pod-uid", map[string]string{"omo.dev/attempt-id": attemptID}))
		case http.MethodGet + " " + secretPath:
			if secret.Metadata.UID == "" {
				writeStatus(w, http.StatusNotFound, "NotFound", "Secret deleted")
				return
			}
			_ = json.NewEncoder(w).Encode(secret)
		case http.MethodDelete + " " + podPath, http.MethodDelete + " " + secretPath:
			pod := r.URL.Path == podPath
			wantUID := secret.Metadata.UID
			if pod {
				wantUID = "pod-uid"
			}
			var opts deleteOptionsBody
			err := json.NewDecoder(r.Body).Decode(&opts)
			if err != nil || opts.Preconditions == nil || opts.Preconditions.UID != wantUID {
				writeStatus(w, http.StatusConflict, "Conflict", "UID precondition mismatch")
				return
			}
			if pod {
				podExists = false
			} else {
				if podExists {
					t.Error("Secret was deleted before its Pod's UID-conditioned deletion")
				}
				secret = secretBody{}
			}
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	c, err := New(Config{APIServer: srv.URL, Namespace: "worker-ns"})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := c.CreateSecret(ctx, name, attemptID, data); err != nil {
		t.Fatal(err)
	}
	if err := c.CreateSecret(ctx, name, attemptID, data); !errors.Is(err, dispatch.ErrSecretAlreadyExists) {
		t.Fatalf("same-attempt create returned %v, want already exists", err)
	}
	if err := c.CreateSecret(ctx, name, "att-init-123", data); err == nil || errors.Is(err, dispatch.ErrSecretAlreadyExists) {
		t.Fatalf("create with a colliding attempt ID returned %v, want ownership error", err)
	}
	if err := c.DeleteSecret(ctx, name, "att-init-123"); err == nil {
		t.Fatal("deleting another attempt's Secret must fail")
	}
	if err := c.DeletePodByUID(ctx, "worker", "old-uid"); err == nil {
		t.Fatal("deleting a different Pod UID must fail")
	}
	if err := c.DeletePodByUID(ctx, "worker", "pod-uid"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.getAttemptSecret(ctx, name, attemptID); !hasStatus(err, http.StatusNotFound) {
		t.Fatalf("get Secret after Pod deletion = %v, want 404", err)
	}
	if err := c.DeleteSecret(ctx, name, attemptID); err != nil {
		t.Fatalf("delete missing Secret: %v", err)
	}
}
