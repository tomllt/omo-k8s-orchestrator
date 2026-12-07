package api_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/api"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/events"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/store"
)

// H1: the cancel paths take the task version outside their transaction, so a
// concurrent writer can bump the row before the version-locked UPDATE runs.
// A lost race must answer 409 state_conflict and leave no trace: no event
// describing a transition that never happened, no command row, no audit row.

// armCancelVersionRace installs a trigger that bumps the task's version the moment the
// handler inserts its cancel command row. The handler reads the version before opening
// its transaction and inserts the command row before the version-locked UPDATE, so this
// lands the competing write in exactly the window a real dispatcher win would: the UPDATE
// then matches zero rows. The bump is rolled back with the lost transaction.
func armCancelVersionRace(t *testing.T, db *sql.DB, taskID string) {
	t.Helper()
	name := "race_" + taskID
	if _, err := db.Exec(`CREATE TRIGGER ` + name + ` AFTER INSERT ON commands
		WHEN NEW.task_id = '` + taskID + `' AND NEW.type = 'cancel'
		BEGIN UPDATE tasks SET version = version + 1 WHERE id = NEW.task_id; END`); err != nil {
		t.Fatalf("arm version race: %v", err)
	}
}

// assertCancelLeftNoTrace checks the invariants every lost cancel race must keep:
// status and version untouched, no command row, no event, no audit row.
func assertCancelLeftNoTrace(t *testing.T, db *sql.DB, taskID, cmdID, wantStatus string, wantVersion int64) {
	t.Helper()
	var status string
	var version int64
	_ = db.QueryRow(`SELECT status, version FROM tasks WHERE id = ?`, taskID).Scan(&status, &version)
	if status != wantStatus || version != wantVersion {
		t.Fatalf("task must be untouched: status=%s version=%d, want %s/%d", status, version, wantStatus, wantVersion)
	}
	var cmdCount, evCount, auditCount int
	_ = db.QueryRow(`SELECT COUNT(*) FROM commands WHERE id = ?`, cmdID).Scan(&cmdCount)
	_ = db.QueryRow(`SELECT COUNT(*) FROM task_events WHERE task_id = ?`, taskID).Scan(&evCount)
	_ = db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE task_id = ?`, taskID).Scan(&auditCount)
	if cmdCount != 0 || evCount != 0 || auditCount != 0 {
		t.Fatalf("a lost race must leave no trace: commands=%d events=%d audit=%d", cmdCount, evCount, auditCount)
	}
}

// assertStateConflict decodes an error body and demands code state_conflict with
// a message naming the stale version the caller sent.
func assertStateConflict(t *testing.T, body []byte, httpCode int, staleVersion int64) {
	t.Helper()
	if httpCode != http.StatusConflict {
		t.Fatalf("lost race got %d, want 409; body=%s", httpCode, body)
	}
	var out struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decode error body: %v", err)
	}
	if out.Error.Code != "state_conflict" {
		t.Fatalf("error code = %q, want state_conflict; body=%s", out.Error.Code, body)
	}
	if !strings.Contains(out.Error.Message, fmt.Sprint(staleVersion)) {
		t.Fatalf("a lost race must name the stale version %d: msg=%q", staleVersion, out.Error.Message)
	}
}

func TestCancelQueuedLosesVersionRaceWritesNoEvent(t *testing.T) {
	db, srv := newTestPlatform(t)
	seedUser(t, db, "u_h1q", "u_h1q@example.test")
	seedProjectWithMember(t, db, "prj_h1q", "active", 2, "u_h1q", "submitter")
	_, _ = db.Handle.Exec(`INSERT INTO tasks (id, project_id, status, version, template_id, template_version, template_hash) VALUES ('tsk_h1q', 'prj_h1q', 'queued', 3, 't', '1', 'h')`)

	// The dispatcher wins the race inside the handler's window: its version-locked
	// UPDATE then matches zero rows.
	armCancelVersionRace(t, db.Handle, "tsk_h1q")

	rr := doJSON(t, srv, http.MethodPost, "/api/v1/tasks/tsk_h1q/commands", api.Caller{UserID: "u_h1q"}, nil, map[string]any{
		"commandId": "cmd_h1q", "type": "cancel",
	})
	assertStateConflict(t, rr.Body.Bytes(), rr.Code, 3)
	assertCancelLeftNoTrace(t, db.Handle, "tsk_h1q", "cmd_h1q", "queued", 3)
	var unreleased int
	_ = db.Handle.QueryRow(`SELECT COUNT(*) FROM repo_locks WHERE task_id = 'tsk_h1q' AND released_at IS NOT NULL`).Scan(&unreleased)
	if unreleased != 0 {
		t.Fatalf("a lost race must not release repo_locks: released=%d", unreleased)
	}
}

// TestCancelRunningLosesVersionRaceWritesNoEvent covers running -> cancel_requested.
func TestCancelRunningLosesVersionRaceWritesNoEvent(t *testing.T) {
	db, _ := newTestPlatform(t)
	dispatched := 0
	srv := api.NewServer(db.Handle, events.NewBroker(), api.ServerOptions{
		CancelDispatcher: func(_ context.Context, _, _, _ string) error {
			dispatched++
			return nil
		},
	})
	seedUser(t, db, "u_h1r", "u_h1r@example.test")
	seedProjectWithMember(t, db, "prj_h1r", "active", 2, "u_h1r", "submitter")
	_, _ = db.Handle.Exec(`INSERT INTO tasks (id, project_id, status, version, template_id, template_version, template_hash) VALUES ('tsk_h1r', 'prj_h1r', 'running', 5, 't', '1', 'h')`)
	_, _ = db.Handle.Exec(`INSERT INTO attempts (id, task_id, fence, status) VALUES ('att_h1r', 'tsk_h1r', 1, 'active')`)

	armCancelVersionRace(t, db.Handle, "tsk_h1r")

	rr := doJSON(t, srv, http.MethodPost, "/api/v1/tasks/tsk_h1r/commands", api.Caller{UserID: "u_h1r"}, nil, map[string]any{
		"commandId": "cmd_h1r", "type": "cancel",
	})
	assertStateConflict(t, rr.Body.Bytes(), rr.Code, 5)
	if dispatched != 0 {
		t.Fatalf("a cancel that lost the version race must not dispatch: dispatched=%d", dispatched)
	}
	assertCancelLeftNoTrace(t, db.Handle, "tsk_h1r", "cmd_h1r", "running", 5)
}

// TestRejectCancelCommandLosesVersionRaceWritesNoEvent covers the cancel_requested -> running
// revert in RejectCancelAndRevertToRunning. That function reads the version inside its own
// transaction, so the lost race is forced the way the database reports it: a BEFORE UPDATE
// trigger with RAISE(IGNORE) makes the version-locked UPDATE silently match zero rows.
func TestRejectCancelCommandLosesVersionRaceWritesNoEvent(t *testing.T) {
	db, _ := newTestPlatform(t)
	_, _ = db.Handle.Exec(`INSERT INTO projects (id, name, org, trust_domain) VALUES ('prj_h1j', 'P', 'org', 'example.test')`)
	_, _ = db.Handle.Exec(`INSERT INTO tasks (id, project_id, status, version, template_id, template_version, template_hash) VALUES ('tsk_h1j', 'prj_h1j', 'cancel_requested', 2, 't', '1', 'h')`)
	_, _ = db.Handle.Exec(`INSERT INTO attempts (id, task_id, fence, status) VALUES ('att_h1j', 'tsk_h1j', 1, 'active')`)
	_, _ = db.Handle.Exec(`INSERT INTO commands (id, task_id, attempt_id, type, state) VALUES ('cmd_h1j', 'tsk_h1j', 'att_h1j', 'cancel', 'accepted')`)
	if _, err := db.Handle.Exec(`CREATE TRIGGER h1_drop_revert BEFORE UPDATE OF status ON tasks
		WHEN NEW.id = 'tsk_h1j' AND NEW.status = 'running'
		BEGIN SELECT RAISE(IGNORE); END`); err != nil {
		t.Fatalf("create trigger: %v", err)
	}

	err := api.RejectCancelAndRevertToRunning(context.Background(), db.Handle, events.NewBroker(), "cmd_h1j", "turn_committed", true, true)
	if !errors.Is(err, store.ErrVersionConflict) {
		t.Fatalf("a revert that updated zero rows must report store.ErrVersionConflict, got %v", err)
	}

	var taskStatus, cmdState string
	var version int64
	_ = db.Handle.QueryRow(`SELECT status, version FROM tasks WHERE id = 'tsk_h1j'`).Scan(&taskStatus, &version)
	_ = db.Handle.QueryRow(`SELECT state FROM commands WHERE id = 'cmd_h1j'`).Scan(&cmdState)
	var evCount int
	_ = db.Handle.QueryRow(`SELECT COUNT(*) FROM task_events WHERE task_id = 'tsk_h1j'`).Scan(&evCount)
	if taskStatus != "cancel_requested" || version != 2 || cmdState != "accepted" || evCount != 0 {
		t.Fatalf("a lost race must leave no trace: task=%s v=%d cmd=%s events=%d", taskStatus, version, cmdState, evCount)
	}
}

// TestCancelRunningWritesAuditRow: running -> cancel_requested writes an audit_log row with
// action task_cancel_requested (outcome recorded, carrying the commandId) in the same
// transaction as the state change, readable through GET /api/v1/audit.
func TestCancelRunningWritesAuditRow(t *testing.T) {
	db, _ := newTestPlatform(t)
	srv := api.NewServer(db.Handle, events.NewBroker(), api.ServerOptions{
		CancelDispatcher: func(_ context.Context, _, _, _ string) error { return nil },
	})
	seedUser(t, db, "u_h1a", "u_h1a@example.test")
	seedProjectWithMember(t, db, "prj_h1a", "active", 2, "u_h1a", "submitter")
	_, _ = db.Handle.Exec(`INSERT INTO tasks (id, project_id, status, version, template_id, template_version, template_hash) VALUES ('tsk_h1a', 'prj_h1a', 'running', 1, 't', '1', 'h')`)
	_, _ = db.Handle.Exec(`INSERT INTO attempts (id, task_id, fence, status) VALUES ('att_h1a', 'tsk_h1a', 1, 'active')`)

	rr := doJSON(t, srv, http.MethodPost, "/api/v1/tasks/tsk_h1a/commands", api.Caller{UserID: "u_h1a"}, nil, map[string]any{
		"commandId": "cmd_h1a", "type": "cancel",
	})
	if rr.Code != http.StatusAccepted {
		t.Fatalf("cancel running got %d: %s", rr.Code, rr.Body.String())
	}

	var action, outcome, actor, cmdID string
	if err := db.Handle.QueryRow(`SELECT action, outcome, actor, command_id FROM audit_log WHERE task_id = 'tsk_h1a'`).Scan(&action, &outcome, &actor, &cmdID); err != nil {
		t.Fatalf("running cancel must write exactly one audit row: %v", err)
	}
	if action != "task_cancel_requested" || outcome != "recorded" || actor != "u_h1a" || cmdID != "cmd_h1a" {
		t.Fatalf("running cancel must audit action task_cancel_requested: action=%s outcome=%s actor=%s cmd=%s", action, outcome, actor, cmdID)
	}

	rec := doJSON(t, srv, http.MethodGet, "/api/v1/audit?taskId=tsk_h1a", api.Caller{UserID: "admin", IsPlatformAdmin: true}, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("audit query got %d: %s", rec.Code, rec.Body.String())
	}
	var page struct {
		Items []struct {
			TaskID    string         `json:"taskId"`
			Action    string         `json:"action"`
			CommandID string         `json:"commandId"`
			Outcome   string         `json:"outcome"`
			Detail    map[string]any `json:"detail"`
		} `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatalf("decode audit page: %v", err)
	}
	found := false
	for _, it := range page.Items {
		if it.TaskID == "tsk_h1a" && it.Action == "task_cancel_requested" && it.CommandID == "cmd_h1a" && it.Outcome == "recorded" && it.Detail["commandId"] == "cmd_h1a" {
			found = true
		}
	}
	if !found {
		t.Fatalf("GET /api/v1/audit must return the task_cancel_requested row; body=%s", rec.Body.String())
	}
}
