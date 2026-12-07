package api_test

import (
	"context"
	"errors"
	"testing"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/dispatch"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/events"
)

type countingPodClient struct {
	createCalls int
}

func (c *countingPodClient) CreatePod(_ context.Context, _ dispatch.PodSpec) (dispatch.PodRecord, error) {
	c.createCalls++
	return dispatch.PodRecord{Name: "should-not-create", UID: "uid-bad"}, nil
}
func (c *countingPodClient) GetPod(_ context.Context, _ string) (dispatch.PodRecord, bool, error) {
	return dispatch.PodRecord{}, false, nil
}
func (c *countingPodClient) DeletePodByUID(_ context.Context, _, _ string) error { return nil }

// Task 77: cancellation committed after createSentAt marker but before transport send
// must leave CreatePod requests at zero.
func TestCancelQueuedAfterCreateMarkerBeforeSend(t *testing.T) {
	db, _ := newTestPlatform(t)
	seedUser(t, db, "u1", "u1@example.test")
	seedProjectWithMember(t, db, "prj_77", "active", 2, "u1", "owner")
	_, _ = db.Handle.Exec(`INSERT INTO tasks (id, project_id, status, template_id, template_version, template_hash) VALUES ('tsk_77', 'prj_77', 'queued', 'tpl1', 'v1', 'h1')`)

	pods := &countingPodClient{}
	disp := dispatch.NewDispatcher(db.Handle, events.NewBroker(), pods)
	ctx := context.Background()

	if _, err := disp.CommitLaunchIntent(ctx, "tsk_77", "att_77", "omo-worker:v1"); err != nil {
		t.Fatalf("commit intent: %v", err)
	}
	// Record createSentAt marker ("may have been sent").
	if err := disp.MarkCreateSent(ctx, "att_77"); err != nil {
		t.Fatalf("mark createSentAt: %v", err)
	}
	// Cancellation commits BEFORE transport send.
	if err := disp.RevokeQueuedDispatch(ctx, "tsk_77", "att_77"); err != nil {
		t.Fatalf("revoke queued dispatch: %v", err)
	}
	// Transport send path re-checks inside lock and aborts with zero CreatePod calls.
	_, err := disp.SendCreateOrRecover(ctx, "tsk_77", "att_77")
	if !errors.Is(err, dispatch.ErrDispatchRevoked) {
		t.Fatalf("expected ErrDispatchRevoked, got %v", err)
	}
	if pods.createCalls != 0 {
		t.Fatalf("cancellation committed before transport send must leave create requests at zero: got %d", pods.createCalls)
	}
}
