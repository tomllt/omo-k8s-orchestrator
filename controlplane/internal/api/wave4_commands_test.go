package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/api"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/events"
)

// Task 23: cancelling a queued task via commands atomically cancels with 0 attempts; needs_classification/starting -> 409.
func TestCancelQueuedViaCommand(t *testing.T) {
	db, srv := newTestPlatform(t)
	seedUser(t, db, "u23", "u23@example.test")
	seedProjectWithMember(t, db, "prj_23", "active", 2, "u23", "submitter")
	_, _ = db.Handle.Exec(`INSERT INTO tasks (id, project_id, status, version, template_id, template_version, template_hash) VALUES ('tsk_23_q', 'prj_23', 'queued', 1, 't', '1', 'h')`)
	_, _ = db.Handle.Exec(`INSERT INTO tasks (id, project_id, status, version) VALUES ('tsk_23_nc', 'prj_23', 'needs_classification', 1)`)
	_, _ = db.Handle.Exec(`INSERT INTO tasks (id, project_id, status, version, template_id, template_version, template_hash) VALUES ('tsk_23_st', 'prj_23', 'starting', 1, 't', '1', 'h')`)
	_, _ = db.Handle.Exec(`INSERT INTO repo_locks (project_id, repo_url, task_id) VALUES ('prj_23', 'https://git.example.test/repo.git', 'tsk_23_q')`)

	// needs_classification & starting -> 409 state_conflict, no events.
	for _, tid := range []string{"tsk_23_nc", "tsk_23_st"} {
		rr := doJSON(t, srv, http.MethodPost, "/api/v1/tasks/"+tid+"/commands", api.Caller{UserID: "u23"}, nil, map[string]any{
			"commandId": "cmd_" + tid, "type": "cancel",
		})
		if rr.Code != http.StatusConflict {
			t.Fatalf("cancel %s got %d, want 409; body=%s", tid, rr.Code, rr.Body.String())
		}
	}

	// queued -> cancelled atomically, lease released, audit carries commandId, 0 attempts.
	rr := doJSON(t, srv, http.MethodPost, "/api/v1/tasks/tsk_23_q/commands", api.Caller{UserID: "u23"}, nil, map[string]any{
		"commandId": "cmd_q_1", "type": "cancel",
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("cancel queued got %d: %s", rr.Code, rr.Body.String())
	}
	var status string
	var attCount, unreleased, auditCount, evCount int
	_ = db.Handle.QueryRow(`SELECT status FROM tasks WHERE id = 'tsk_23_q'`).Scan(&status)
	_ = db.Handle.QueryRow(`SELECT COUNT(*) FROM attempts WHERE task_id = 'tsk_23_q'`).Scan(&attCount)
	_ = db.Handle.QueryRow(`SELECT COUNT(*) FROM repo_locks WHERE task_id = 'tsk_23_q' AND released_at IS NULL`).Scan(&unreleased)
	_ = db.Handle.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE task_id = 'tsk_23_q' AND command_id = 'cmd_q_1'`).Scan(&auditCount)
	_ = db.Handle.QueryRow(`SELECT COUNT(*) FROM task_events WHERE task_id = 'tsk_23_q' AND type = 'task_cancelled'`).Scan(&evCount)
	if status != "cancelled" || attCount != 0 || unreleased != 0 || auditCount != 1 || evCount != 1 {
		t.Fatalf("unexpected queued cancel state: status=%s att=%d unreleased=%d audit=%d ev=%d", status, attCount, unreleased, auditCount, evCount)
	}
}

// Task 24: six-state machine enforces 5 signed edges, idempotent commandId replay, 404 unknown task, 403 cross-project.
func TestCommandSixStates(t *testing.T) {
	db, srv := newTestPlatform(t)
	seedUser(t, db, "u24", "u24@example.test")
	seedUser(t, db, "u24_out", "out@example.test")
	seedProjectWithMember(t, db, "prj_24", "active", 2, "u24", "submitter")
	_, _ = db.Handle.Exec(`INSERT INTO tasks (id, project_id, status, version, template_id, template_version, template_hash) VALUES ('tsk_24', 'prj_24', 'running', 1, 't', '1', 'h')`)

	// Unknown task -> 404.
	if rr := doJSON(t, srv, http.MethodPost, "/api/v1/tasks/tsk_unknown/commands", api.Caller{UserID: "u24"}, nil, map[string]any{"commandId": "c0", "type": "ping"}); rr.Code != http.StatusNotFound {
		t.Fatalf("unknown task got %d, want 404", rr.Code)
	}
	// Cross-project non-member -> 403.
	if rr := doJSON(t, srv, http.MethodPost, "/api/v1/tasks/tsk_24/commands", api.Caller{UserID: "u24_out"}, nil, map[string]any{"commandId": "c0", "type": "ping"}); rr.Code != http.StatusForbidden {
		t.Fatalf("cross-project got %d, want 403", rr.Code)
	}

	// Record + replay returns identical receipt.
	rr1 := doJSON(t, srv, http.MethodPost, "/api/v1/tasks/tsk_24/commands", api.Caller{UserID: "u24"}, nil, map[string]any{"commandId": "cmd_24", "type": "ping"})
	rr2 := doJSON(t, srv, http.MethodPost, "/api/v1/tasks/tsk_24/commands", api.Caller{UserID: "u24"}, nil, map[string]any{"commandId": "cmd_24", "type": "ping"})
	if rr1.Code != http.StatusAccepted || rr2.Code != http.StatusOK {
		t.Fatalf("expected 202 then 200, got %d then %d", rr1.Code, rr2.Code)
	}
	var r1, r2 api.CommandReceipt
	_ = json.Unmarshal(rr1.Body.Bytes(), &r1)
	_ = json.Unmarshal(rr2.Body.Bytes(), &r2)
	if r1.CommandID != r2.CommandID || r1.State != r2.State {
		t.Fatalf("a replayed commandId must return the original receipt: %+v vs %+v", r1, r2)
	}

	// Illegal direct edge recorded -> completed must fail.
	if err := api.AdvanceCommandState(context.Background(), db.Handle, nil, "cmd_24", "completed", ""); !errors.Is(err, api.ErrIllegalCommandEdge) {
		t.Fatalf("expected ErrIllegalCommandEdge for recorded->completed, got %v", err)
	}
}

// Task 188: recording appends command_recorded and every valid edge appends its matching frozen event.
func TestCommandStepsEmitSameNamedEvent(t *testing.T) {
	db, srv := newTestPlatform(t)
	seedUser(t, db, "u188", "u188@example.test")
	seedProjectWithMember(t, db, "prj_188", "active", 2, "u188", "submitter")
	_, _ = db.Handle.Exec(`INSERT INTO tasks (id, project_id, status, version, template_id, template_version, template_hash) VALUES ('tsk_188', 'prj_188', 'running', 1, 't', '1', 'h')`)

	rr := doJSON(t, srv, http.MethodPost, "/api/v1/tasks/tsk_188/commands", api.Caller{UserID: "u188"}, nil, map[string]any{"commandId": "cmd_188", "type": "nudge"})
	if rr.Code != http.StatusAccepted {
		t.Fatalf("record command failed: %d", rr.Code)
	}
	ctx := context.Background()
	for _, st := range []string{"accepted", "applied", "completed"} {
		if err := api.AdvanceCommandState(ctx, db.Handle, nil, "cmd_188", st, ""); err != nil {
			t.Fatalf("advance to %s: %v", st, err)
		}
	}

	rows, _ := db.Handle.Query(`SELECT type FROM task_events WHERE task_id = 'tsk_188' ORDER BY cursor ASC`)
	defer rows.Close()
	var types []string
	for rows.Next() {
		var tp string
		_ = rows.Scan(&tp)
		types = append(types, tp)
	}
	want := "command_recorded,command_accepted,command_applied,command_completed"
	if strings.Join(types, ",") != want {
		t.Fatalf("events=%v, want %s", types, want)
	}
}

// Task 101: cancelling a running task enters cancel_requested (not cancelled) and dispatches internal cancel.
func TestCancelRunningRequestsThenWaits(t *testing.T) {
	db, _ := newTestPlatform(t)
	var dispatched atomic.Int32
	srv := api.NewServer(db.Handle, events.NewBroker(), api.ServerOptions{
		CancelDispatcher: func(_ context.Context, _, _, _ string) error {
			dispatched.Add(1)
			return nil
		},
	})
	seedUser(t, db, "u101", "u101@example.test")
	seedProjectWithMember(t, db, "prj_101", "active", 2, "u101", "submitter")
	_, _ = db.Handle.Exec(`INSERT INTO tasks (id, project_id, status, version, template_id, template_version, template_hash) VALUES ('tsk_101', 'prj_101', 'running', 1, 't', '1', 'h')`)
	_, _ = db.Handle.Exec(`INSERT INTO attempts (id, task_id, fence, status) VALUES ('att_101', 'tsk_101', 1, 'active')`)

	rr := doJSON(t, srv, http.MethodPost, "/api/v1/tasks/tsk_101/commands", api.Caller{UserID: "u101"}, nil, map[string]any{"commandId": "cmd_101", "type": "cancel"})
	if rr.Code != http.StatusAccepted {
		t.Fatalf("cancel running got %d: %s", rr.Code, rr.Body.String())
	}
	var st string
	_ = db.Handle.QueryRow(`SELECT status FROM tasks WHERE id = 'tsk_101'`).Scan(&st)
	if st != "cancel_requested" || dispatched.Load() != 1 {
		t.Fatalf("a running task must enter cancel_requested, not cancelled: status=%s dispatched=%d", st, dispatched.Load())
	}
}

func TestCancelDispatchFailureRecordsUnknown(t *testing.T) {
	db, _ := newTestPlatform(t)
	deliveryErr := errors.New("cancel delivery not confirmed")
	srv := api.NewServer(db.Handle, events.NewBroker(), api.ServerOptions{
		CancelDispatcher: func(_ context.Context, taskID, attemptID, commandID string) error {
			if taskID != "tsk_m6" || attemptID != "att_m6" || commandID != "cmd_m6" {
				t.Fatalf("unexpected dispatch binding: %s %s %s", taskID, attemptID, commandID)
			}
			return deliveryErr
		},
	})
	seedUser(t, db, "u_m6", "m6@example.test")
	seedProjectWithMember(t, db, "prj_m6", "active", 2, "u_m6", "submitter")
	for _, stmt := range []string{
		`INSERT INTO tasks (id, project_id, status, version, template_id, template_version, template_hash) VALUES ('tsk_m6', 'prj_m6', 'running', 1, 't', '1', 'h')`,
		`INSERT INTO attempts (id, task_id, fence, status) VALUES ('att_m6', 'tsk_m6', 1, 'active')`,
	} {
		if _, err := db.Handle.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	rr := doJSON(t, srv, http.MethodPost, "/api/v1/tasks/tsk_m6/commands", api.Caller{UserID: "u_m6"}, nil,
		map[string]any{"commandId": "cmd_m6", "type": "cancel"})
	var receipt api.CommandReceipt
	if rr.Code != http.StatusAccepted {
		t.Fatalf("want 202, got %d: %s", rr.Code, rr.Body.String())
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &receipt); err != nil {
		t.Fatal(err)
	}
	if receipt.State != "unknown" || receipt.TaskStatus != "cancel_requested" || receipt.RejectReason != deliveryErr.Error() {
		t.Errorf("want unknown cancel receipt with dispatch error, got %+v", receipt)
	}
	var state, taskState, reason string
	if err := db.Handle.QueryRow(`
		SELECT c.state, t.status, COALESCE(c.reject_reason, '')
		FROM commands c JOIN tasks t ON t.id = c.task_id WHERE c.id = ?`, "cmd_m6").
		Scan(&state, &taskState, &reason); err != nil {
		t.Fatal(err)
	}
	if state != "unknown" || taskState != "cancel_requested" || reason != deliveryErr.Error() {
		t.Errorf("database states = (%s, %s, %q), want (unknown, cancel_requested, %q)", state, taskState, reason, deliveryErr)
	}
	var count int
	if err := db.Handle.QueryRow(`SELECT COUNT(*) FROM task_events WHERE task_id = ? AND type = 'command_unknown'`, "tsk_m6").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Errorf("want one command_unknown event, got %d", count)
	}
}

// Task 190: success evidence arriving during cancel_requested must not produce delivery or callback.
func TestCancelRequestedBlocksDelivery(t *testing.T) {
	db, _ := newTestPlatform(t)
	_, _ = db.Handle.Exec(`INSERT INTO projects (id, name, org, trust_domain) VALUES ('prj_190', 'P190', 'org', 'example.test')`)
	_, _ = db.Handle.Exec(`INSERT INTO tasks (id, project_id, status, version, template_id, template_version, template_hash) VALUES ('tsk_190', 'prj_190', 'cancel_requested', 2, 't', '1', 'h')`)

	if err := api.GuardDeliveryDuringCancel(context.Background(), db.Handle, "tsk_190"); !errors.Is(err, api.ErrCancelRequestedNoDelivery) {
		t.Fatalf("success evidence during cancel_requested must not produce a patch or a delivery callback; got %v", err)
	}
}

// Task 191: cancel_requested blocks any new attempt creation.
func TestCancelRequestedBlocksNewAttempt(t *testing.T) {
	db, _ := newTestPlatform(t)
	_, _ = db.Handle.Exec(`INSERT INTO projects (id, name, org, trust_domain) VALUES ('prj_191', 'P191', 'org', 'example.test')`)
	_, _ = db.Handle.Exec(`INSERT INTO tasks (id, project_id, status, version, template_id, template_version, template_hash) VALUES ('tsk_191', 'prj_191', 'cancel_requested', 2, 't', '1', 'h')`)

	if err := api.GuardNewAttemptDuringCancel(context.Background(), db.Handle, "tsk_191"); !errors.Is(err, api.ErrCancelRequestedNoAttempt) {
		t.Fatalf("a cancellation in progress must not create a new attempt; got %v", err)
	}
}

// Task 102: vanished original UID without aborted observation still converges to cancelled, marks attempt aborted, and releases lease.
func TestCancelConvergesOnUidGoneWithoutAbortObserved(t *testing.T) {
	db, _ := newTestPlatform(t)
	_, _ = db.Handle.Exec(`INSERT INTO projects (id, name, org, trust_domain) VALUES ('prj_102', 'P102', 'org', 'example.test')`)
	_, _ = db.Handle.Exec(`INSERT INTO tasks (id, project_id, status, version, template_id, template_version, template_hash) VALUES ('tsk_102', 'prj_102', 'cancel_requested', 2, 't', '1', 'h')`)
	_, _ = db.Handle.Exec(`INSERT INTO attempts (id, task_id, fence, status, pod_uid) VALUES ('att_102', 'tsk_102', 1, 'active', 'uid-102')`)
	_, _ = db.Handle.Exec(`INSERT INTO repo_locks (project_id, repo_url, task_id) VALUES ('prj_102', 'https://git.example.test/r', 'tsk_102')`)

	// Unconfirmed stop -> stays cancel_requested, lease remains held.
	if err := api.ConvergeCancelOnStopProof(context.Background(), db.Handle, nil, "tsk_102", "att_102", false); !errors.Is(err, api.ErrCancelStopUnconfirmed) {
		t.Fatalf("expected ErrCancelStopUnconfirmed, got %v", err)
	}

	// Confirmed UID gone -> converges to cancelled, attempt aborted, lease released, 1 task_cancelled + 1 attempt_aborted.
	if err := api.ConvergeCancelOnStopProof(context.Background(), db.Handle, events.NewBroker(), "tsk_102", "att_102", true); err != nil {
		t.Fatalf("converge on uid gone: %v", err)
	}
	var taskSt, termReason, attSt string
	var unreleased, cancelEv, abortEv int
	_ = db.Handle.QueryRow(`SELECT status, terminal_reason FROM tasks WHERE id = 'tsk_102'`).Scan(&taskSt, &termReason)
	_ = db.Handle.QueryRow(`SELECT status FROM attempts WHERE id = 'att_102'`).Scan(&attSt)
	_ = db.Handle.QueryRow(`SELECT COUNT(*) FROM repo_locks WHERE task_id = 'tsk_102' AND released_at IS NULL`).Scan(&unreleased)
	_ = db.Handle.QueryRow(`SELECT COUNT(*) FROM task_events WHERE task_id = 'tsk_102' AND type = 'task_cancelled'`).Scan(&cancelEv)
	_ = db.Handle.QueryRow(`SELECT COUNT(*) FROM task_events WHERE task_id = 'tsk_102' AND type = 'attempt_aborted'`).Scan(&abortEv)
	if taskSt != "cancelled" || termReason != "cancelled" || attSt != "aborted" || unreleased != 0 || cancelEv != 1 || abortEv != 1 {
		t.Fatalf("unexpected converged state: task=%s/%s att=%s unreleased=%d cancelEv=%d abortEv=%d", taskSt, termReason, attSt, unreleased, cancelEv, abortEv)
	}
}

// Task 192: failed cleanup during cancel_requested keeps cancel_requested + lease and appends non-transition progress_note.
func TestCleanupFailureIsRecorded(t *testing.T) {
	db, _ := newTestPlatform(t)
	_, _ = db.Handle.Exec(`INSERT INTO projects (id, name, org, trust_domain) VALUES ('prj_192', 'P192', 'org', 'example.test')`)
	_, _ = db.Handle.Exec(`INSERT INTO tasks (id, project_id, status, version, template_id, template_version, template_hash) VALUES ('tsk_192', 'prj_192', 'cancel_requested', 2, 't', '1', 'h')`)
	_, _ = db.Handle.Exec(`INSERT INTO attempts (id, task_id, fence, status) VALUES ('att_192', 'tsk_192', 1, 'active')`)
	_, _ = db.Handle.Exec(`INSERT INTO repo_locks (project_id, repo_url, task_id) VALUES ('prj_192', 'https://git.example.test/r', 'tsk_192')`)

	if err := api.RecordCancelCleanupFailure(context.Background(), db.Handle, nil, "tsk_192", "att_192", "delete_pod", "apiserver timeout token=sk-SECRET123456"); err != nil {
		t.Fatalf("record cleanup failure: %v", err)
	}
	var st, payload string
	var unreleased int
	_ = db.Handle.QueryRow(`SELECT status FROM tasks WHERE id = 'tsk_192'`).Scan(&st)
	_ = db.Handle.QueryRow(`SELECT COUNT(*) FROM repo_locks WHERE task_id = 'tsk_192' AND released_at IS NULL`).Scan(&unreleased)
	_ = db.Handle.QueryRow(`SELECT payload FROM task_events WHERE task_id = 'tsk_192' AND type = 'progress_note' LIMIT 1`).Scan(&payload)
	if st != "cancel_requested" || unreleased != 1 || strings.Contains(payload, `"transition"`) || strings.Contains(payload, "sk-SECRET123456") || !strings.Contains(payload, "delete_pod") {
		t.Fatalf("a failed cleanup must be recorded while the task stays cancel_requested: st=%s unreleased=%d payload=%s", st, unreleased, payload)
	}
}

// Task 103: second cancel while cancel_requested returns 200 noop without second dispatch or transition event.
func TestRepeatedCancelWhileRequestedIsNoop(t *testing.T) {
	db, _ := newTestPlatform(t)
	var dispatched atomic.Int32
	srv := api.NewServer(db.Handle, events.NewBroker(), api.ServerOptions{
		CancelDispatcher: func(_ context.Context, _, _, _ string) error {
			dispatched.Add(1)
			return nil
		},
	})
	seedUser(t, db, "u103", "u103@example.test")
	seedProjectWithMember(t, db, "prj_103", "active", 2, "u103", "submitter")
	_, _ = db.Handle.Exec(`INSERT INTO tasks (id, project_id, status, version, template_id, template_version, template_hash) VALUES ('tsk_103', 'prj_103', 'running', 1, 't', '1', 'h')`)
	_, _ = db.Handle.Exec(`INSERT INTO attempts (id, task_id, fence, status) VALUES ('att_103', 'tsk_103', 1, 'active')`)

	rr1 := doJSON(t, srv, http.MethodPost, "/api/v1/tasks/tsk_103/commands", api.Caller{UserID: "u103"}, nil, map[string]any{"commandId": "cmd_103_a", "type": "cancel"})
	if rr1.Code != http.StatusAccepted {
		t.Fatalf("first cancel got %d", rr1.Code)
	}
	rr2 := doJSON(t, srv, http.MethodPost, "/api/v1/tasks/tsk_103/commands", api.Caller{UserID: "u103"}, nil, map[string]any{"commandId": "cmd_103_b", "type": "cancel"})
	if rr2.Code != http.StatusOK {
		t.Fatalf("second cancel got %d, want 200", rr2.Code)
	}
	var noteCount int
	_ = db.Handle.QueryRow(`SELECT COUNT(*) FROM task_events WHERE task_id = 'tsk_103' AND type = 'progress_note'`).Scan(&noteCount)
	if dispatched.Load() != 1 || noteCount != 1 {
		t.Fatalf("a second cancel while cancel_requested must not dispatch or add a transition event: dispatched=%d notes=%d", dispatched.Load(), noteCount)
	}
}

// Task 178: cancelling a terminal task returns its original state and terminal_reason with zero new events.
func TestCancelTerminalReturnsOriginalState(t *testing.T) {
	db, srv := newTestPlatform(t)
	seedUser(t, db, "u178", "u178@example.test")
	seedProjectWithMember(t, db, "prj_178", "active", 2, "u178", "submitter")
	_, _ = db.Handle.Exec(`INSERT INTO tasks (id, project_id, status, terminal_reason, version, template_id, template_version, template_hash) VALUES ('tsk_178', 'prj_178', 'failed', 'aborted', 3, 't', '1', 'h')`)

	rr := doJSON(t, srv, http.MethodPost, "/api/v1/tasks/tsk_178/commands", api.Caller{UserID: "u178"}, nil, map[string]any{"commandId": "cmd_178", "type": "cancel"})
	if rr.Code != http.StatusOK {
		t.Fatalf("cancel terminal got %d: %s", rr.Code, rr.Body.String())
	}
	var out api.CommandReceipt
	_ = json.Unmarshal(rr.Body.Bytes(), &out)
	var evCount int
	_ = db.Handle.QueryRow(`SELECT COUNT(*) FROM task_events WHERE task_id = 'tsk_178'`).Scan(&evCount)
	if out.TaskStatus != "failed" || out.TerminalReason != "aborted" || evCount != 0 {
		t.Fatalf("cancelling a terminal task must return its original state and start no action: out=%+v ev=%d", out, evCount)
	}
}

// Task 104: applied command past updated_at + CommandConfirmWindow becomes unknown, emits 1 command_unknown, readable via GET.
func TestCommandUnconfirmedBecomesUnknown(t *testing.T) {
	db, srv := newTestPlatform(t)
	seedUser(t, db, "u104", "u104@example.test")
	seedProjectWithMember(t, db, "prj_104", "active", 2, "u104", "submitter")
	_, _ = db.Handle.Exec(`INSERT INTO tasks (id, project_id, status, version, template_id, template_version, template_hash) VALUES ('tsk_104', 'prj_104', 'running', 1, 't', '1', 'h')`)

	oldTime := time.Now().UTC().Add(-(api.CommandConfirmWindow + 10*time.Second)).Format(time.RFC3339Nano)
	_, _ = db.Handle.Exec(`INSERT INTO commands (id, task_id, type, state, recorded_at, updated_at) VALUES ('cmd_104', 'tsk_104', 'nudge', 'applied', ?, ?)`, oldTime, oldTime)

	n, err := api.ReconcileUnconfirmedCommands(context.Background(), db.Handle, nil, time.Now().UTC())
	if err != nil || n != 1 {
		t.Fatalf("an unconfirmed command must reconcile to unknown: n=%d err=%v", n, err)
	}
	rr := doJSON(t, srv, http.MethodGet, "/api/v1/tasks/tsk_104/commands/cmd_104", api.Caller{UserID: "u104"}, nil, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("get command got %d: %s", rr.Code, rr.Body.String())
	}
	var out api.CommandReceipt
	_ = json.Unmarshal(rr.Body.Bytes(), &out)
	var evCount int
	_ = db.Handle.QueryRow(`SELECT COUNT(*) FROM task_events WHERE task_id = 'tsk_104' AND type = 'command_unknown'`).Scan(&evCount)
	if out.State != "unknown" || evCount != 1 {
		t.Fatalf("expected state=unknown and 1 command_unknown event, got %+v ev=%d", out, evCount)
	}
}

// Task 179: Worker rejection moves accepted -> rejected with reason, appends 1 command_rejected, readable receipt.
func TestCommandRejected(t *testing.T) {
	db, srv := newTestPlatform(t)
	seedUser(t, db, "u179", "u179@example.test")
	seedProjectWithMember(t, db, "prj_179", "active", 2, "u179", "submitter")
	_, _ = db.Handle.Exec(`INSERT INTO tasks (id, project_id, status, version, template_id, template_version, template_hash) VALUES ('tsk_179', 'prj_179', 'running', 1, 't', '1', 'h')`)
	_, _ = db.Handle.Exec(`INSERT INTO commands (id, task_id, type, state) VALUES ('cmd_179', 'tsk_179', 'nudge', 'accepted')`)

	if err := api.AdvanceCommandState(context.Background(), db.Handle, nil, "cmd_179", "rejected", "session_busy"); err != nil {
		t.Fatalf("reject command: %v", err)
	}
	rr := doJSON(t, srv, http.MethodGet, "/api/v1/tasks/tsk_179/commands/cmd_179", api.Caller{UserID: "u179"}, nil, nil)
	var out api.CommandReceipt
	_ = json.Unmarshal(rr.Body.Bytes(), &out)
	var evCount int
	_ = db.Handle.QueryRow(`SELECT COUNT(*) FROM task_events WHERE task_id = 'tsk_179' AND type = 'command_rejected'`).Scan(&evCount)
	if out.State != "rejected" || out.RejectReason != "session_busy" || evCount != 1 {
		t.Fatalf("a rejected command must carry its reason: %+v ev=%d", out, evCount)
	}
}

// Task 189: proven rejected cancel reverts cancel_requested -> running in same tx as command_rejected + progress_note(transition).
func TestRejectedCancelRevertsToRunning(t *testing.T) {
	db, _ := newTestPlatform(t)
	_, _ = db.Handle.Exec(`INSERT INTO projects (id, name, org, trust_domain) VALUES ('prj_189', 'P189', 'org', 'example.test')`)
	_, _ = db.Handle.Exec(`INSERT INTO tasks (id, project_id, status, version, template_id, template_version, template_hash) VALUES ('tsk_189', 'prj_189', 'cancel_requested', 2, 't', '1', 'h')`)
	_, _ = db.Handle.Exec(`INSERT INTO attempts (id, task_id, fence, status) VALUES ('att_189', 'tsk_189', 1, 'active')`)
	_, _ = db.Handle.Exec(`INSERT INTO commands (id, task_id, attempt_id, type, state) VALUES ('cmd_189', 'tsk_189', 'att_189', 'cancel', 'accepted')`)

	if err := api.RejectCancelAndRevertToRunning(context.Background(), db.Handle, events.NewBroker(), "cmd_189", "turn_committed", true, true); err != nil {
		t.Fatalf("revert on rejected cancel: %v", err)
	}
	var taskSt, cmdSt, notePayload string
	var rejEv int
	_ = db.Handle.QueryRow(`SELECT status FROM tasks WHERE id = 'tsk_189'`).Scan(&taskSt)
	_ = db.Handle.QueryRow(`SELECT state FROM commands WHERE id = 'cmd_189'`).Scan(&cmdSt)
	_ = db.Handle.QueryRow(`SELECT COUNT(*) FROM task_events WHERE task_id = 'tsk_189' AND type = 'command_rejected'`).Scan(&rejEv)
	_ = db.Handle.QueryRow(`SELECT payload FROM task_events WHERE task_id = 'tsk_189' AND type = 'progress_note' LIMIT 1`).Scan(&notePayload)
	if taskSt != "running" || cmdSt != "rejected" || rejEv != 1 || !strings.Contains(notePayload, `"transition"`) {
		t.Fatalf("a proven rejected cancel must revert the task to running: task=%s cmd=%s rejEv=%d note=%s", taskSt, cmdSt, rejEv, notePayload)
	}
}

// Task 23: a real submission already has its initial attempt (and usually a
// Pod) before the task is cancelled, so the queued cancel must hand that
// attempt to the dispatcher for revocation and cleanup instead of leaving it
// dispatched.
func TestCancelQueuedRevokesDispatchedAttempt(t *testing.T) {
	db, _ := newTestPlatform(t)
	seedUser(t, db, "u23b", "u23b@example.test")
	seedProjectWithMember(t, db, "prj_23b", "active", 2, "u23b", "owner")
	_, _ = db.Handle.Exec(`INSERT INTO tasks (id, project_id, status, version, template_id, template_version, template_hash) VALUES ('tsk_23b', 'prj_23b', 'queued', 1, 't', '1', 'h')`)
	_, _ = db.Handle.Exec(`INSERT INTO attempts (id, task_id, fence, status) VALUES ('att_23b', 'tsk_23b', 1, 'bound')`)

	var gotTask, gotAttempt, gotCmd string
	srv := api.NewServer(db.Handle, events.NewBroker(), api.ServerOptions{
		CancelDispatcher: func(_ context.Context, taskID, attemptID, commandID string) error {
			gotTask, gotAttempt, gotCmd = taskID, attemptID, commandID
			return nil
		},
	})

	rr := doJSON(t, srv, http.MethodPost, "/api/v1/tasks/tsk_23b/commands", api.Caller{UserID: "u23b"}, nil, map[string]any{
		"commandId": "cmd_23b", "type": "cancel",
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("cancel queued got %d: %s", rr.Code, rr.Body.String())
	}
	if gotTask != "tsk_23b" || gotAttempt != "att_23b" || gotCmd != "cmd_23b" {
		t.Fatalf("CancelDispatcher got (%q, %q, %q), want the cancelled task's bound attempt", gotTask, gotAttempt, gotCmd)
	}
	var status string
	_ = db.Handle.QueryRow(`SELECT status FROM tasks WHERE id = 'tsk_23b'`).Scan(&status)
	if status != "cancelled" {
		t.Fatalf("task status = %s, want cancelled", status)
	}
}
