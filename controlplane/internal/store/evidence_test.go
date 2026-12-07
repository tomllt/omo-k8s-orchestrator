package store_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/contract"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/store"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/testdb"
)

func seedEvidenceTask(t *testing.T, taskID, status string) *testdb.DB {
	t.Helper()
	db := testdb.NewIsolated(t)
	migPath := filepath.Join("..", "..", "..", "db", "migrations", "sqlite", "0001_init.sql")
	if err := db.ApplyMigrationsFile(migPath); err != nil {
		t.Fatalf("apply migration: %v", err)
	}
	_, _ = db.Handle.Exec(`INSERT INTO projects (id, name, org, trust_domain) VALUES ('prj_ev', 'Ev', 'org', 'example.test')`)
	_, _ = db.Handle.Exec(`INSERT INTO tasks (id, project_id, status, version, template_id, template_version, template_hash) VALUES (?, 'prj_ev', ?, 1, 'tpl1', 'v1', 'h1')`, taskID, status)
	_, _ = db.Handle.Exec(`INSERT INTO attempts (id, task_id, fence, status) VALUES ('att_ev', ?, 1, 'active')`, taskID)
	return db
}

// Task 17: agent_end alone must not decide success; all 3 proofs must hold simultaneously.
func TestTerminalRequiresEvidence(t *testing.T) {
	db := seedEvidenceTask(t, "tsk_17", "running")
	ctx := context.Background()

	// agent_end alone -> must be rejected.
	if _, err := store.EvaluateAndComplete(ctx, db.Handle, "tsk_17", 1, "att_ev", "reconciler", store.SuccessEvidence{
		AgentEnd: true,
	}); !errors.Is(err, store.ErrInsufficientSuccessEvidence) {
		t.Fatalf("agent_end alone must not decide success, got err=%v", err)
	}

	// Missing artifact check -> rejected.
	if _, err := store.EvaluateAndComplete(ctx, db.Handle, "tsk_17", 1, "att_ev", "reconciler", store.SuccessEvidence{
		AgentEnd:             true,
		ExpectedInputMatched: true,
		ResultSuccess:        true,
		FreshQuiescence:      true,
		ArtifactsVerified:    false,
	}); !errors.Is(err, store.ErrInsufficientSuccessEvidence) {
		t.Fatalf("missing artifact verification must not decide success, got err=%v", err)
	}

	// All 3 proofs present -> succeeds.
	res, err := store.EvaluateAndComplete(ctx, db.Handle, "tsk_17", 1, "att_ev", "reconciler", store.SuccessEvidence{
		AgentEnd:             true,
		ExpectedInputMatched: true,
		ResultSuccess:        true,
		FreshQuiescence:      true,
		ArtifactsVerified:    true,
	})
	if err != nil {
		t.Fatalf("expected completion with full evidence, got %v", err)
	}
	if res.To != contract.TaskStatusSucceeded {
		t.Fatalf("status=%s, want completed", res.To)
	}
}

// Task 94: aborted execution converges to cancelled (from cancel_requested) or failed/aborted (from running), never success; willRetry/resuming must not decide stop.
func TestAbortedNotSuccess(t *testing.T) {
	ctx := context.Background()

	// Case 1: willRetry=true must not transition.
	db1 := seedEvidenceTask(t, "tsk_94a", "running")
	if _, err := store.FinalizeAbortedExecution(ctx, db1.Handle, store.AbortEvidence{
		TaskID:          "tsk_94a",
		ExpectedVersion: 1,
		AttemptID:       "att_ev",
		Actor:           "reconciler",
		ConfirmedStop:   true,
		WillRetry:       true,
		Reason:          "transient",
	}); !errors.Is(err, store.ErrExecutionStillActive) {
		t.Fatalf("willRetry must not decide stop, got err=%v", err)
	}

	// Case 2: running + confirmed stop -> failed (reason aborted).
	res1, err := store.FinalizeAbortedExecution(ctx, db1.Handle, store.AbortEvidence{
		TaskID:          "tsk_94a",
		ExpectedVersion: 1,
		AttemptID:       "att_ev",
		Actor:           "reconciler",
		ConfirmedStop:   true,
		WillRetry:       false,
		Reason:          "worker_aborted",
	})
	if err != nil {
		t.Fatalf("abort running task: %v", err)
	}
	if res1.To != contract.TaskStatusFailed {
		t.Fatalf("an aborted execution must never be success; got %s want failed", res1.To)
	}
	var reason string
	_ = db1.Handle.QueryRow(`SELECT terminal_reason FROM tasks WHERE id = 'tsk_94a'`).Scan(&reason)
	if reason != "aborted" {
		t.Fatalf("terminal_reason=%q, want aborted", reason)
	}

	// Case 3: cancel_requested + confirmed stop -> cancelled.
	db2 := seedEvidenceTask(t, "tsk_94b", "cancel_requested")
	res2, err := store.FinalizeAbortedExecution(ctx, db2.Handle, store.AbortEvidence{
		TaskID:          "tsk_94b",
		ExpectedVersion: 1,
		AttemptID:       "att_ev",
		Actor:           "reconciler",
		ConfirmedStop:   true,
		Reason:          "user_cancel",
	})
	if err != nil {
		t.Fatalf("abort cancel_requested task: %v", err)
	}
	if res2.To != contract.TaskStatusCancelled {
		t.Fatalf("cancel_requested abort got %s, want cancelled", res2.To)
	}
}

// Task 95: delivery requires unchanged refs + all success evidence; changed refs -> failed_verification; late refs on terminal -> audit only.
func TestDeliveryRequiresUnchangedRefs(t *testing.T) {
	ctx := context.Background()
	fullSuccess := store.SuccessEvidence{
		AgentEnd:             true,
		ExpectedInputMatched: true,
		ResultSuccess:        true,
		FreshQuiescence:      true,
		ArtifactsVerified:    true,
	}

	// Case 1: changed refs while still deliverable -> failed_verification.
	db1 := seedEvidenceTask(t, "tsk_95a", "running")
	res, err := store.FinalizeDelivery(ctx, db1.Handle, store.DeliveryCheckInput{
		TaskID:          "tsk_95a",
		ExpectedVersion: 1,
		AttemptID:       "att_ev",
		Actor:           "reconciler",
		Success:         fullSuccess,
		InitialRefsHash: "sha-before",
		FinalRefsHash:   "sha-after-mutated",
	})
	if err != nil {
		t.Fatalf("finalize delivery changed refs: %v", err)
	}
	if res.To != contract.TaskStatusFailedVerification {
		t.Fatalf("changed refs must fail verification while still deliverable; got %s", res.To)
	}

	// Case 2: late refs on already terminal task -> audit only, status unchanged.
	_, err = store.FinalizeDelivery(ctx, db1.Handle, store.DeliveryCheckInput{
		TaskID:          "tsk_95a",
		ExpectedVersion: 2,
		AttemptID:       "att_ev",
		Actor:           "reconciler",
		Success:         fullSuccess,
		InitialRefsHash: "sha-before",
		FinalRefsHash:   "sha-before",
	})
	if !errors.Is(err, store.ErrTaskTerminal) {
		t.Fatalf("expected ErrTaskTerminal for late refs, got %v", err)
	}
	var auditCount int
	_ = db1.Handle.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE task_id = 'tsk_95a' AND action = 'late_refs_observed'`).Scan(&auditCount)
	if auditCount != 1 {
		t.Fatalf("expected 1 late_refs_observed audit entry, got %d", auditCount)
	}

	// Case 3: unchanged refs + all success proofs -> completed.
	db2 := seedEvidenceTask(t, "tsk_95b", "running")
	res2, err := store.FinalizeDelivery(ctx, db2.Handle, store.DeliveryCheckInput{
		TaskID:          "tsk_95b",
		ExpectedVersion: 1,
		AttemptID:       "att_ev",
		Actor:           "reconciler",
		Success:         fullSuccess,
		InitialRefsHash: "sha-same",
		FinalRefsHash:   "sha-same",
	})
	if err != nil {
		t.Fatalf("finalize delivery unchanged refs: %v", err)
	}
	if res2.To != contract.TaskStatusSucceeded {
		t.Fatalf("status=%s, want completed", res2.To)
	}
}
