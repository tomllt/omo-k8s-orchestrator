package events_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/contract"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/events"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/testdb"
)

func seedTask(t *testing.T, db *testdb.DB, taskID string) {
	t.Helper()
	migPath := filepath.Join("..", "..", "..", "db", "migrations", "sqlite", "0001_init.sql")
	if err := db.ApplyMigrationsFile(migPath); err != nil {
		t.Fatalf("apply sqlite migration: %v", err)
	}
	if _, err := db.Handle.Exec(`INSERT INTO projects (id, name, org, trust_domain) VALUES ('prj_ev', 'Events', 'org', 'example.test')`); err != nil {
		t.Fatalf("seed project: %v", err)
	}
	if _, err := db.Handle.Exec(
		`INSERT INTO tasks (id, project_id, status, template_id, template_version, template_hash) VALUES (?, 'prj_ev', 'queued', 'tpl1', 'v1', 'h1')`,
		taskID,
	); err != nil {
		t.Fatalf("seed task: %v", err)
	}
}

func openIndependentSQLite(t *testing.T, path string) *sql.DB {
	t.Helper()
	dsn := "file:" + filepath.ToSlash(path) +
		"?mode=rwc&_pragma=foreign_keys(1)&_pragma=busy_timeout(15000)&_pragma=journal_mode(WAL)"
	conn, err := sql.Open("sqlite", dsn)
	if err != nil {
		t.Fatalf("open independent sqlite %q: %v", path, err)
	}
	conn.SetMaxOpenConns(1)
	if err := conn.Ping(); err != nil {
		_ = conn.Close()
		t.Fatalf("ping independent sqlite %q: %v", path, err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func isSQLiteBusy(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "sqlite_busy") || strings.Contains(msg, "database is locked")
}

// Task 5: Append allocates cursor from tasks.last_event_cursor inside caller's tx,
// does not commit, and rolls back cleanly with the caller's tx.
func TestAppendUsesTaskCounter(t *testing.T) {
	db := testdb.NewIsolated(t)
	seedTask(t, db, "tsk_ev_5")
	ctx := context.Background()

	// Two appends in one committed transaction produce cursors 1, 2.
	tx, err := db.Handle.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin tx: %v", err)
	}
	ev1, err := events.Append(ctx, tx, contract.TaskEvent{
		V:       contract.EnvelopeVersion,
		TaskID:  "tsk_ev_5",
		Type:    contract.EventTaskQueued,
		At:      "2026-12-07T01:00:00Z",
		Payload: map[string]any{"note": "first"},
	})
	if err != nil {
		t.Fatalf("append 1: %v", err)
	}
	ev2, err := events.Append(ctx, tx, contract.TaskEvent{
		V:       contract.EnvelopeVersion,
		TaskID:  "tsk_ev_5",
		Type:    contract.EventProgressNote,
		At:      "2026-12-07T01:00:01Z",
		Payload: map[string]any{"note": "second"},
	})
	if err != nil {
		t.Fatalf("append 2: %v", err)
	}
	if ev1.Cursor != 1 || ev2.Cursor != 2 {
		t.Fatalf("Append must allocate from tasks.last_event_cursor: got [%d %d], want [1 2]", ev1.Cursor, ev2.Cursor)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit tx: %v", err)
	}

	// Rolled-back append leaves neither event nor counter increment.
	tx2, err := db.Handle.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin tx2: %v", err)
	}
	ev3, err := events.Append(ctx, tx2, contract.TaskEvent{
		V:       contract.EnvelopeVersion,
		TaskID:  "tsk_ev_5",
		Type:    contract.EventProgressNote,
		At:      "2026-12-07T01:00:02Z",
		Payload: map[string]any{"note": "rolled back"},
	})
	if err != nil {
		t.Fatalf("append 3: %v", err)
	}
	if ev3.Cursor != 3 {
		t.Fatalf("tentative cursor = %d, want 3", ev3.Cursor)
	}
	if err := tx2.Rollback(); err != nil {
		t.Fatalf("rollback tx2: %v", err)
	}

	var counter int64
	if err := db.Handle.QueryRow(`SELECT last_event_cursor FROM tasks WHERE id = 'tsk_ev_5'`).Scan(&counter); err != nil {
		t.Fatalf("read counter: %v", err)
	}
	if counter != 2 {
		t.Fatalf("counter after rollback = %d, want 2", counter)
	}
	var count int
	if err := db.Handle.QueryRow(`SELECT COUNT(*) FROM task_events WHERE task_id = 'tsk_ev_5'`).Scan(&count); err != nil {
		t.Fatalf("count events: %v", err)
	}
	if count != 2 {
		t.Fatalf("event count after rollback = %d, want 2", count)
	}
}

func runConcurrentWriters(t *testing.T, n int) {
	t.Helper()
	db := testdb.NewIsolated(t)
	taskID := fmt.Sprintf("tsk_conc_%d", n)
	seedTask(t, db, taskID)

	conns := make([]*sql.DB, n)
	for i := 0; i < n; i++ {
		conns[i] = openIndependentSQLite(t, db.Name)
	}

	start := make(chan struct{})
	var wg sync.WaitGroup
	errCh := make(chan error, n)
	cursorCh := make(chan int64, n)

	for i := 0; i < n; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			ctx := context.Background()
			for attempt := 0; attempt < 40; attempt++ {
				tx, err := conns[i].BeginTx(ctx, nil)
				if err != nil {
					if isSQLiteBusy(err) {
						time.Sleep(time.Duration(2+i%5) * time.Millisecond)
						continue
					}
					errCh <- fmt.Errorf("writer %d begin: %w", i, err)
					return
				}
				ev, err := events.Append(ctx, tx, contract.TaskEvent{
					V:       contract.EnvelopeVersion,
					TaskID:  taskID,
					Type:    contract.EventProgressNote,
					At:      "2026-12-07T01:00:00Z",
					Payload: map[string]any{"writer": i},
				})
				if err != nil {
					_ = tx.Rollback()
					if isSQLiteBusy(err) {
						time.Sleep(time.Duration(2+i%5) * time.Millisecond)
						continue
					}
					errCh <- fmt.Errorf("writer %d append: %w", i, err)
					return
				}
				if err := tx.Commit(); err != nil {
					_ = tx.Rollback()
					if isSQLiteBusy(err) {
						time.Sleep(time.Duration(2+i%5) * time.Millisecond)
						continue
					}
					errCh <- fmt.Errorf("writer %d commit: %w", i, err)
					return
				}
				cursorCh <- ev.Cursor
				return
			}
			errCh <- fmt.Errorf("writer %d exhausted busy retries", i)
		}()
	}

	close(start)
	wg.Wait()
	close(errCh)
	close(cursorCh)

	for err := range errCh {
		t.Fatalf("concurrent append failed: %v", err)
	}

	var got []int64
	for c := range cursorCh {
		got = append(got, c)
	}
	sort.Slice(got, func(i, j int) bool { return got[i] < got[j] })

	if len(got) != n {
		t.Fatalf("committed %d cursors, want %d: %v", len(got), n, got)
	}
	for i := 0; i < n; i++ {
		if got[i] != int64(i+1) {
			t.Fatalf("gap or duplicate at index %d: got %v, want 1..%d", i, got, n)
		}
	}
}

// Task 6: two independent connections concurrently appending produce contiguous cursors [1 2].
func TestCursorConcurrentTwoWriters(t *testing.T) {
	runConcurrentWriters(t, 2)
}

// Task 151: fifty independent connections concurrently appending produce contiguous cursors 1..50.
func TestCursorFiftyWriters(t *testing.T) {
	runConcurrentWriters(t, 50)
}

// Task 61: Replay is strictly ordered ascending, exclusive of after, and validates limit.
func TestReplayOrderedExclusive(t *testing.T) {
	db := testdb.NewIsolated(t)
	seedTask(t, db, "tsk_rep_61")
	ctx := context.Background()

	tx, err := db.Handle.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	for i := 1; i <= 5; i++ {
		if _, err := events.Append(ctx, tx, contract.TaskEvent{
			V:       contract.EnvelopeVersion,
			TaskID:  "tsk_rep_61",
			Type:    contract.EventProgressNote,
			At:      fmt.Sprintf("2026-12-07T01:00:0%dZ", i),
			Payload: map[string]any{"seq": i},
		}); err != nil {
			t.Fatalf("append %d: %v", i, err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit: %v", err)
	}

	// Page 1: after=0, limit=3 -> cursors 1, 2, 3
	p1, err := events.Replay(ctx, db.Handle, "tsk_rep_61", 0, 3)
	if err != nil {
		t.Fatalf("replay page 1: %v", err)
	}
	if len(p1) != 3 || p1[0].Cursor != 1 || p1[1].Cursor != 2 || p1[2].Cursor != 3 {
		t.Fatalf("page 1 cursors unexpected: %+v", p1)
	}

	// Page 2: after=3, limit=3 -> cursors 4, 5 (strictly after 3)
	p2, err := events.Replay(ctx, db.Handle, "tsk_rep_61", 3, 3)
	if err != nil {
		t.Fatalf("replay page 2: %v", err)
	}
	if len(p2) != 2 || p2[0].Cursor != 4 || p2[1].Cursor != 5 {
		t.Fatalf("replay must start strictly after the supplied cursor: got %+v", p2)
	}

	// Invalid limits rejected.
	if _, err := events.Replay(ctx, db.Handle, "tsk_rep_61", 0, -1); !errors.Is(err, events.ErrInvalidLimit) {
		t.Fatalf("negative limit err = %v, want ErrInvalidLimit", err)
	}
	if _, err := events.Replay(ctx, db.Handle, "tsk_rep_61", 0, 501); !errors.Is(err, events.ErrInvalidLimit) {
		t.Fatalf("limit > 500 err = %v, want ErrInvalidLimit", err)
	}
}

// Task 62: Notify only fires after commit; rollback never notifies; crash before notify still replays.
func TestNotifyAfterCommitOnly(t *testing.T) {
	db := testdb.NewIsolated(t)
	seedTask(t, db, "tsk_not_62")
	ctx := context.Background()

	broker := events.NewBroker()
	sub, unsub := broker.Subscribe("tsk_not_62")
	defer unsub()

	// 1. Append + rollback: Append must NOT notify, and caller does not notify on rollback.
	tx1, err := db.Handle.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin tx1: %v", err)
	}
	if _, err := events.Append(ctx, tx1, contract.TaskEvent{
		V:       contract.EnvelopeVersion,
		TaskID:  "tsk_not_62",
		Type:    contract.EventProgressNote,
		At:      "2026-12-07T01:00:00Z",
		Payload: map[string]any{"note": "aborted"},
	}); err != nil {
		t.Fatalf("append tx1: %v", err)
	}
	if err := tx1.Rollback(); err != nil {
		t.Fatalf("rollback tx1: %v", err)
	}

	select {
	case <-sub:
		t.Fatal("rollback must not notify")
	case <-time.After(30 * time.Millisecond):
	}

	// 2. Append + commit + Notify: subscriber wakes up.
	tx2, err := db.Handle.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin tx2: %v", err)
	}
	if _, err := events.Append(ctx, tx2, contract.TaskEvent{
		V:       contract.EnvelopeVersion,
		TaskID:  "tsk_not_62",
		Type:    contract.EventProgressNote,
		At:      "2026-12-07T01:00:01Z",
		Payload: map[string]any{"note": "committed"},
	}); err != nil {
		t.Fatalf("append tx2: %v", err)
	}
	// Still no notification before commit!
	select {
	case <-sub:
		t.Fatal("append must not notify before commit")
	default:
	}
	if err := tx2.Commit(); err != nil {
		t.Fatalf("commit tx2: %v", err)
	}
	broker.Notify("tsk_not_62")

	select {
	case <-sub:
	case <-time.After(200 * time.Millisecond):
		t.Fatal("commit + Notify must wake subscriber")
	}

	// 3. Commit without Notify (simulated crash before notify): Replay still recovers the committed row.
	tx3, err := db.Handle.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin tx3: %v", err)
	}
	if _, err := events.Append(ctx, tx3, contract.TaskEvent{
		V:       contract.EnvelopeVersion,
		TaskID:  "tsk_not_62",
		Type:    contract.EventProgressNote,
		At:      "2026-12-07T01:00:02Z",
		Payload: map[string]any{"note": "crash-before-notify"},
	}); err != nil {
		t.Fatalf("append tx3: %v", err)
	}
	if err := tx3.Commit(); err != nil {
		t.Fatalf("commit tx3: %v", err)
	}
	// Intentionally skip broker.Notify("tsk_not_62").
	replayed, err := events.Replay(ctx, db.Handle, "tsk_not_62", 1, 10)
	if err != nil {
		t.Fatalf("replay after missed notify: %v", err)
	}
	if len(replayed) != 1 || replayed[0].Cursor != 2 {
		t.Fatalf("replayed after crash-before-notify = %+v, want cursor 2", replayed)
	}
}
