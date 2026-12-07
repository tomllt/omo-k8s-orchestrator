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

func seedStoreDB(t *testing.T, taskID string, status contract.TaskStatus) *testdb.DB {
	t.Helper()
	db := testdb.NewIsolated(t)
	migPath := filepath.Join("..", "..", "..", "db", "migrations", "sqlite", "0001_init.sql")
	if err := db.ApplyMigrationsFile(migPath); err != nil {
		t.Fatalf("apply migration: %v", err)
	}
	if _, err := db.Handle.Exec(`INSERT INTO projects (id, name, org, trust_domain) VALUES ('prj_st', 'Store', 'org', 'example.test')`); err != nil {
		t.Fatalf("seed project: %v", err)
	}
	if status == contract.TaskStatusNeedsClassification {
		if _, err := db.Handle.Exec(
			`INSERT INTO tasks (id, project_id, status) VALUES (?, 'prj_st', ?)`,
			taskID, string(status),
		); err != nil {
			t.Fatalf("seed task: %v", err)
		}
		return db
	}
	if _, err := db.Handle.Exec(
		`INSERT INTO tasks (id, project_id, status, template_id, template_version, template_hash) VALUES (?, 'prj_st', ?, 'tpl1', 'v1', 'h1')`,
		taskID, string(status),
	); err != nil {
		t.Fatalf("seed task: %v", err)
	}
	return db
}

// Task 56: signed task transition table rejects illegal edges and requires actor + evidence.
func TestTaskEdgesMatchSignedTable(t *testing.T) {
	// Illegal edge queued -> succeeded must be rejected.
	if err := store.ValidateTaskTransition(contract.TaskStatusQueued, contract.TaskStatusSucceeded); !errors.Is(err, store.ErrIllegalTransition) {
		t.Fatalf("queued→succeeded must be rejected: got %v", err)
	}

	// All signed edges from M0 §3 must be accepted.
	signed := [][2]contract.TaskStatus{
		{contract.TaskStatusNeedsClassification, contract.TaskStatusQueued},
		{contract.TaskStatusNeedsClassification, contract.TaskStatusRejected},
		{contract.TaskStatusQueued, contract.TaskStatusStarting},
		{contract.TaskStatusQueued, contract.TaskStatusFailed},
		{contract.TaskStatusQueued, contract.TaskStatusFailedStart},
		{contract.TaskStatusQueued, contract.TaskStatusCancelled},
		{contract.TaskStatusStarting, contract.TaskStatusRunning},
		{contract.TaskStatusStarting, contract.TaskStatusFailedStart},
		{contract.TaskStatusRunning, contract.TaskStatusSucceeded},
		{contract.TaskStatusRunning, contract.TaskStatusFailedVerification},
		{contract.TaskStatusRunning, contract.TaskStatusFailed},
		{contract.TaskStatusRunning, contract.TaskStatusCancelRequested},
		{contract.TaskStatusCancelRequested, contract.TaskStatusCancelled},
		{contract.TaskStatusCancelRequested, contract.TaskStatusRunning},
	}
	for _, edge := range signed {
		if err := store.ValidateTaskTransition(edge[0], edge[1]); err != nil {
			t.Fatalf("signed edge %s→%s rejected: %v", edge[0], edge[1], err)
		}
	}

	// Terminal states have no outgoing edges.
	for _, term := range contract.TerminalTaskStatuses {
		for _, to := range contract.TaskStatuses {
			if err := store.ValidateTaskTransition(term, to); !errors.Is(err, store.ErrIllegalTransition) {
				t.Fatalf("terminal edge %s→%s must be rejected, got %v", term, to, err)
			}
		}
	}
}

// Task 57: attempt edge table accepts signed PRD 9.2 edges and rejects unlisted ones.
func TestAttemptEdges(t *testing.T) {
	if err := store.ValidateAttemptTransition(contract.AttemptStatusBound, contract.AttemptStatus("running")); !errors.Is(err, store.ErrIllegalTransition) {
		t.Fatalf("bound→running must be rejected: got %v", err)
	}
	if err := store.ValidateAttemptTransition(contract.AttemptStatusPlanned, contract.AttemptStatusActive); !errors.Is(err, store.ErrIllegalTransition) {
		t.Fatalf("planned→active must be rejected: got %v", err)
	}

	signed := [][2]contract.AttemptStatus{
		{contract.AttemptStatusPlanned, contract.AttemptStatusLaunching},
		{contract.AttemptStatusPlanned, contract.AttemptStatusSuperseded},
		{contract.AttemptStatusLaunching, contract.AttemptStatusBound},
		{contract.AttemptStatusLaunching, contract.AttemptStatusLaunchFailed},
		{contract.AttemptStatusBound, contract.AttemptStatusActive},
		{contract.AttemptStatusBound, contract.AttemptStatusAbandoned},
		{contract.AttemptStatusActive, contract.AttemptStatusCompleted},
		{contract.AttemptStatusActive, contract.AttemptStatusFailed},
		{contract.AttemptStatusActive, contract.AttemptStatusAborted},
		{contract.AttemptStatusActive, contract.AttemptStatusLost},
	}
	for _, edge := range signed {
		if err := store.ValidateAttemptTransition(edge[0], edge[1]); err != nil {
			t.Fatalf("signed attempt edge %s→%s rejected: %v", edge[0], edge[1], err)
		}
	}
}

// Task 162: signed five command edges are accepted; all other edges are rejected.
func TestCommandEdgeAccepted(t *testing.T) {
	signed := [][2]contract.CommandStatus{
		{contract.CommandStatusRecorded, contract.CommandStatusAccepted},
		{contract.CommandStatusAccepted, contract.CommandStatusApplied},
		{contract.CommandStatusApplied, contract.CommandStatusCompleted},
		{contract.CommandStatusApplied, contract.CommandStatusUnknown},
		{contract.CommandStatusAccepted, contract.CommandStatusRejected},
	}
	for _, edge := range signed {
		if err := store.ValidateCommandTransition(edge[0], edge[1]); err != nil {
			t.Fatalf("%s→%s must be accepted once the signed edges are registered: %v", edge[0], edge[1], err)
		}
	}

	illegal := [][2]contract.CommandStatus{
		{contract.CommandStatusRecorded, contract.CommandStatusCompleted},
		{contract.CommandStatusCompleted, contract.CommandStatusUnknown},
		{contract.CommandStatusRejected, contract.CommandStatusApplied},
		{contract.CommandStatusUnknown, contract.CommandStatusAccepted},
	}
	for _, edge := range illegal {
		if err := store.ValidateCommandTransition(edge[0], edge[1]); !errors.Is(err, store.ErrIllegalTransition) {
			t.Fatalf("illegal command edge %s→%s must be rejected, got %v", edge[0], edge[1], err)
		}
	}
}

// Task 58: monotonic fence allocation and stale fence rejection.
func TestFencePreviousValueCannotWriteCurrentAttempt(t *testing.T) {
	db := seedStoreDB(t, "tsk_f58", contract.TaskStatusQueued)
	ctx := context.Background()

	tx1, err := db.Handle.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin tx1: %v", err)
	}
	f1, err := store.AllocateAttempt(ctx, tx1, "tsk_f58", "att_1")
	if err != nil {
		t.Fatalf("allocate att_1: %v", err)
	}
	f2, err := store.AllocateAttempt(ctx, tx1, "tsk_f58", "att_2")
	if err != nil {
		t.Fatalf("allocate att_2: %v", err)
	}
	if err := tx1.Commit(); err != nil {
		t.Fatalf("commit tx1: %v", err)
	}
	if f1 != 1 || f2 != 2 {
		t.Fatalf("fences = [%d %d], want [1 2]", f1, f2)
	}

	// Using previous fence (f1) against current attempt (att_2) must be rejected.
	tx2, err := db.Handle.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin tx2: %v", err)
	}
	defer tx2.Rollback()

	err = store.TransitionAttemptWithFence(ctx, tx2, "tsk_f58", "att_2", f1, contract.AttemptStatusLaunching)
	if !errors.Is(err, store.ErrStaleFence) {
		t.Fatalf("the previous fence must not authorize a write to the current attempt: got %v", err)
	}

	// Using stale attempt (att_1, f1) when current attempt is att_2 (f2) must also be rejected.
	err = store.TransitionAttemptWithFence(ctx, tx2, "tsk_f58", "att_1", f1, contract.AttemptStatusLaunching)
	if !errors.Is(err, store.ErrStaleFence) {
		t.Fatalf("stale attempt must be rejected: got %v", err)
	}

	// Using current (att_2, f2) succeeds.
	if err := store.TransitionAttemptWithFence(ctx, tx2, "tsk_f58", "att_2", f2, contract.AttemptStatusLaunching); err != nil {
		t.Fatalf("current fence must succeed: %v", err)
	}
}

// Task 59: state + event + audit commit atomically; audit failure rolls back everything.
func TestTransitionEvidenceAuditFailureRollsBack(t *testing.T) {
	db := seedStoreDB(t, "tsk_a59", contract.TaskStatusQueued)
	ctx := context.Background()

	auditProbeErr := errors.New("audit_probe")
	var probeSeen bool

	_, err := store.TransitionTask(ctx, db.Handle, store.TaskTransitionRequest{
		TaskID:          "tsk_a59",
		ExpectedVersion: 0,
		To:              contract.TaskStatusStarting,
		Actor:           "reconciler",
		ActorRole:       "system",
		Evidence:        map[string]any{"podUid": "uid-1", "reason": "image_ready"},
		AuditProbe: func(p store.AuditProbeInput) error {
			if p.Actor == "reconciler" && p.NewVersion == 1 && p.EventCursor == 1 && p.Evidence["podUid"] == "uid-1" {
				probeSeen = true
				return auditProbeErr
			}
			return nil
		},
	})
	if !errors.Is(err, auditProbeErr) {
		t.Fatalf("expected audit_probe error, got %v", err)
	}
	if !probeSeen {
		t.Fatal("audit probe did not receive expected actor/version/cursor/evidence")
	}

	// Verify 0 delta across state, version, cursor, task_events, audit_log.
	var status string
	var version, cursor int64
	if err := db.Handle.QueryRow(`SELECT status, version, last_event_cursor FROM tasks WHERE id = 'tsk_a59'`).Scan(&status, &version, &cursor); err != nil {
		t.Fatalf("read task: %v", err)
	}
	if status != string(contract.TaskStatusQueued) || version != 0 || cursor != 0 {
		t.Fatalf("a failed matching transition audit must roll back state, version, cursor and event: got status=%s version=%d cursor=%d", status, version, cursor)
	}
	var evCount, auditCount int
	_ = db.Handle.QueryRow(`SELECT COUNT(*) FROM task_events WHERE task_id = 'tsk_a59'`).Scan(&evCount)
	_ = db.Handle.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE task_id = 'tsk_a59'`).Scan(&auditCount)
	if evCount != 0 || auditCount != 0 {
		t.Fatalf("expected 0 events and 0 audits after rollback, got ev=%d audit=%d", evCount, auditCount)
	}

	// Now succeed without probe failure and verify all three commit together.
	res, err := store.TransitionTask(ctx, db.Handle, store.TaskTransitionRequest{
		TaskID:          "tsk_a59",
		ExpectedVersion: 0,
		To:              contract.TaskStatusStarting,
		Actor:           "reconciler",
		ActorRole:       "system",
		Evidence:        map[string]any{"podUid": "uid-1", "reason": "image_ready"},
	})
	if err != nil {
		t.Fatalf("transition without probe failed: %v", err)
	}
	if res.NewVersion != 1 || res.Event.Cursor != 1 || res.Event.Type != contract.EventProgressNote {
		t.Fatalf("unexpected transition result: %+v", res)
	}
	_ = db.Handle.QueryRow(`SELECT COUNT(*) FROM task_events WHERE task_id = 'tsk_a59'`).Scan(&evCount)
	_ = db.Handle.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE task_id = 'tsk_a59'`).Scan(&auditCount)
	if evCount != 1 || auditCount != 1 {
		t.Fatalf("expected 1 event and 1 audit after commit, got ev=%d audit=%d", evCount, auditCount)
	}
}

// Task 60: terminal state is immutable; late ref violation writes one deduplicated audit only;
// willRetry / continuation is not stop evidence.
func TestTerminalImmutableLateRefsAuditOnly(t *testing.T) {
	db := seedStoreDB(t, "tsk_t60", contract.TaskStatusSucceeded)
	ctx := context.Background()

	// Attempting a second terminal transition fails with ErrTaskTerminal.
	_, err := store.TransitionTask(ctx, db.Handle, store.TaskTransitionRequest{
		TaskID:          "tsk_t60",
		ExpectedVersion: 0,
		To:              contract.TaskStatusFailed,
		Actor:           "reconciler",
		ActorRole:       "system",
		Evidence:        map[string]any{"reason": "late_error"},
	})
	if !errors.Is(err, store.ErrTaskTerminal) {
		t.Fatalf("terminal task must reject second transition with ErrTaskTerminal, got %v", err)
	}

	// Late refs violation adds exactly one deduplicated audit row without changing status/version/events.
	for i := 0; i < 2; i++ {
		if err := store.RecordLateRefsViolation(ctx, db.Handle, "tsk_t60", "att_60", "reconciler", "system", map[string]any{"ref": "refs/heads/main"}); err != nil {
			t.Fatalf("RecordLateRefsViolation call %d: %v", i+1, err)
		}
	}

	var status string
	var version int64
	if err := db.Handle.QueryRow(`SELECT status, version FROM tasks WHERE id = 'tsk_t60'`).Scan(&status, &version); err != nil {
		t.Fatalf("read task: %v", err)
	}
	if status != string(contract.TaskStatusSucceeded) || version != 0 {
		t.Fatalf("late ref evidence must add one violation audit without replacing the committed terminal result: got status=%s version=%d", status, version)
	}
	var auditCount, evCount int
	_ = db.Handle.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE task_id = 'tsk_t60' AND action = 'delivery_contract_violated'`).Scan(&auditCount)
	_ = db.Handle.QueryRow(`SELECT COUNT(*) FROM task_events WHERE task_id = 'tsk_t60'`).Scan(&evCount)
	if auditCount != 1 || evCount != 0 {
		t.Fatalf("expected 1 deduplicated violation audit and 0 events, got audit=%d ev=%d", auditCount, evCount)
	}

	// willRetry and continuation are NOT stop evidence.
	if store.IsStopEvidence(store.StopEvidence{ObservedStopped: true, WillRetry: true}) {
		t.Fatal("willRetry must not count as stop evidence")
	}
	if store.IsStopEvidence(store.StopEvidence{ObservedStopped: true, ContinuationQueued: true}) {
		t.Fatal("continuation must not count as stop evidence")
	}
	if !store.IsStopEvidence(store.StopEvidence{ObservedStopped: true}) {
		t.Fatal("confirmed stop without retry/continuation must count as stop evidence")
	}
}
