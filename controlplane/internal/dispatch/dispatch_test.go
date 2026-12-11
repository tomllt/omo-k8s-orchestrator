package dispatch_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/dispatch"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/events"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/testdb"
)

type fakePodClient struct {
	pods            map[string]dispatch.PodRecord
	createCalls     int
	deleteCalls     int
	failFirstCreate bool
	onCreate        func(spec dispatch.PodSpec)
}

func newFakePodClient() *fakePodClient {
	return &fakePodClient{pods: make(map[string]dispatch.PodRecord)}
}

func (f *fakePodClient) CreatePod(_ context.Context, spec dispatch.PodSpec) (dispatch.PodRecord, error) {
	f.createCalls++
	if f.onCreate != nil {
		f.onCreate(spec)
	}
	if _, exists := f.pods[spec.Name]; exists {
		return dispatch.PodRecord{}, dispatch.ErrPodAlreadyExists
	}
	rec := dispatch.PodRecord{
		Name:      spec.Name,
		UID:       "uid-" + spec.Name,
		Labels:    spec.Labels,
		AttemptID: spec.Labels["omo.dev/attempt-id"],
	}
	f.pods[spec.Name] = rec
	if f.failFirstCreate {
		f.failFirstCreate = false
		return dispatch.PodRecord{}, errors.New("simulated lost create receipt")
	}
	return rec, nil
}

func (f *fakePodClient) GetPod(_ context.Context, name string) (dispatch.PodRecord, bool, error) {
	rec, ok := f.pods[name]
	return rec, ok, nil
}

func (f *fakePodClient) DeletePodByUID(_ context.Context, name, uid string) error {
	f.deleteCalls++
	rec, ok := f.pods[name]
	if ok && rec.UID == uid {
		delete(f.pods, name)
	}
	return nil
}

func seedDispatchDB(t *testing.T, taskID string) *testdb.DB {
	t.Helper()
	db := testdb.NewIsolated(t)
	migPath := filepath.Join("..", "..", "..", "db", "migrations", "sqlite", "0001_init.sql")
	if err := db.ApplyMigrationsFile(migPath); err != nil {
		t.Fatalf("apply migration: %v", err)
	}
	_, _ = db.Handle.Exec(`INSERT INTO projects (id, name, org, trust_domain) VALUES ('prj_d', 'Disp', 'org', 'example.test')`)
	_, _ = db.Handle.Exec(`INSERT INTO tasks (id, project_id, status, template_id, template_version, template_hash) VALUES (?, 'prj_d', 'queued', 'tpl1', 'v1', 'h1')`, taskID)
	return db
}

func TestRevokeQueuedDispatchRecordsCancellation(t *testing.T) {
	const taskID, attemptID = "tsk_m4", "att_m4"
	db := seedDispatchDB(t, taskID)
	disp := dispatch.NewDispatcher(db.Handle, events.NewBroker(), newFakePodClient())
	ctx := context.Background()
	if _, err := disp.CommitLaunchIntent(ctx, taskID, attemptID, "omo-worker:v1"); err != nil {
		t.Fatalf("commit intent: %v", err)
	}
	if err := disp.RevokeQueuedDispatch(ctx, taskID, attemptID); err != nil {
		t.Fatalf("revoke dispatch: %v", err)
	}

	var eventCount, auditCount int
	if err := db.Handle.QueryRow(`SELECT COUNT(*) FROM task_events WHERE task_id = ? AND type = 'task_cancelled'`, taskID).Scan(&eventCount); err != nil {
		t.Fatal(err)
	}
	if err := db.Handle.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE task_id = ?`, taskID).Scan(&auditCount); err != nil {
		t.Fatal(err)
	}
	if eventCount != 1 || auditCount != 1 {
		t.Fatalf("revocation recorded %d cancellation events and %d audit rows, want 1 each", eventCount, auditCount)
	}
	var raw, action, outcome string
	var version int64
	if err := db.Handle.QueryRow(`SELECT version FROM tasks WHERE id = ?`, taskID).Scan(&version); err != nil {
		t.Fatal(err)
	}
	if err := db.Handle.QueryRow(`SELECT payload FROM task_events WHERE task_id = ? AND type = 'task_cancelled'`, taskID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var payload struct {
		Reason     string
		Transition struct {
			From, To    string
			TaskVersion int64
		}
	}
	if err := json.Unmarshal([]byte(raw), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Reason != "dispatch_cancelled" || payload.Transition.From != "queued" ||
		payload.Transition.To != "cancelled" || payload.Transition.TaskVersion != version || version != 1 {
		t.Errorf("unexpected cancellation payload %s for task version %d", raw, version)
	}
	if err := db.Handle.QueryRow(`SELECT action, outcome FROM audit_log WHERE task_id = ?`, taskID).Scan(&action, &outcome); err != nil {
		t.Fatal(err)
	}
	if action != "task_cancel_dispatched" || outcome != "completed" {
		t.Errorf("audit action/outcome = %s/%s, want task_cancel_dispatched/completed", action, outcome)
	}
}

// H1: when the task already left 'queued' (the cancel command won the race), revocation
// must not report a task transition it did not perform: it returns ErrStateConflict, keeps
// the task untouched, and still revokes the attempt so the launch stays blocked.
func TestRevokeQueuedDispatchLostRaceReturnsStateConflict(t *testing.T) {
	db := seedDispatchDB(t, "tsk_h1")
	pods := newFakePodClient()
	disp := dispatch.NewDispatcher(db.Handle, events.NewBroker(), pods)
	ctx := context.Background()
	if _, err := disp.CommitLaunchIntent(ctx, "tsk_h1", "att_h1", "omo-worker:v1"); err != nil {
		t.Fatalf("commit intent: %v", err)
	}
	if _, err := db.Handle.Exec(`UPDATE tasks SET status = 'cancelled', version = 1 WHERE id = 'tsk_h1'`); err != nil {
		t.Fatalf("cancel task: %v", err)
	}

	err := disp.RevokeQueuedDispatch(ctx, "tsk_h1", "att_h1")
	if !errors.Is(err, dispatch.ErrStateConflict) {
		t.Fatalf("a lost race must return ErrStateConflict, got %v", err)
	}
	var taskStatus, attStatus string
	var version int64
	var termReason sql.NullString
	if err := db.Handle.QueryRow(`SELECT status, terminal_reason, version FROM tasks WHERE id = 'tsk_h1'`).Scan(&taskStatus, &termReason, &version); err != nil {
		t.Fatalf("load task: %v", err)
	}
	_ = db.Handle.QueryRow(`SELECT status FROM attempts WHERE id = 'att_h1'`).Scan(&attStatus)
	if taskStatus != "cancelled" || termReason.Valid || version != 1 || attStatus != "launch_failed" {
		t.Fatalf("lost race must leave the task to the winner and revoke the attempt: task=%s/%s v=%d att=%s", taskStatus, termReason.String, version, attStatus)
	}
	if _, err := disp.SendCreateOrRecover(ctx, "tsk_h1", "att_h1"); !errors.Is(err, dispatch.ErrDispatchRevoked) {
		t.Fatalf("revoked attempt must never be sent: %v", err)
	}
	if pods.createCalls != 0 {
		t.Fatalf("create requests = %d, want 0", pods.createCalls)
	}
	var eventCount, auditCount int
	if err := db.Handle.QueryRow(`SELECT COUNT(*) FROM task_events WHERE task_id = 'tsk_h1'`).Scan(&eventCount); err != nil {
		t.Fatal(err)
	}
	if err := db.Handle.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE task_id = 'tsk_h1'`).Scan(&auditCount); err != nil {
		t.Fatal(err)
	}
	if eventCount != 1 || auditCount != 0 {
		t.Fatalf("lost race must leave only the launch-intent event and no audit rows: events=%d, audit=%d", eventCount, auditCount)
	}
}

// Task 12: attempt + fence + launch_intent + attempt_launching are committed BEFORE any create request.
func TestAdmissionCommitsIntentBeforeCreate(t *testing.T) {
	db := seedDispatchDB(t, "tsk_d12")
	pods := newFakePodClient()
	var committedBeforeCreate bool
	pods.onCreate = func(_ dispatch.PodSpec) {
		var status, intent string
		if err := db.Handle.QueryRow(`SELECT status, launch_intent FROM attempts WHERE id = 'att_d12'`).Scan(&status, &intent); err == nil && status == "launching" && intent != "" {
			committedBeforeCreate = true
		}
	}

	disp := dispatch.NewDispatcher(db.Handle, events.NewBroker(), pods)
	ctx := context.Background()
	if _, err := disp.CommitLaunchIntent(ctx, "tsk_d12", "att_d12", "omo-worker:v1"); err != nil {
		t.Fatalf("commit intent: %v", err)
	}
	if _, err := disp.SendCreateOrRecover(ctx, "tsk_d12", "att_d12"); err != nil {
		t.Fatalf("send create: %v", err)
	}
	if !committedBeforeCreate {
		t.Fatal("an attempt must be committed before any create request")
	}
}

// Task 13: hardened Pod spec derived from attempt identity.
func TestPodSpecHardened(t *testing.T) {
	spec := dispatch.BuildHardenedPodSpec(dispatch.PodSpecInput{
		TaskID:    "tsk_13",
		AttemptID: "att_13_long_identifier",
		Fence:     1,
		Image:     "omo-worker@sha256:abc",
	})
	if len(spec.Name) == 0 || len(spec.Name) > 63 {
		t.Fatalf("pod name length out of bounds: %q (%d)", spec.Name, len(spec.Name))
	}
	if spec.AutomountServiceAccountToken {
		t.Fatal("automountServiceAccountToken must be false")
	}
	if !spec.RunAsNonRoot || !spec.ReadOnlyRootFilesystem {
		t.Fatalf("security context not hardened: nonRoot=%v roRoot=%v", spec.RunAsNonRoot, spec.ReadOnlyRootFilesystem)
	}
	if spec.Env["SENPI_RPC_REQUIRE_TOKEN"] != "1" {
		t.Fatalf("SENPI_RPC_REQUIRE_TOKEN must be 1, got %q", spec.Env["SENPI_RPC_REQUIRE_TOKEN"])
	}
	// Deterministic naming.
	spec2 := dispatch.BuildHardenedPodSpec(dispatch.PodSpecInput{
		TaskID:    "tsk_13",
		AttemptID: "att_13_long_identifier",
		Fence:     1,
		Image:     "omo-worker@sha256:abc",
	})
	if spec.Name != spec2.Name {
		t.Fatalf("pod name not deterministic: %q != %q", spec.Name, spec2.Name)
	}
}

// Task 78: crash recovery after lost create receipt leaves exactly one Pod and binds its UID.
func TestSameNameRecovery(t *testing.T) {
	db := seedDispatchDB(t, "tsk_d78")
	pods := newFakePodClient()
	pods.failFirstCreate = true // Pod is created in cluster, but receipt is lost!

	disp := dispatch.NewDispatcher(db.Handle, events.NewBroker(), pods)
	ctx := context.Background()
	if _, err := disp.CommitLaunchIntent(ctx, "tsk_d78", "att_d78", "omo-worker:v1"); err != nil {
		t.Fatalf("commit intent: %v", err)
	}
	// First send fails (lost receipt), Pod exists in cluster.
	if _, err := disp.SendCreateOrRecover(ctx, "tsk_d78", "att_d78"); err == nil {
		t.Fatal("expected simulated lost receipt error")
	}
	// Crash recovery resends with same deterministic name -> claims existing Pod, 1 Pod total!
	rec, err := disp.SendCreateOrRecover(ctx, "tsk_d78", "att_d78")
	if err != nil {
		t.Fatalf("recovery failed: %v", err)
	}
	if len(pods.pods) != 1 {
		t.Fatalf("crash recovery must leave exactly one pod for the attempt: got %d", len(pods.pods))
	}
	var boundUID string
	_ = db.Handle.QueryRow(`SELECT pod_uid FROM attempts WHERE id = 'att_d78'`).Scan(&boundUID)
	if boundUID != rec.UID {
		t.Fatalf("bound pod_uid = %q, want %q", boundUID, rec.UID)
	}
}

// Task 171: late/revoked Pod is claimed once and deleted without execution or new attempt.
func TestLateCreateCleanup(t *testing.T) {
	db := seedDispatchDB(t, "tsk_d171")
	pods := newFakePodClient()
	disp := dispatch.NewDispatcher(db.Handle, events.NewBroker(), pods)
	ctx := context.Background()

	latePod := dispatch.PodRecord{Name: "omo-w-late-1", UID: "uid-late-1"}
	pods.pods[latePod.Name] = latePod

	c1, err := disp.CleanupLatePod(ctx, latePod)
	if err != nil || !c1 {
		t.Fatalf("first claim must succeed: c1=%v err=%v", c1, err)
	}
	c2, err := disp.CleanupLatePod(ctx, latePod)
	if err != nil || c2 {
		t.Fatalf("a late pod must be claimed once and cleaned without execution: second claim=%v err=%v", c2, err)
	}
	if pods.deleteCalls != 1 || len(pods.pods) != 0 {
		t.Fatalf("expected 1 delete call and 0 remaining pods, got calls=%d pods=%d", pods.deleteCalls, len(pods.pods))
	}
}

// Task 79: egress allowlist permits only signed targets and denies unlisted targets.
func TestEgressPolicy(t *testing.T) {
	pol := dispatch.DefaultWorkerEgressPolicy("git.example.test", "minio.omo-system.svc", "controld.omo-system.svc")
	if !pol.Allows("omo-model-proxy.omo-system.svc", 8443) {
		t.Fatal("model proxy must be allowed")
	}
	if !pol.Allows("kube-dns.kube-system.svc", 53) {
		t.Fatal("DNS must be allowed")
	}
	if pol.Allows("evil.internet.example", 443) {
		t.Fatal("an unlisted egress target must be denied")
	}
	if pol.Allows("169.254.169.254", 80) {
		t.Fatal("cloud metadata endpoint must be denied")
	}
}

// Task 23: a queued task whose dispatch already created a Pod is the normal
// real-entry case, because dispatch runs right after the 202. Cancelling it
// must fence the bound attempt and delete that Pod by UID, not leave a Worker
// running for a task nobody can observe.
func TestRevokeQueuedDispatchCleansUpBoundPod(t *testing.T) {
	const taskID, attemptID = "tsk_q_pod", "att_q_pod"
	db := seedDispatchDB(t, taskID)
	pods := newFakePodClient()
	disp := dispatch.NewDispatcher(db.Handle, events.NewBroker(), pods)
	ctx := context.Background()

	if _, err := disp.CommitLaunchIntent(ctx, taskID, attemptID, "omo-worker:v1"); err != nil {
		t.Fatalf("commit intent: %v", err)
	}
	rec, err := disp.SendCreateOrRecover(ctx, taskID, attemptID)
	if err != nil {
		t.Fatalf("create pod: %v", err)
	}
	if rec.Name == "" || rec.UID == "" || pods.createCalls != 1 {
		t.Fatalf("create result = %+v, calls = %d; want one bound pod", rec, pods.createCalls)
	}

	if err := disp.RevokeQueuedDispatch(ctx, taskID, attemptID); err != nil {
		t.Fatalf("revoke bound queued dispatch: %v", err)
	}

	var taskStatus, attemptStatus string
	if err := db.Handle.QueryRow(`SELECT status FROM tasks WHERE id = ?`, taskID).Scan(&taskStatus); err != nil {
		t.Fatal(err)
	}
	if err := db.Handle.QueryRow(`SELECT status FROM attempts WHERE id = ?`, attemptID).Scan(&attemptStatus); err != nil {
		t.Fatal(err)
	}
	if taskStatus != "cancelled" || attemptStatus != "abandoned" {
		t.Fatalf("cancel of a bound attempt = task %s / attempt %s, want cancelled / abandoned", taskStatus, attemptStatus)
	}
	if pods.deleteCalls != 1 {
		t.Fatalf("delete calls = %d, want the dispatched pod removed once", pods.deleteCalls)
	}
	if _, exists := pods.pods[rec.Name]; exists {
		t.Fatalf("pod %s still exists after the queued cancel", rec.Name)
	}
	var cancelEvents int
	if err := db.Handle.QueryRow(`SELECT COUNT(*) FROM task_events WHERE task_id = ? AND type = 'task_cancelled'`, taskID).Scan(&cancelEvents); err != nil {
		t.Fatal(err)
	}
	if cancelEvents != 1 {
		t.Fatalf("task_cancelled events = %d, want exactly one", cancelEvents)
	}
}

// A cancel that commits between the last pre-create guard and the Pod binding
// leaves a Pod no attempt owns; dispatch must delete it with its UID instead of
// leaking a running Worker.
func TestLatePodAfterCancelIsDeleted(t *testing.T) {
	const taskID, attemptID = "tsk_late", "att_late"
	db := seedDispatchDB(t, taskID)
	pods := newFakePodClient()
	pods.onCreate = func(_ dispatch.PodSpec) {
		_, _ = db.Handle.Exec(`UPDATE tasks SET status = 'cancelled', version = version + 1 WHERE id = ?`, taskID)
	}
	disp := dispatch.NewDispatcher(db.Handle, events.NewBroker(), pods)
	ctx := context.Background()
	if _, err := disp.CommitLaunchIntent(ctx, taskID, attemptID, "omo-worker:v1"); err != nil {
		t.Fatalf("commit intent: %v", err)
	}
	if _, err := disp.SendCreateOrRecover(ctx, taskID, attemptID); err == nil {
		t.Fatal("binding a cancelled attempt must fail")
	}
	if len(pods.pods) != 0 {
		t.Fatalf("late Pod must be deleted, still present: %v", pods.pods)
	}
	if pods.deleteCalls != 1 {
		t.Fatalf("delete calls = %d, want 1", pods.deleteCalls)
	}
}
