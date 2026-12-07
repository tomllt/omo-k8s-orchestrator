package admission_test

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/admission"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/contract"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/store"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/testdb"
)

func seedAdmissionDB(t *testing.T, maxConc int) *testdb.DB {
	t.Helper()
	db := testdb.NewIsolated(t)
	migPath := filepath.Join("..", "..", "..", "db", "migrations", "sqlite", "0001_init.sql")
	if err := db.ApplyMigrationsFile(migPath); err != nil {
		t.Fatalf("apply migration: %v", err)
	}
	if _, err := db.Handle.Exec(
		`INSERT INTO projects (id, name, org, trust_domain, max_concurrency) VALUES ('prj_adm', 'Adm', 'org', 'example.test', ?)`,
		maxConc,
	); err != nil {
		t.Fatalf("seed project: %v", err)
	}
	return db
}

// Task 10: busy project queues with project_concurrency.
func TestQueueReasonByQuota(t *testing.T) {
	db := seedAdmissionDB(t, 1)
	ctx := context.Background()

	_, _ = db.Handle.Exec(`INSERT INTO tasks (id, project_id, status, template_id, template_version, template_hash) VALUES
		('t_run', 'prj_adm', 'running', 'tpl1', 'v1', 'h1'),
		('t_wait', 'prj_adm', 'queued', 'tpl1', 'v1', 'h1')`)
	_, _ = db.Handle.Exec(`INSERT INTO attempts (id, task_id, fence, status) VALUES ('att_run', 't_run', 1, 'active')`)

	dec, err := admission.EvaluateAndReserve(ctx, db.Handle, "t_wait", "https://git.example/r1.git")
	if err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	if dec.Admitted || dec.QueueReason != admission.ReasonProjectConcurrency {
		t.Fatalf("a busy project must queue with project_concurrency: got %+v", dec)
	}
}

// Task 153: concurrent write to same repo queues with repo_write_lock and holder taskId.
func TestQueueReasonByRepoLock(t *testing.T) {
	db := seedAdmissionDB(t, 4)
	ctx := context.Background()

	_, _ = db.Handle.Exec(`INSERT INTO tasks (id, project_id, status, template_id, template_version, template_hash) VALUES
		('t_hold', 'prj_adm', 'queued', 'tpl1', 'v1', 'h1'),
		('t_wait', 'prj_adm', 'queued', 'tpl1', 'v1', 'h1')`)

	dec1, err := admission.EvaluateAndReserve(ctx, db.Handle, "t_hold", "https://git.example/shared.git")
	if err != nil || !dec1.Admitted {
		t.Fatalf("first task must be admitted: dec=%+v err=%v", dec1, err)
	}

	dec2, err := admission.EvaluateAndReserve(ctx, db.Handle, "t_wait", "https://git.example/shared.git")
	if err != nil {
		t.Fatalf("second evaluate: %v", err)
	}
	if dec2.Admitted || dec2.QueueReason != admission.ReasonRepoWriteLock || dec2.HolderTaskID != "t_hold" {
		t.Fatalf("a repo already being written must queue with repo_write_lock and its holder: got %+v", dec2)
	}
}

// Task 73: unchanged queue reason does not append a second task_queued event.
func TestQueueReasonChangeOnly(t *testing.T) {
	db := seedAdmissionDB(t, 1)
	ctx := context.Background()

	_, _ = db.Handle.Exec(`INSERT INTO tasks (id, project_id, status, template_id, template_version, template_hash) VALUES
		('t_run', 'prj_adm', 'running', 'tpl1', 'v1', 'h1'),
		('t_wait', 'prj_adm', 'queued', 'tpl1', 'v1', 'h1')`)

	for i := 0; i < 3; i++ {
		if _, err := admission.EvaluateAndReserve(ctx, db.Handle, "t_wait", "https://git.example/r.git"); err != nil {
			t.Fatalf("evaluate %d: %v", i, err)
		}
	}
	var count int
	_ = db.Handle.QueryRow(`SELECT COUNT(*) FROM task_events WHERE task_id = 't_wait' AND type = 'task_queued'`).Scan(&count)
	if count != 1 {
		t.Fatalf("an unchanged queue reason must not append a second task_queued: got %d", count)
	}
}

// Task 186: repeated admission of the same task reserves quota/lock only once.
func TestReserveOnce(t *testing.T) {
	db := seedAdmissionDB(t, 2)
	ctx := context.Background()
	_, _ = db.Handle.Exec(`INSERT INTO tasks (id, project_id, status, template_id, template_version, template_hash) VALUES ('t_rep', 'prj_adm', 'queued', 'tpl1', 'v1', 'h1')`)

	d1, err := admission.EvaluateAndReserve(ctx, db.Handle, "t_rep", "https://git.example/r.git")
	if err != nil || !d1.Admitted || !d1.ReservedNew {
		t.Fatalf("first admission = %+v, err=%v", d1, err)
	}
	d2, err := admission.EvaluateAndReserve(ctx, db.Handle, "t_rep", "https://git.example/r.git")
	if err != nil || !d2.Admitted || d2.ReservedNew {
		t.Fatalf("a repeated admission must not reserve twice: got %+v err=%v", d2, err)
	}
	var lockCount int
	_ = db.Handle.QueryRow(`SELECT COUNT(*) FROM repo_locks WHERE task_id = 't_rep' AND released_at IS NULL`).Scan(&lockCount)
	if lockCount != 1 {
		t.Fatalf("expected 1 unreleased lock, got %d", lockCount)
	}
}

// Task 74: timed-out attempt keeps quota/lock lease until confirmed stop proof.
func TestTimeoutKeepsLeaseUntilStopProof(t *testing.T) {
	db := seedAdmissionDB(t, 1)
	ctx := context.Background()

	_, _ = db.Handle.Exec(`INSERT INTO tasks (id, project_id, status, template_id, template_version, template_hash) VALUES
		('t_old', 'prj_adm', 'failed', 'tpl1', 'v1', 'h1'),
		('t_new', 'prj_adm', 'queued', 'tpl1', 'v1', 'h1')`)
	_, _ = db.Handle.Exec(`INSERT INTO attempts (id, task_id, fence, status) VALUES ('att_old', 't_old', 1, 'active')`)
	_, _ = db.Handle.Exec(`INSERT INTO repo_locks (project_id, repo_url, task_id) VALUES ('prj_adm', 'https://git.example/r.git', 't_old')`)

	// Bare delete receipt (ObservedStopped=false) must NOT release lease.
	released, err := admission.ReleaseLeaseWithStopProof(ctx, db.Handle, "t_old", "att_old", 1, store.StopEvidence{ObservedStopped: false})
	if err != nil || released {
		t.Fatalf("delete receipt without stop proof must not release lease: released=%v err=%v", released, err)
	}
	decBlocked, err := admission.EvaluateAndReserve(ctx, db.Handle, "t_new", "https://git.example/r.git")
	if err != nil || decBlocked.Admitted {
		t.Fatalf("a timed-out attempt must keep its lease until stop proof: got %+v err=%v", decBlocked, err)
	}

	// Confirmed stop proof releases attempt and repo lock -> t_new can now be admitted.
	released, err = admission.ReleaseLeaseWithStopProof(ctx, db.Handle, "t_old", "att_old", 1, store.StopEvidence{ObservedStopped: true})
	if err != nil || !released {
		t.Fatalf("confirmed stop proof must release lease: released=%v err=%v", released, err)
	}
	decOK, err := admission.EvaluateAndReserve(ctx, db.Handle, "t_new", "https://git.example/r.git")
	if err != nil || !decOK.Admitted {
		t.Fatalf("new task must be admitted after stop proof: got %+v err=%v", decOK, err)
	}
}

// Task 11: classification TTL rejects expired needs_classification and emits task_rejected.
func TestClassificationTTL(t *testing.T) {
	db := seedAdmissionDB(t, 2)
	ctx := context.Background()

	oldTime := time.Now().UTC().Add(-20 * time.Minute).Format(time.RFC3339Nano)
	_, _ = db.Handle.Exec(`INSERT INTO tasks (id, project_id, status, created_at) VALUES ('t_nc', 'prj_adm', 'needs_classification', ?)`, oldTime)

	n, err := admission.ExpireClassifications(ctx, db.Handle, time.Now().UTC().Add(-10*time.Minute))
	if err != nil || n != 1 {
		t.Fatalf("classification timeout must reject the task and emit task_rejected: n=%d err=%v", n, err)
	}
	var st, reason string
	_ = db.Handle.QueryRow(`SELECT status, terminal_reason FROM tasks WHERE id = 't_nc'`).Scan(&st, &reason)
	if st != string(contract.TaskStatusRejected) || reason != "classification_timeout" {
		t.Fatalf("got status=%s reason=%s, want rejected/classification_timeout", st, reason)
	}
	var evCount int
	_ = db.Handle.QueryRow(`SELECT COUNT(*) FROM task_events WHERE task_id = 't_nc' AND type = 'task_rejected'`).Scan(&evCount)
	if evCount != 1 {
		t.Fatalf("expected 1 task_rejected event, got %d", evCount)
	}
}

// Task 187: classification PATCH vs TTL scan race — first commit wins.
func TestClassificationRaceFirstWins(t *testing.T) {
	db := seedAdmissionDB(t, 2)
	ctx := context.Background()

	oldTime := time.Now().UTC().Add(-20 * time.Minute).Format(time.RFC3339Nano)
	_, _ = db.Handle.Exec(`INSERT INTO tasks (id, project_id, status, created_at) VALUES ('t_race', 'prj_adm', 'needs_classification', ?)`, oldTime)

	// Simulate PATCH committing first (binds template and moves to queued, bumping version to 1).
	_, err := db.Handle.Exec(`UPDATE tasks SET status = 'queued', template_id = 'tpl1', template_version = 'v1', template_hash = 'h1', version = 1 WHERE id = 't_race' AND version = 0`)
	if err != nil {
		t.Fatalf("simulate patch: %v", err)
	}

	// Now TTL scan runs and must lose (0 expired, task stays queued).
	n, err := admission.ExpireClassifications(ctx, db.Handle, time.Now().UTC())
	if err != nil {
		t.Fatalf("expire scan: %v", err)
	}
	if n != 0 {
		t.Fatalf("a patch that commits first must keep the task classified while the TTL scan loses: expired=%d", n)
	}
	var st string
	_ = db.Handle.QueryRow(`SELECT status FROM tasks WHERE id = 't_race'`).Scan(&st)
	if st != string(contract.TaskStatusQueued) {
		t.Fatalf("status = %s, want queued", st)
	}
}

// Task 75: queue deadline expiry survives restart with zero attempts and one task_failed.
func TestQueueExpiryAfterRestartWithoutAttempt(t *testing.T) {
	db := seedAdmissionDB(t, 1)
	ctx := context.Background()

	past := time.Now().UTC().Add(-5 * time.Minute).Format(time.RFC3339Nano)
	_, _ = db.Handle.Exec(`INSERT INTO tasks (id, project_id, status, template_id, template_version, template_hash, queued_deadline) VALUES ('t_qexp', 'prj_adm', 'queued', 'tpl1', 'v1', 'h1', ?)`, past)

	// Simulate independent restart by opening a fresh SQLite handle on the same DB file.
	restarted, err := sql.Open("sqlite", "file:"+filepath.ToSlash(db.Name)+"?mode=rwc&_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)")
	if err != nil {
		t.Fatalf("open restarted db: %v", err)
	}
	defer restarted.Close()

	n, err := admission.ExpireQueuedTasks(ctx, restarted, time.Now().UTC())
	if err != nil || n != 1 {
		t.Fatalf("restart must expire the original queue deadline with zero attempts and one task_failed: n=%d err=%v", n, err)
	}
	var st, reason string
	var attCount, evCount int
	_ = restarted.QueryRow(`SELECT status, terminal_reason FROM tasks WHERE id = 't_qexp'`).Scan(&st, &reason)
	_ = restarted.QueryRow(`SELECT COUNT(*) FROM attempts WHERE task_id = 't_qexp'`).Scan(&attCount)
	_ = restarted.QueryRow(`SELECT COUNT(*) FROM task_events WHERE task_id = 't_qexp' AND type = 'task_failed'`).Scan(&evCount)
	if st != string(contract.TaskStatusFailed) || reason != "queue_timeout" || attCount != 0 || evCount != 1 {
		t.Fatalf("got status=%s reason=%s attempts=%d events=%d", st, reason, attCount, evCount)
	}
}

func TestQueueExpiryOrdersLegacyFractionalDeadlines(t *testing.T) {
	db := seedAdmissionDB(t, 1)
	_, err := db.Handle.Exec(`INSERT INTO tasks
		(id, project_id, status, template_id, template_version, template_hash, queued_deadline) VALUES
		('early', 'prj_adm', 'queued', 'tpl1', 'v1', 'h1', ?),
		('late', 'prj_adm', 'queued', 'tpl1', 'v1', 'h1', ?)`,
		"2026-12-07T00:00:01.1Z", "2026-12-07T00:00:01.12Z")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 7, 0, 0, 1, 110_000_000, time.UTC)
	n, err := admission.ExpireQueuedTasks(context.Background(), db.Handle, now)
	if err != nil || n != 1 {
		t.Fatalf("expired %d tasks, want 1 (err=%v)", n, err)
	}
	for id, want := range map[string]string{"early": "failed", "late": "queued"} {
		var got string
		if err := db.Handle.QueryRow(`SELECT status FROM tasks WHERE id = ?`, id).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("%s status = %q, want %q", id, got, want)
		}
	}
}

// Task 76: start timeout transitions task to failed_start/start_timeout while keeping bound attempt until stop proof.
func TestStartTimeoutKeepsBound(t *testing.T) {
	db := seedAdmissionDB(t, 1)
	ctx := context.Background()

	past := time.Now().UTC().Add(-2 * time.Minute).Format(time.RFC3339Nano)
	_, _ = db.Handle.Exec(`INSERT INTO tasks (id, project_id, status, template_id, template_version, template_hash) VALUES ('t_st', 'prj_adm', 'starting', 'tpl1', 'v1', 'h1')`)
	_, _ = db.Handle.Exec(`INSERT INTO attempts (id, task_id, fence, status, start_deadline) VALUES ('att_st', 't_st', 1, 'bound', ?)`, past)

	n, err := admission.ExpireStartDeadlines(ctx, db.Handle, time.Now().UTC())
	if err != nil || n != 1 {
		t.Fatalf("expire start: n=%d err=%v", n, err)
	}
	var tStatus, tReason, aStatus string
	_ = db.Handle.QueryRow(`SELECT status, terminal_reason FROM tasks WHERE id = 't_st'`).Scan(&tStatus, &tReason)
	_ = db.Handle.QueryRow(`SELECT status FROM attempts WHERE id = 'att_st'`).Scan(&aStatus)
	if tStatus != string(contract.TaskStatusFailedStart) || tReason != "start_timeout" || aStatus != string(contract.AttemptStatusBound) {
		t.Fatalf("start timeout must keep the bound attempt until stop proof: task=%s/%s attempt=%s", tStatus, tReason, aStatus)
	}

	// Stop proof converges bound -> abandoned.
	released, err := admission.ReleaseLeaseWithStopProof(ctx, db.Handle, "t_st", "att_st", 1, store.StopEvidence{ObservedStopped: true})
	if err != nil || !released {
		t.Fatalf("release after stop proof: released=%v err=%v", released, err)
	}
	_ = db.Handle.QueryRow(`SELECT status FROM attempts WHERE id = 'att_st'`).Scan(&aStatus)
	if aStatus != string(contract.AttemptStatusAbandoned) {
		t.Fatalf("attempt after stop proof = %s, want abandoned", aStatus)
	}
}

// Task 170: run timeout transitions task to failed/execution_timeout while keeping active attempt until abort proof.
func TestRunTimeoutKeepsActive(t *testing.T) {
	db := seedAdmissionDB(t, 1)
	ctx := context.Background()

	past := time.Now().UTC().Add(-2 * time.Minute).Format(time.RFC3339Nano)
	_, _ = db.Handle.Exec(`INSERT INTO tasks (id, project_id, status, template_id, template_version, template_hash) VALUES ('t_rt', 'prj_adm', 'running', 'tpl1', 'v1', 'h1')`)
	_, _ = db.Handle.Exec(`INSERT INTO attempts (id, task_id, fence, status, run_deadline) VALUES ('att_rt', 't_rt', 1, 'active', ?)`, past)

	n, err := admission.ExpireRunDeadlines(ctx, db.Handle, time.Now().UTC())
	if err != nil || n != 1 {
		t.Fatalf("expire run: n=%d err=%v", n, err)
	}
	var tStatus, tReason, aStatus string
	_ = db.Handle.QueryRow(`SELECT status, terminal_reason FROM tasks WHERE id = 't_rt'`).Scan(&tStatus, &tReason)
	_ = db.Handle.QueryRow(`SELECT status FROM attempts WHERE id = 'att_rt'`).Scan(&aStatus)
	if tStatus != string(contract.TaskStatusFailed) || tReason != "execution_timeout" || aStatus != string(contract.AttemptStatusActive) {
		t.Fatalf("run timeout must keep the active attempt until abort proof: task=%s/%s attempt=%s", tStatus, tReason, aStatus)
	}

	// Stop proof converges active -> aborted.
	released, err := admission.ReleaseLeaseWithStopProof(ctx, db.Handle, "t_rt", "att_rt", 1, store.StopEvidence{ObservedStopped: true})
	if err != nil || !released {
		t.Fatalf("release after stop proof: released=%v err=%v", released, err)
	}
	_ = db.Handle.QueryRow(`SELECT status FROM attempts WHERE id = 'att_rt'`).Scan(&aStatus)
	if aStatus != string(contract.AttemptStatusAborted) {
		t.Fatalf("attempt after stop proof = %s, want aborted", aStatus)
	}
}
