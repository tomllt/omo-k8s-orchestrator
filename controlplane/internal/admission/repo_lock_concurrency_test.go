package admission_test

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"sync"
	"testing"

	_ "modernc.org/sqlite"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/admission"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/testdb"
)

// openConcurrentHandle opens a second handle on the isolated DB file with
// maxConns connections so admissions genuinely run on separate transactions.
// SQLite serializes writers: `_txlock=immediate` makes BEGIN take the write
// lock up front (waiting under busy_timeout) instead of letting a deferred
// read-then-write transaction fail with SQLITE_BUSY_SNAPSHOT once another
// writer commits.
func openConcurrentHandle(t *testing.T, db *testdb.DB, maxConns int) *sql.DB {
	t.Helper()
	handle, err := sql.Open("sqlite", "file:"+filepath.ToSlash(db.Name)+
		"?mode=rwc&_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_txlock=immediate")
	if err != nil {
		t.Fatalf("open concurrent handle: %v", err)
	}
	t.Cleanup(func() { _ = handle.Close() })
	handle.SetMaxOpenConns(maxConns)
	return handle
}

func seedQueuedTasks(t *testing.T, db *testdb.DB, ids ...string) {
	t.Helper()
	for _, id := range ids {
		if _, err := db.Handle.Exec(
			`INSERT INTO tasks (id, project_id, status, template_id, template_version, template_hash)
			 VALUES (?, 'prj_adm', 'queued', 'tpl1', 'v1', 'h1')`, id,
		); err != nil {
			t.Fatalf("seed task %s: %v", id, err)
		}
	}
}

func countUnreleasedLocks(t *testing.T, db *testdb.DB, repoURL string) int {
	t.Helper()
	var n int
	if err := db.Handle.QueryRow(
		`SELECT COUNT(*) FROM repo_locks WHERE project_id = 'prj_adm' AND repo_url = ? AND released_at IS NULL`, repoURL,
	).Scan(&n); err != nil {
		t.Fatalf("count unreleased locks: %v", err)
	}
	return n
}

// H6: a second task admitted for a repo with an unreleased holder must queue
// with repo_write_lock (never a UNIQUE constraint error) and must not create
// a second unreleased row.
func TestSecondUnreleasedLockQueues(t *testing.T) {
	db := seedAdmissionDB(t, 4)
	seedQueuedTasks(t, db, "t_a", "t_b")
	ctx := context.Background()
	const repo = "https://git.example/h6.git"

	decA, err := admission.EvaluateAndReserve(ctx, db.Handle, "t_a", repo)
	if err != nil || !decA.Admitted {
		t.Fatalf("holder must be admitted: dec=%+v err=%v", decA, err)
	}

	decB, err := admission.EvaluateAndReserve(ctx, db.Handle, "t_b", repo)
	if err != nil {
		t.Fatalf("second admission must queue, not error: %v", err)
	}
	if decB.Admitted || decB.QueueReason != admission.ReasonRepoWriteLock || decB.HolderTaskID != "t_a" {
		t.Fatalf("second admission = %+v, want queued repo_write_lock held by t_a", decB)
	}
	if n := countUnreleasedLocks(t, db, repo); n != 1 {
		t.Fatalf("expected exactly 1 unreleased lock, got %d", n)
	}
	var reason string
	if err := db.Handle.QueryRow(`SELECT queue_reason FROM tasks WHERE id = 't_b'`).Scan(&reason); err != nil {
		t.Fatalf("load t_b queue_reason: %v", err)
	}
	if reason != admission.ReasonRepoWriteLock {
		t.Fatalf("t_b queue_reason = %q, want %q", reason, admission.ReasonRepoWriteLock)
	}
}

// H6: N concurrent admissions for the same repo must never error; exactly one
// wins the lock and the rest queue on it.
func TestConcurrentAdmissionNeverErrors(t *testing.T) {
	const n = 16
	db := seedAdmissionDB(t, n) // quota is not the limiter here
	ids := make([]string, n)
	for i := range ids {
		ids[i] = fmt.Sprintf("t_c%02d", i)
	}
	seedQueuedTasks(t, db, ids...)
	handle := openConcurrentHandle(t, db, n)
	ctx := context.Background()
	const repo = "https://git.example/h6-concurrent.git"

	type result struct {
		taskID string
		dec    admission.Decision
		err    error
	}
	results := make([]result, n)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			dec, err := admission.EvaluateAndReserve(ctx, handle, ids[i], repo)
			results[i] = result{taskID: ids[i], dec: dec, err: err}
		}(i)
	}
	close(start)
	wg.Wait()

	var winner string
	queued := 0
	for _, r := range results {
		if r.err != nil {
			t.Fatalf("concurrent admission of %s errored: %v", r.taskID, r.err)
		}
		switch {
		case r.dec.Admitted:
			if winner != "" {
				t.Fatalf("two tasks admitted for one repo: %s and %s", winner, r.taskID)
			}
			if !r.dec.ReservedNew {
				t.Fatalf("winner %s must be a fresh reservation: %+v", r.taskID, r.dec)
			}
			winner = r.taskID
		case r.dec.QueueReason == admission.ReasonRepoWriteLock:
			queued++
			if r.dec.HolderTaskID == "" {
				t.Fatalf("queued %s must name its holder: %+v", r.taskID, r.dec)
			}
		default:
			t.Fatalf("unexpected decision for %s: %+v", r.taskID, r.dec)
		}
	}
	if winner == "" || queued != n-1 {
		t.Fatalf("expected 1 admitted and %d queued, got winner=%q queued=%d", n-1, winner, queued)
	}
	if cnt := countUnreleasedLocks(t, db, repo); cnt != 1 {
		t.Fatalf("expected exactly 1 unreleased lock, got %d", cnt)
	}
	var holder string
	if err := db.Handle.QueryRow(
		`SELECT task_id FROM repo_locks WHERE project_id = 'prj_adm' AND repo_url = ? AND released_at IS NULL`, repo,
	).Scan(&holder); err != nil {
		t.Fatalf("load holder: %v", err)
	}
	if holder != winner {
		t.Fatalf("lock holder = %s, winner = %s", holder, winner)
	}
	for _, r := range results {
		var wantReason sql.NullString
		if err := db.Handle.QueryRow(`SELECT queue_reason FROM tasks WHERE id = ?`, r.taskID).Scan(&wantReason); err != nil {
			t.Fatalf("load %s queue_reason: %v", r.taskID, err)
		}
		var events int
		if err := db.Handle.QueryRow(
			`SELECT COUNT(*) FROM task_events WHERE task_id = ? AND type = 'task_queued'`, r.taskID,
		).Scan(&events); err != nil {
			t.Fatalf("count task_queued for %s: %v", r.taskID, err)
		}
		if r.dec.Admitted {
			if wantReason.Valid || events != 0 {
				t.Fatalf("winner %s must have no queue_reason/events: reason=%v events=%d", r.taskID, wantReason, events)
			}
		} else if wantReason.String != admission.ReasonRepoWriteLock || events != 1 {
			t.Fatalf("queued %s must have queue_reason=repo_write_lock and 1 task_queued event: reason=%+v events=%d", r.taskID, wantReason, events)
		}
	}
}

// H6: once the holder's lock is released the next task is admitted and holds
// the new unreleased lock.
func TestReleasedLockAllowsNewHolder(t *testing.T) {
	db := seedAdmissionDB(t, 4)
	seedQueuedTasks(t, db, "t_a", "t_b")
	ctx := context.Background()
	const repo = "https://git.example/h6-released.git"

	if dec, err := admission.EvaluateAndReserve(ctx, db.Handle, "t_a", repo); err != nil || !dec.Admitted {
		t.Fatalf("first holder must be admitted: dec=%+v err=%v", dec, err)
	}
	// Same statement every lease release path uses (admission, api/commands, reconcile).
	if _, err := db.Handle.Exec(
		`UPDATE repo_locks SET released_at = ? WHERE task_id = 't_a' AND released_at IS NULL`, "2026-12-07T00:00:00Z",
	); err != nil {
		t.Fatalf("release t_a lock: %v", err)
	}

	decB, err := admission.EvaluateAndReserve(ctx, db.Handle, "t_b", repo)
	if err != nil {
		t.Fatalf("admission after release must not error: %v", err)
	}
	if !decB.Admitted || !decB.ReservedNew || decB.QueueReason != "" {
		t.Fatalf("t_b must be admitted after release: %+v", decB)
	}
	if n := countUnreleasedLocks(t, db, repo); n != 1 {
		t.Fatalf("expected exactly 1 unreleased lock, got %d", n)
	}
	var holder string
	if err := db.Handle.QueryRow(
		`SELECT task_id FROM repo_locks WHERE project_id = 'prj_adm' AND repo_url = ? AND released_at IS NULL`, repo,
	).Scan(&holder); err != nil {
		t.Fatalf("load holder: %v", err)
	}
	if holder != "t_b" {
		t.Fatalf("lock holder = %s, want t_b", holder)
	}
}
