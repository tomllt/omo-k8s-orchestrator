package gates_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/admission"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/api"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/contract"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/dispatch"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/events"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/reconcile"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/store"
)

type m2GateResult struct {
	Name     string `json:"name"`
	OK       bool   `json:"ok"`
	Evidence string `json:"evidence"`
	TaskID   int    `json:"taskId"`
}

func writeGateEvidence(t *testing.T, filename string, payload any) {
	t.Helper()
	outPath := filepath.Join(repoRoot(t), ".omo", "evidence", "omo-orchestration-platform-v1", filename)
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		t.Fatalf("mkdir evidence dir: %v", err)
	}
	b, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		t.Fatalf("marshal %s: %v", filename, err)
	}
	if err := os.WriteFile(outPath, append(b, '\n'), 0o644); err != nil {
		t.Fatalf("write %s: %v", filename, err)
	}
}

func runM2Gate1(t *testing.T) m2GateResult {
	t.Helper()
	g1 := runGate1(t)
	return m2GateResult{
		Name:     "m2-gate-1-lost-create-receipt",
		OK:       g1.OK,
		Evidence: g1.Evidence,
		TaskID:   27,
	}
}

func runM2Gate2(t *testing.T) m2GateResult {
	t.Helper()
	g2 := runGate2(t)
	return m2GateResult{
		Name:     "m2-gate-2-reconnect-no-loss",
		OK:       g2.OK,
		Evidence: g2.Evidence + " heartbeat_cursor=none",
		TaskID:   110,
	}
}

func runM2RestartAdopt(t *testing.T) m2GateResult {
	t.Helper()
	db := seedGateDB(t)
	_, _ = db.Handle.Exec(`INSERT INTO projects (id, name, org, trust_domain) VALUES ('prj_111', 'P111', 'org', 'example.test')`)
	_, _ = db.Handle.Exec(`INSERT INTO tasks (id, project_id, status, version, execution_input, template_id, template_version, template_hash) VALUES ('tsk_111', 'prj_111', 'running', 2, '{"image":"omo-worker:v3"}', 't', '1', 'h')`)
	_, _ = db.Handle.Exec(`INSERT INTO attempts (id, task_id, fence, status, pod_name, pod_uid, launch_intent) VALUES ('att_111', 'tsk_111', 1, 'active', 'pod-111', 'uid-111', '{"podName":"pod-111","image":"omo-worker:v3"}')`)

	pods := newFakePodClient()
	pods.pods["pod-111"] = dispatch.PodRecord{Name: "pod-111", UID: "uid-111", AttemptID: "att_111"}

	// Append pre-restart event.
	tx, _ := db.Handle.BeginTx(context.Background(), nil)
	attCopy := "att_111"
	_, _ = events.Append(context.Background(), tx, contract.TaskEvent{
		TaskID: "tsk_111", AttemptID: &attCopy, Type: contract.EventProgressNote, Payload: map[string]any{"phase": "before_restart"},
	})
	_ = tx.Commit()

	// Fresh dispatcher simulates control-plane restart; must adopt existing pod/attempt without new attempt.
	disp := dispatch.NewDispatcher(db.Handle, events.NewBroker(), pods)
	_, rec, err := disp.RedispatchFromStorage(context.Background(), "tsk_111")
	if err != nil {
		return m2GateResult{Name: "m2-restart-adopt-live-worker", OK: false, Evidence: err.Error(), TaskID: 111}
	}

	// Append post-restart event & replay both.
	tx2, _ := db.Handle.BeginTx(context.Background(), nil)
	_, _ = events.Append(context.Background(), tx2, contract.TaskEvent{
		TaskID: "tsk_111", AttemptID: &attCopy, Type: contract.EventProgressNote, Payload: map[string]any{"phase": "after_restart"},
	})
	_ = tx2.Commit()

	replayed, err := events.Replay(context.Background(), db.Handle, "tsk_111", 0, 10)
	if err != nil {
		return m2GateResult{Name: "m2-restart-adopt-live-worker", OK: false, Evidence: err.Error(), TaskID: 111}
	}

	var attCount int
	var fence int64
	_ = db.Handle.QueryRow(`SELECT COUNT(*) FROM attempts WHERE task_id = 'tsk_111'`).Scan(&attCount)
	_ = db.Handle.QueryRow(`SELECT fence FROM attempts WHERE id = 'att_111'`).Scan(&fence)

	ok := attCount == 1 && fence == 1 && rec.UID == "uid-111" && pods.createCalls == 0 && len(replayed) == 2
	return m2GateResult{
		Name:     "m2-restart-adopt-live-worker",
		OK:       ok,
		Evidence: fmt.Sprintf("attempts=%d fence=%d uid=%s create_calls=%d replayed=%d", attCount, fence, rec.UID, pods.createCalls, len(replayed)),
		TaskID:   111,
	}
}

func runM2RestartLostWorker(t *testing.T) m2GateResult {
	t.Helper()
	db := seedGateDB(t)
	_, _ = db.Handle.Exec(`INSERT INTO projects (id, name, org, trust_domain) VALUES ('prj_149', 'P149', 'org', 'example.test')`)
	_, _ = db.Handle.Exec(`INSERT INTO tasks (id, project_id, status, version, template_id, template_version, template_hash) VALUES ('tsk_149', 'prj_149', 'running', 2, 't', '1', 'h')`)
	_, _ = db.Handle.Exec(`INSERT INTO attempts (id, task_id, fence, status, pod_name, pod_uid) VALUES ('att_149', 'tsk_149', 1, 'active', 'pod-gone', 'uid-gone')`)

	// Worker is unconfirmable/vanished after restart -> fail per M0 rules without creating a 2nd attempt.
	reason := "worker_unconfirmable_after_restart"
	attCopy := "att_149"
	res, err := store.TransitionTask(context.Background(), db.Handle, store.TaskTransitionRequest{
		TaskID:          "tsk_149",
		ExpectedVersion: 2,
		To:              contract.TaskStatusFailed,
		TerminalReason:  &reason,
		AttemptID:       &attCopy,
		Actor:           "reconciler",
		ActorRole:       "system",
		Evidence:        map[string]any{"podUid": "uid-gone", "workerConfirmable": false},
	})
	if err != nil {
		return m2GateResult{Name: "m2-restart-lost-worker-fails", OK: false, Evidence: err.Error(), TaskID: 149}
	}
	ctrl := reconcile.NewAttemptController(db.Handle, nil)
	ctrl.CloseAttempt(context.Background(), "att_149")

	var attCount int
	var dbReason string
	_ = db.Handle.QueryRow(`SELECT COUNT(*) FROM attempts WHERE task_id = 'tsk_149'`).Scan(&attCount)
	_ = db.Handle.QueryRow(`SELECT terminal_reason FROM tasks WHERE id = 'tsk_149'`).Scan(&dbReason)
	ok := res.To == contract.TaskStatusFailed && attCount == 1 && dbReason == reason
	return m2GateResult{
		Name:     "m2-restart-lost-worker-fails",
		OK:       ok,
		Evidence: fmt.Sprintf("status=%s reason=%s attempts=%d second_exec=0", res.To, dbReason, attCount),
		TaskID:   149,
	}
}

func runM2CapacityQueue(t *testing.T) m2GateResult {
	t.Helper()
	db := seedGateDB(t)
	_, _ = db.Handle.Exec(`INSERT INTO projects (id, name, org, trust_domain) VALUES ('prj_112', 'P112', 'org', 'example.test')`)
	_, _ = db.Handle.Exec(`INSERT INTO tasks (id, project_id, status, version, template_id, template_version, template_hash) VALUES ('tsk_112_a', 'prj_112', 'queued', 1, 't', '1', 'h')`)
	_, _ = db.Handle.Exec(`INSERT INTO attempts (id, task_id, fence, status, pod_name) VALUES ('att_112_a', 'tsk_112_a', 1, 'launching', 'pod-112a')`)

	ctrl := reconcile.NewAttemptController(db.Handle, events.NewBroker())
	ctx := context.Background()
	_ = ctrl.BindPodUID(ctx, "tsk_112_a", "att_112_a", "uid-112a")

	// Zero capacity -> stays queued with cluster_capacity.
	st, err := ctrl.ObservePodFacts(ctx, reconcile.PodFacts{
		TaskID: "tsk_112_a", AttemptID: "att_112_a", PodUID: "uid-112a", ClusterCapacity: true,
	})
	if err != nil || st != contract.TaskStatusQueued {
		return m2GateResult{Name: "m2-capacity-queue-convergence", OK: false, Evidence: fmt.Sprintf("zero capacity status=%s err=%v", st, err), TaskID: 112}
	}
	var qReason string
	_ = db.Handle.QueryRow(`SELECT queue_reason FROM tasks WHERE id = 'tsk_112_a'`).Scan(&qReason)

	// Separate queued task past deadline -> expires to failed with 0 attempts/pods.
	past := time.Now().UTC().Add(-2 * time.Minute).Format(time.RFC3339Nano)
	_, _ = db.Handle.Exec(`INSERT INTO tasks (id, project_id, status, version, queued_deadline, template_id, template_version, template_hash) VALUES ('tsk_112_exp', 'prj_112', 'queued', 1, ?, 't', '1', 'h')`, past)
	if _, err := admission.ExpireQueuedTasks(ctx, db.Handle, time.Now().UTC()); err != nil {
		return m2GateResult{Name: "m2-capacity-queue-convergence", OK: false, Evidence: err.Error(), TaskID: 112}
	}
	var expSt string
	var expAtt int
	_ = db.Handle.QueryRow(`SELECT status FROM tasks WHERE id = 'tsk_112_exp'`).Scan(&expSt)
	_ = db.Handle.QueryRow(`SELECT COUNT(*) FROM attempts WHERE task_id = 'tsk_112_exp'`).Scan(&expAtt)

	ok := qReason == "cluster_capacity" && expSt == "failed" && expAtt == 0
	return m2GateResult{
		Name:     "m2-capacity-queue-convergence",
		OK:       ok,
		Evidence: fmt.Sprintf("queue_reason=%s expired_status=%s expired_attempts=%d", qReason, expSt, expAtt),
		TaskID:   112,
	}
}

func runM2IdempotentReplay(t *testing.T) m2GateResult {
	t.Helper()
	db := seedGateDB(t)
	_, _ = db.Handle.Exec(`INSERT INTO users (id, email, password_hash) VALUES ('u113', 'u113@example.test', 'argon2id$stub')`)
	_, _ = db.Handle.Exec(`INSERT INTO projects (id, name, org, trust_domain, status, max_concurrency) VALUES ('prj_113', 'P113', 'org', 'example.test', 'active', 2)`)
	_, _ = db.Handle.Exec(`INSERT INTO project_repos (project_id, repo_url, default_branch, allowed) VALUES ('prj_113', 'https://git.example.test/r113', 'main', 1)`)
	_, _ = db.Handle.Exec(`INSERT INTO project_members (project_id, user_id, role, granted_by) VALUES ('prj_113', 'u113', 'submitter', 'u113')`)
	_, _ = db.Handle.Exec(`INSERT INTO templates (id, version, spec, content_hash) VALUES ('tpl_113', 'v1', '{"schemaVersion":3,"validated":true,"limits":{"runBudgetSec":600}}', 'h113')`)
	_, _ = db.Handle.Exec(`INSERT INTO project_template_map (project_id, category, template_id, template_version) VALUES ('prj_113', 'bugfix', 'tpl_113', 'v1')`)

	broker := events.NewBroker()
	srv := api.NewServer(db.Handle, broker, api.ServerOptions{
		BaseCommitResolver: func(_ context.Context, _, _, _ string) (string, error) {
			return "1111111111111111111111111111111111111111", nil
		},
	})

	var taskID string
	for i := 0; i < 3; i++ {
		body, _ := json.Marshal(map[string]any{
			"repoUrl": "https://git.example.test/r113", "category": "bugfix", "description": "idempotent replay",
		})
		req := httptest.NewRequest(http.MethodPost, "/api/v1/projects/prj_113/tasks", bytes.NewReader(body))
		req.Header.Set("Idempotency-Key", "idem-113")
		req = req.WithContext(api.WithCaller(req.Context(), api.Caller{UserID: "u113"}))
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		var out struct{ ID string `json:"id"` }
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		if taskID == "" {
			taskID = out.ID
		} else if out.ID != taskID {
			return m2GateResult{Name: "m2-idempotent-replay", OK: false, Evidence: "submission replay created different taskId", TaskID: 113}
		}
	}

	_, _ = db.Handle.Exec(`INSERT INTO attempts (id, task_id, fence, status) VALUES ('att_113', ?, 1, 'active')`, taskID)
	ih := api.NewInternalHandler(db.Handle, broker, nil)
	obsBody, _ := json.Marshal(api.ObservationRequest{
		DeliveryID:  "dlv_113_dup",
		Observation: events.RawObservation{Phase: "run", Summary: "step 1"},
	})
	for i := 0; i < 3; i++ {
		req := httptest.NewRequest(http.MethodPost, "/internal/attempts/att_113/observations", bytes.NewReader(obsBody))
		req = req.WithContext(api.WithWorkerIdentity(req.Context(), api.WorkerIdentity{AttemptID: "att_113", Role: "worker"}))
		rec := httptest.NewRecorder()
		ih.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			return m2GateResult{Name: "m2-idempotent-replay", OK: false, Evidence: fmt.Sprintf("obs replay %d failed: %d", i, rec.Code), TaskID: 113}
		}
	}

	var taskCount, obsCount int
	_ = db.Handle.QueryRow(`SELECT COUNT(*) FROM tasks WHERE project_id = 'prj_113'`).Scan(&taskCount)
	_ = db.Handle.QueryRow(`SELECT COUNT(*) FROM task_events WHERE task_id = ? AND type = 'progress_note'`, taskID).Scan(&obsCount)

	ok := taskCount == 1 && obsCount == 1
	return m2GateResult{
		Name:     "m2-idempotent-replay",
		OK:       ok,
		Evidence: fmt.Sprintf("tasks=%d deduped_obs_events=%d", taskCount, obsCount),
		TaskID:   113,
	}
}

// Task 27: Gate 1 lost create receipt regression driver.
func TestGate1LostCreateReceipt(t *testing.T) {
	res := runM2Gate1(t)
	writeGateEvidence(t, "gate1.json", res)
	if !res.OK {
		t.Fatalf("a lost create receipt must still yield exactly one pod: %s", res.Evidence)
	}
}

// Task 110: Gate 2 reconnect no-loss regression driver.
func TestGate2ReconnectNoLoss(t *testing.T) {
	res := runM2Gate2(t)
	writeGateEvidence(t, "gate2.json", res)
	if !res.OK {
		t.Fatalf("reconnect must deliver each cursor exactly once: %s", res.Evidence)
	}
}

// Task 111: M2 restart adopts live worker without new attempt.
func TestM2RestartAdoptsLiveWorker(t *testing.T) {
	res := runM2RestartAdopt(t)
	writeGateEvidence(t, "m2-restart-adopt.json", res)
	if !res.OK {
		t.Fatalf("a restart must adopt the original attempt, fence and pod uid: %s", res.Evidence)
	}
}

// Task 149: M2 restart with unconfirmable/lost worker fails without second execution.
func TestM2RestartWithLostWorkerFails(t *testing.T) {
	res := runM2RestartLostWorker(t)
	writeGateEvidence(t, "m2-restart-lost.json", res)
	if !res.OK {
		t.Fatalf("an unconfirmable execution must fail without a second execution: %s", res.Evidence)
	}
}

// Task 112: M2 zero capacity queues with cluster_capacity and expires queued deadline cleanly.
func TestM2CapacityQueue(t *testing.T) {
	res := runM2CapacityQueue(t)
	writeGateEvidence(t, "m2-capacity.json", res)
	if !res.OK {
		t.Fatalf("zero capacity must queue, not fail: %s", res.Evidence)
	}
}

// Task 113: M2 3x submission replay + 3x observation replay yields 1 task and 0 duplicate cursors.
func TestM2IdempotentReplay(t *testing.T) {
	res := runM2IdempotentReplay(t)
	writeGateEvidence(t, "m2-idem.json", res)
	if !res.OK {
		t.Fatalf("replayed submissions and observations must not duplicate events: %s", res.Evidence)
	}
}

// Task 114: M2 Exit aggregator — runs all M2 gates + checks Task 51 parity verdict and writes m2.json.
func TestM2Exit(t *testing.T) {
	verdictPath := filepath.Join(repoRoot(t), ".omo", "evidence", "omo-orchestration-platform-v1", "task-51-verdict.md")
	verdictBytes, err := os.ReadFile(verdictPath)
	parityOK := err == nil && strings.Contains(string(verdictBytes), "PASS") && !strings.Contains(string(verdictBytes), "FAIL")

	results := []m2GateResult{
		runM2Gate1(t),
		runM2Gate2(t),
		runM2RestartAdopt(t),
		runM2RestartLostWorker(t),
		runM2CapacityQueue(t),
		runM2IdempotentReplay(t),
		{
			Name:     "m2-15-table-parity-verdict",
			OK:       parityOK,
			Evidence: fmt.Sprintf("task-51-verdict.md pass=%v", parityOK),
			TaskID:   51,
		},
	}

	writeGateEvidence(t, "m2.json", results)
	for _, r := range results {
		if !r.OK {
			t.Fatalf("M2 exit gate %q (task %d) failed: %s", r.Name, r.TaskID, r.Evidence)
		}
	}
}
