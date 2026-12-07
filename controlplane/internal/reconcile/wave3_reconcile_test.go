package reconcile_test

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/contract"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/events"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/reconcile"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/testdb"
)

func seedWave3ReconcileDB(t *testing.T, taskID, attemptID, taskStatus string) *testdb.DB {
	t.Helper()
	db := testdb.NewIsolated(t)
	migPath := filepath.Join("..", "..", "..", "db", "migrations", "sqlite", "0001_init.sql")
	if err := db.ApplyMigrationsFile(migPath); err != nil {
		t.Fatalf("apply migration: %v", err)
	}
	_, _ = db.Handle.Exec(`INSERT INTO projects (id, name, org, trust_domain) VALUES ('prj_r3', 'R3', 'org', 'example.test')`)
	_, _ = db.Handle.Exec(`INSERT INTO tasks (id, project_id, status, version, template_id, template_version, template_hash) VALUES (?, 'prj_r3', ?, 1, 'tpl1', 'v1', 'h1')`, taskID, taskStatus)
	_, _ = db.Handle.Exec(`INSERT INTO attempts (id, task_id, fence, status, pod_name) VALUES (?, ?, 1, 'launching', 'pod-r3')`, attemptID, taskID)
	return db
}

// Task 16: ready pod without an execution receipt moves queued->starting and never sets run_deadline.
func TestReadyPodIsNotExecutionReceipt(t *testing.T) {
	db := seedWave3ReconcileDB(t, "tsk_16", "att_16", "queued")
	ctrl := reconcile.NewAttemptController(db.Handle, events.NewBroker())
	ctx := context.Background()

	if err := ctrl.BindPodUID(ctx, "tsk_16", "att_16", "uid-16"); err != nil {
		t.Fatalf("bind uid: %v", err)
	}

	// Scheduled-only must remain queued.
	st, err := ctrl.ObservePodFacts(ctx, reconcile.PodFacts{
		TaskID: "tsk_16", AttemptID: "att_16", PodUID: "uid-16", Scheduled: true,
	})
	if err != nil || st != contract.TaskStatusQueued {
		t.Fatalf("scheduled-only should stay queued, got st=%s err=%v", st, err)
	}

	// ContainerReady advances queued -> starting, NOT running, and run_deadline stays NULL.
	st, err = ctrl.ObservePodFacts(ctx, reconcile.PodFacts{
		TaskID: "tsk_16", AttemptID: "att_16", PodUID: "uid-16", Scheduled: true, ImageReady: true, ContainerReady: true,
	})
	if err != nil || st != contract.TaskStatusStarting {
		t.Fatalf("ready pod without an execution receipt must stay starting, got st=%s err=%v", st, err)
	}
	var runDeadline sql.NullString
	_ = db.Handle.QueryRow(`SELECT run_deadline FROM attempts WHERE id = 'att_16'`).Scan(&runDeadline)
	if runDeadline.Valid && runDeadline.String != "" {
		t.Fatalf("ready pod without an execution receipt must have no run deadline, got %q", runDeadline.String)
	}
}

// Task 88: binds UID and advances attempt_bound without task transition; stale UID rejected with audit.
func TestBindUIDAndRejectStale(t *testing.T) {
	db := seedWave3ReconcileDB(t, "tsk_88", "att_88", "queued")
	ctrl := reconcile.NewAttemptController(db.Handle, events.NewBroker())
	ctx := context.Background()

	if err := ctrl.BindPodUID(ctx, "tsk_88", "att_88", "uid-real"); err != nil {
		t.Fatalf("bind real uid: %v", err)
	}
	var taskStatus, attStatus string
	_ = db.Handle.QueryRow(`SELECT status FROM tasks WHERE id = 'tsk_88'`).Scan(&taskStatus)
	_ = db.Handle.QueryRow(`SELECT status FROM attempts WHERE id = 'att_88'`).Scan(&attStatus)
	if taskStatus != "queued" || attStatus != "bound" {
		t.Fatalf("expected task=queued attempt=bound, got task=%s attempt=%s", taskStatus, attStatus)
	}

	// Stale UID must be rejected with stale_observation audit.
	if err := ctrl.BindPodUID(ctx, "tsk_88", "att_88", "uid-stale"); !errors.Is(err, reconcile.ErrStalePodUID) {
		t.Fatalf("a stale pod uid must be rejected, got err=%v", err)
	}
	var auditCount int
	_ = db.Handle.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE task_id = 'tsk_88' AND action = 'stale_observation'`).Scan(&auditCount)
	if auditCount != 1 {
		t.Fatalf("expected 1 stale_observation audit row, got %d", auditCount)
	}
}

// Task 89: leaf identity issuer issues, renews, and revokes attempt-scoped certs without leaking CA private key.
func TestLeafIdentityScope(t *testing.T) {
	issuer, err := reconcile.NewLeafIssuer()
	if err != nil {
		t.Fatalf("new issuer: %v", err)
	}
	bundle, err := issuer.Issue("att_89", 1, "uid-89", 5*time.Minute)
	if err != nil {
		t.Fatalf("issue leaf: %v", err)
	}

	// Pod bundle must NOT contain issuing CA private key.
	caKeyPEM := issuer.CAPrivateKeyPEM()
	if strings.Contains(bundle.LeafKeyPEM, caKeyPEM) || strings.Contains(bundle.TrustCAPEM, "PRIVATE KEY") {
		t.Fatal("a pod must not receive the issuing private key")
	}
	if err := issuer.Verify(bundle.CertPEM, "att_89", 1, "uid-89"); err != nil {
		t.Fatalf("verify valid leaf: %v", err)
	}
	if err := issuer.Verify(bundle.CertPEM, "att_other", 1, "uid-89"); err == nil {
		t.Fatal("leaf cert must not verify for another attempt")
	}

	// Renew yields new serial; revoking old serial fails verification of old cert while new cert remains valid.
	renewed, err := issuer.Renew("att_89", 5*time.Minute)
	if err != nil {
		t.Fatalf("renew leaf: %v", err)
	}
	if renewed.Serial == bundle.Serial {
		t.Fatal("renewed leaf must have a distinct serial")
	}
	issuer.Revoke(bundle.Serial)
	if err := issuer.Verify(bundle.CertPEM, "att_89", 1, "uid-89"); err == nil {
		t.Fatal("revoked leaf cert must fail verification")
	}
	if err := issuer.Verify(renewed.CertPEM, "att_89", 1, "uid-89"); err != nil {
		t.Fatalf("renewed leaf cert should remain valid: %v", err)
	}
}

// Task 90: cluster capacity shortage sets cluster_capacity, clears when resolved, emits reason-change events.
func TestCapacityReason(t *testing.T) {
	db := seedWave3ReconcileDB(t, "tsk_90", "att_90", "queued")
	ctrl := reconcile.NewAttemptController(db.Handle, events.NewBroker())
	ctx := context.Background()
	_ = ctrl.BindPodUID(ctx, "tsk_90", "att_90", "uid-90")

	if _, err := ctrl.ObservePodFacts(ctx, reconcile.PodFacts{
		TaskID: "tsk_90", AttemptID: "att_90", PodUID: "uid-90", ClusterCapacity: true,
	}); err != nil {
		t.Fatalf("observe capacity shortage: %v", err)
	}
	var reason sql.NullString
	_ = db.Handle.QueryRow(`SELECT queue_reason FROM tasks WHERE id = 'tsk_90'`).Scan(&reason)
	if reason.String != "cluster_capacity" {
		t.Fatalf("insufficient cluster capacity must queue with cluster_capacity, got %q", reason.String)
	}

	// Clear capacity shortage.
	if _, err := ctrl.ObservePodFacts(ctx, reconcile.PodFacts{
		TaskID: "tsk_90", AttemptID: "att_90", PodUID: "uid-90", Scheduled: true,
	}); err != nil {
		t.Fatalf("observe capacity cleared: %v", err)
	}
	_ = db.Handle.QueryRow(`SELECT queue_reason FROM tasks WHERE id = 'tsk_90'`).Scan(&reason)
	if reason.Valid && reason.String != "" {
		t.Fatalf("cleared capacity should clear queue_reason, got %q", reason.String)
	}
}

// Task 175: in-progress image pull keeps task queued with image_pending (non-terminal) and clears on completion.
func TestImagePendingReason(t *testing.T) {
	db := seedWave3ReconcileDB(t, "tsk_175", "att_175", "queued")
	ctrl := reconcile.NewAttemptController(db.Handle, events.NewBroker())
	ctx := context.Background()
	_ = ctrl.BindPodUID(ctx, "tsk_175", "att_175", "uid-175")

	st, err := ctrl.ObservePodFacts(ctx, reconcile.PodFacts{
		TaskID: "tsk_175", AttemptID: "att_175", PodUID: "uid-175", ImagePulling: true,
	})
	if err != nil || st != contract.TaskStatusQueued {
		t.Fatalf("an in-progress pull must stay queued with image_pending, got st=%s err=%v", st, err)
	}
	var reason sql.NullString
	_ = db.Handle.QueryRow(`SELECT queue_reason FROM tasks WHERE id = 'tsk_175'`).Scan(&reason)
	if reason.String != "image_pending" {
		t.Fatalf("queue_reason=%q, want image_pending", reason.String)
	}

	// Pull finishes -> image_pending cleared and transitions to starting.
	st, err = ctrl.ObservePodFacts(ctx, reconcile.PodFacts{
		TaskID: "tsk_175", AttemptID: "att_175", PodUID: "uid-175", ImageReady: true,
	})
	if err != nil || st != contract.TaskStatusStarting {
		t.Fatalf("expected starting once image ready, got st=%s err=%v", st, err)
	}
	_ = db.Handle.QueryRow(`SELECT queue_reason FROM tasks WHERE id = 'tsk_175'`).Scan(&reason)
	if reason.Valid && reason.String != "" {
		t.Fatalf("expected cleared queue_reason, got %q", reason.String)
	}
}

// Task 91: ErrImagePull on bound UID persists failed_start (reason image_pull_failed) and diagnostic.
func TestImagePullFailedPersistsTerminalDiagnostic(t *testing.T) {
	db := seedWave3ReconcileDB(t, "tsk_91", "att_91", "queued")
	ctrl := reconcile.NewAttemptController(db.Handle, events.NewBroker())
	ctx := context.Background()
	_ = ctrl.BindPodUID(ctx, "tsk_91", "att_91", "uid-91")

	st, err := ctrl.ObservePodFacts(ctx, reconcile.PodFacts{
		TaskID:         "tsk_91",
		AttemptID:      "att_91",
		PodUID:         "uid-91",
		ImagePullError: "ErrImagePull",
		Image:          "registry.example.test/omo-worker:badtag",
		Container:      "worker",
	})
	if err != nil || st != contract.TaskStatusFailedStart {
		t.Fatalf("ErrImagePull on bound UID must persist failed_start, got st=%s err=%v", st, err)
	}
	var termReason string
	_ = db.Handle.QueryRow(`SELECT terminal_reason FROM tasks WHERE id = 'tsk_91'`).Scan(&termReason)
	if termReason != "image_pull_failed" {
		t.Fatalf("terminal_reason=%q, want image_pull_failed", termReason)
	}
	var payload string
	_ = db.Handle.QueryRow(`SELECT payload FROM task_events WHERE task_id = 'tsk_91' ORDER BY cursor DESC LIMIT 1`).Scan(&payload)
	if !strings.Contains(payload, "registry.example.test/omo-worker:badtag") || !strings.Contains(payload, "worker") {
		t.Fatalf("expected image & container diagnostic persisted, got %s", payload)
	}
}

// Task 92: run_deadline starts at bound worker receipt acceptance time, not pod readiness.
func TestRunClockStartsAtBoundWorkerReceipt(t *testing.T) {
	db := seedWave3ReconcileDB(t, "tsk_92", "att_92", "queued")
	ctrl := reconcile.NewAttemptController(db.Handle, events.NewBroker())
	ctx := context.Background()
	_ = ctrl.BindPodUID(ctx, "tsk_92", "att_92", "uid-92")

	// Pod becomes ready at T0 -> starting, no run_deadline.
	if st, err := ctrl.ObservePodFacts(ctx, reconcile.PodFacts{
		TaskID: "tsk_92", AttemptID: "att_92", PodUID: "uid-92", ContainerReady: true,
	}); err != nil || st != contract.TaskStatusStarting {
		t.Fatalf("expected starting, got st=%s err=%v", st, err)
	}

	// Bound Worker receipt arrives at T1 = T0 + 45s -> transitions starting -> running, run_deadline = T1 + 5m.
	t1 := time.Date(2026, 12, 7, 10, 0, 45, 0, time.UTC)
	_, deadline, err := ctrl.AcceptWorkerReceipt(ctx, reconcile.WorkerReceipt{
		TaskID:      "tsk_92",
		AttemptID:   "att_92",
		Fence:       1,
		PodUID:      "uid-92",
		ProcessID:   "proc-92",
		InputDigest: "sha256:in92",
		AcceptedAt:  t1,
		RunBudget:   5 * time.Minute,
	})
	if err != nil {
		t.Fatalf("accept bound worker receipt: %v", err)
	}
	wantDeadline := t1.Add(5 * time.Minute)
	if !deadline.Equal(wantDeadline) {
		t.Fatalf("run deadline=%v, want %v", deadline, wantDeadline)
	}
	var taskStatus string
	_ = db.Handle.QueryRow(`SELECT status FROM tasks WHERE id = 'tsk_92'`).Scan(&taskStatus)
	if taskStatus != "running" {
		t.Fatalf("task status=%q, want running", taskStatus)
	}
}

// Task 93: same-process replay returns same receipt; lost process must not start a second execution.
func TestReceiptRecovery(t *testing.T) {
	db := seedWave3ReconcileDB(t, "tsk_93", "att_93", "starting")
	ctrl := reconcile.NewAttemptController(db.Handle, events.NewBroker())
	ctx := context.Background()
	_ = ctrl.BindPodUID(ctx, "tsk_93", "att_93", "uid-93")

	req := reconcile.WorkerReceipt{
		TaskID:      "tsk_93",
		AttemptID:   "att_93",
		Fence:       1,
		PodUID:      "uid-93",
		ProcessID:   "proc-a",
		InputDigest: "sha256:in93",
		AcceptedAt:  time.Now().UTC(),
		RunBudget:   5 * time.Minute,
	}
	r1, _, err := ctrl.AcceptWorkerReceipt(ctx, req)
	if err != nil {
		t.Fatalf("first receipt: %v", err)
	}
	// Same process replay -> returns same receipt.
	r2, _, err := ctrl.AcceptWorkerReceipt(ctx, req)
	if err != nil || r2.ProcessID != r1.ProcessID {
		t.Fatalf("same-process replay failed: err=%v", err)
	}
	// Process lost and new process attempts recovery -> refused!
	reqNewProc := req
	reqNewProc.ProcessID = "proc-b-restarted"
	if _, _, err := ctrl.AcceptWorkerReceipt(ctx, reqNewProc); !errors.Is(err, reconcile.ErrProcessLostNoRerun) {
		t.Fatalf("a lost receipt must not start a second execution; got err=%v", err)
	}
}

type fakeStopDeleter struct {
	confirmed bool
	lastUID   string
}

func (f *fakeStopDeleter) DeleteWithUIDPrecondition(_ context.Context, _, uid string) (bool, error) {
	f.lastUID = uid
	return f.confirmed, nil
}

// Task 176: timed-out Pod deletes with UID precondition and releases repo_lock ONLY after stop proof.
func TestTimeoutCleanupStopProof(t *testing.T) {
	db := seedWave3ReconcileDB(t, "tsk_176", "att_176", "running")
	_, _ = db.Handle.Exec(`INSERT INTO repo_locks (project_id, repo_url, task_id, acquired_at) VALUES ('prj_r3', 'https://git.example.test/r', 'tsk_176', CURRENT_TIMESTAMP)`)
	ctrl := reconcile.NewAttemptController(db.Handle, events.NewBroker())
	ctx := context.Background()

	// Unconfirmed stop -> lease MUST remain held.
	del := &fakeStopDeleter{confirmed: false}
	if err := ctrl.CleanupTimedOutPod(ctx, del, "tsk_176", "att_176", "pod-r3", "uid-176"); !errors.Is(err, reconcile.ErrStopProofPending) {
		t.Fatalf("expected ErrStopProofPending, got %v", err)
	}
	var unreleased int
	_ = db.Handle.QueryRow(`SELECT COUNT(*) FROM repo_locks WHERE task_id = 'tsk_176' AND released_at IS NULL`).Scan(&unreleased)
	if unreleased != 1 {
		t.Fatalf("an unconfirmed pod must not release its lease; unreleased=%d", unreleased)
	}

	// Confirmed stop with UID precondition -> lease released.
	del.confirmed = true
	if err := ctrl.CleanupTimedOutPod(ctx, del, "tsk_176", "att_176", "pod-r3", "uid-176"); err != nil {
		t.Fatalf("cleanup after stop proof: %v", err)
	}
	if del.lastUID != "uid-176" {
		t.Fatalf("expected UID precondition uid-176, got %q", del.lastUID)
	}
	_ = db.Handle.QueryRow(`SELECT COUNT(*) FROM repo_locks WHERE task_id = 'tsk_176' AND released_at IS NULL`).Scan(&unreleased)
	if unreleased != 0 {
		t.Fatalf("expected lease released after stop proof, unreleased=%d", unreleased)
	}
}

// Task 177: closed attempt rejects new execution receipts.
func TestAttemptClosure(t *testing.T) {
	db := seedWave3ReconcileDB(t, "tsk_177", "att_177", "failed")
	ctrl := reconcile.NewAttemptController(db.Handle, events.NewBroker())
	ctx := context.Background()
	ctrl.CloseAttempt(ctx, "att_177")

	if _, _, err := ctrl.AcceptWorkerReceipt(ctx, reconcile.WorkerReceipt{
		TaskID:      "tsk_177",
		AttemptID:   "att_177",
		Fence:       1,
		PodUID:      "uid-177",
		ProcessID:   "proc-177",
		InputDigest: "sha256:in177",
	}); !errors.Is(err, reconcile.ErrAttemptClosed) {
		t.Fatalf("a closed attempt must reject new receipts, got err=%v", err)
	}
}
