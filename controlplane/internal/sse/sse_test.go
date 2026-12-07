package sse_test

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/contract"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/events"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/sse"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/testdb"
)

type sseFrame struct {
	ID    string
	Event string
	Data  string
}

func readSSEFrames(t *testing.T, resp *http.Response, want int, timeout time.Duration) []sseFrame {
	t.Helper()
	ch := make(chan sseFrame, want+4)
	go func() {
		scanner := bufio.NewScanner(resp.Body)
		var cur sseFrame
		for scanner.Scan() {
			line := scanner.Text()
			if line == "" {
				if cur.Data != "" || cur.Event != "" || cur.ID != "" {
					ch <- cur
					cur = sseFrame{}
				}
				continue
			}
			if strings.HasPrefix(line, ":") {
				continue // comment/heartbeat
			}
			if v, ok := strings.CutPrefix(line, "id: "); ok {
				cur.ID = v
			} else if v, ok := strings.CutPrefix(line, "event: "); ok {
				cur.Event = v
			} else if v, ok := strings.CutPrefix(line, "data: "); ok {
				cur.Data = v
			}
		}
	}()

	var frames []sseFrame
	deadline := time.After(timeout)
	for len(frames) < want {
		select {
		case f := <-ch:
			frames = append(frames, f)
		case <-deadline:
			t.Fatalf("timed out waiting for %d SSE frames, got %d: %+v", want, len(frames), frames)
		}
	}
	return frames
}

func seedSSETask(t *testing.T, taskID string) *testdb.DB {
	t.Helper()
	db := testdb.NewIsolated(t)
	migPath := filepath.Join("..", "..", "..", "db", "migrations", "sqlite", "0001_init.sql")
	if err := db.ApplyMigrationsFile(migPath); err != nil {
		t.Fatalf("apply migration: %v", err)
	}
	if _, err := db.Handle.Exec(`INSERT INTO projects (id, name, org, trust_domain) VALUES ('prj_sse', 'SSE', 'org', 'example.test')`); err != nil {
		t.Fatalf("seed project: %v", err)
	}
	if _, err := db.Handle.Exec(
		`INSERT INTO tasks (id, project_id, status, template_id, template_version, template_hash) VALUES (?, 'prj_sse', 'running', 'tpl1', 'v1', 'h1')`,
		taskID,
	); err != nil {
		t.Fatalf("seed task: %v", err)
	}
	return db
}

func appendCommitted(t *testing.T, db *testdb.DB, broker *events.Broker, notify bool, ev contract.TaskEvent) contract.TaskEvent {
	t.Helper()
	ctx := context.Background()
	tx, err := db.Handle.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin tx: %v", err)
	}
	out, err := events.Append(ctx, tx, ev)
	if err != nil {
		_ = tx.Rollback()
		t.Fatalf("append: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit: %v", err)
	}
	if notify && broker != nil {
		broker.Notify(ev.TaskID)
	}
	return out
}

// Task 7: Subscribe-before-replay + single sender loop + Last-Event-ID exclusive resume + headers.
func TestHandoffRaceReconnectUsesLastDeliveredCursor(t *testing.T) {
	db := seedSSETask(t, "tsk_sse_7")
	broker := events.NewBroker()

	// Seed cursors 1..4 before client connects.
	for i := 1; i <= 4; i++ {
		appendCommitted(t, db, broker, false, contract.TaskEvent{
			V:       contract.EnvelopeVersion,
			TaskID:  "tsk_sse_7",
			Type:    contract.EventProgressNote,
			At:      fmt.Sprintf("2026-12-07T01:00:0%dZ", i),
			Payload: map[string]any{"n": i},
		})
	}

	// Hook fired right after Subscribe and initial snapshot read, simulating a commit
	// landing right on the handoff boundary.
	handoffTriggered := make(chan struct{}, 1)
	h := sse.NewHandler(db.Handle, broker, sse.Config{
		CatchUpInterval: 2 * time.Second,
		AfterSnapshotHook: func() {
			select {
			case handoffTriggered <- struct{}{}:
			default:
			}
			// Commit 5 and 6 during handoff and notify!
			appendCommitted(t, db, broker, true, contract.TaskEvent{
				V:       contract.EnvelopeVersion,
				TaskID:  "tsk_sse_7",
				Type:    contract.EventProgressNote,
				At:      "2026-12-07T01:00:05Z",
				Payload: map[string]any{"n": 5},
			})
			appendCommitted(t, db, broker, true, contract.TaskEvent{
				V:       contract.EnvelopeVersion,
				TaskID:  "tsk_sse_7",
				Type:    contract.EventProgressNote,
				At:      "2026-12-07T01:00:06Z",
				Payload: map[string]any{"n": 6},
			})
		},
	})

	srv := httptest.NewServer(h)
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/v1/tasks/tsk_sse_7/stream", nil)
	if err != nil {
		t.Fatalf("new req: %v", err)
	}
	req.Header.Set("Last-Event-ID", "4")

	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatalf("do req: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	if got := resp.Header.Get("Cache-Control"); !strings.Contains(got, "no-cache") {
		t.Fatalf("Cache-Control = %q, want no-cache", got)
	}
	if got := resp.Header.Get("Connection"); got != "" {
		t.Fatalf("Connection header must be omitted, got %q", got)
	}

	frames := readSSEFrames(t, resp, 2, 2*time.Second)
	var cursors []int64
	for _, f := range frames {
		id, err := strconv.ParseInt(f.ID, 10, 64)
		if err != nil {
			t.Fatalf("parse frame id %q: %v", f.ID, err)
		}
		cursors = append(cursors, id)
	}
	if len(cursors) != 2 || cursors[0] != 5 || cursors[1] != 6 {
		t.Fatalf("handoff and reconnect must deliver client cursors [5 6] exactly once: got %v", cursors)
	}
}

// Task 63: Lost wakeup still delivers committed row via bounded catch-up.
func TestLostWakeupCatchUp(t *testing.T) {
	db := seedSSETask(t, "tsk_sse_63")
	broker := events.NewBroker()

	h := sse.NewHandler(db.Handle, broker, sse.Config{
		CatchUpInterval: 40 * time.Millisecond,
	})
	srv := httptest.NewServer(h)
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/v1/tasks/tsk_sse_63/stream", nil)
	if err != nil {
		t.Fatalf("new req: %v", err)
	}
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatalf("do req: %v", err)
	}
	defer resp.Body.Close()

	// Commit without calling broker.Notify (lost wakeup).
	time.Sleep(25 * time.Millisecond)
	appendCommitted(t, db, broker, false, contract.TaskEvent{
		V:       contract.EnvelopeVersion,
		TaskID:  "tsk_sse_63",
		Type:    contract.EventProgressNote,
		At:      "2026-12-07T01:00:01Z",
		Payload: map[string]any{"note": "missed-wakeup"},
	})

	frames := readSSEFrames(t, resp, 1, 1*time.Second)
	if frames[0].ID != "1" {
		t.Fatalf("a lost wakeup must still deliver the committed row: got %+v", frames[0])
	}
}

// Task 64: source_gap with nullable boundaries is delivered verbatim, never silently skipped.
func TestGapReplay(t *testing.T) {
	db := seedSSETask(t, "tsk_sse_64")
	broker := events.NewBroker()

	appendCommitted(t, db, broker, false, contract.TaskEvent{
		V:       contract.EnvelopeVersion,
		TaskID:  "tsk_sse_64",
		Type:    contract.EventSourceGap,
		At:      "2026-12-07T01:00:01Z",
		Payload: map[string]any{"fromSeq": nil, "toSeq": nil, "reason": "upstream_disconnect"},
	})
	appendCommitted(t, db, broker, false, contract.TaskEvent{
		V:       contract.EnvelopeVersion,
		TaskID:  "tsk_sse_64",
		Type:    contract.EventProgressNote,
		At:      "2026-12-07T01:00:02Z",
		Payload: map[string]any{"note": "resumed"},
	})

	h := sse.NewHandler(db.Handle, broker, sse.Config{CatchUpInterval: 200 * time.Millisecond})
	srv := httptest.NewServer(h)
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/v1/tasks/tsk_sse_64/stream", nil)
	if err != nil {
		t.Fatalf("new req: %v", err)
	}
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatalf("do req: %v", err)
	}
	defer resp.Body.Close()

	frames := readSSEFrames(t, resp, 2, 1*time.Second)
	if frames[0].Event != string(contract.EventSourceGap) {
		t.Fatalf("a client beyond the retained range must receive source_gap: got %+v", frames[0])
	}
	var ev contract.TaskEvent
	if err := json.Unmarshal([]byte(frames[0].Data), &ev); err != nil {
		t.Fatalf("unmarshal source_gap: %v", err)
	}
	if ev.Payload["fromSeq"] != nil || ev.Payload["toSeq"] != nil {
		t.Fatalf("source_gap nullable boundaries must remain nil, got %+v", ev.Payload)
	}
	if frames[1].Event != string(contract.EventProgressNote) || frames[1].ID != "2" {
		t.Fatalf("second frame = %+v, want progress_note id=2", frames[1])
	}
}

// Task 163: Client with Last-Event-ID below retention_pruned_through receives retention_reset first,
// carrying through_cursor, followed by retained semantic events.
func TestRetentionResetReplay(t *testing.T) {
	db := seedSSETask(t, "tsk_sse_163")
	broker := events.NewBroker()

	// Append 5 events, then simulate retention pruning plain notes up to cursor 3 while keeping cursor 4 & 5.
	for i := 1; i <= 5; i++ {
		appendCommitted(t, db, broker, false, contract.TaskEvent{
			V:       contract.EnvelopeVersion,
			TaskID:  "tsk_sse_163",
			Type:    contract.EventProgressNote,
			At:      fmt.Sprintf("2026-12-07T01:00:0%dZ", i),
			Payload: map[string]any{"n": i},
		})
	}
	if _, err := db.Handle.Exec(`DELETE FROM task_events WHERE task_id = 'tsk_sse_163' AND cursor <= 3`); err != nil {
		t.Fatalf("prune events: %v", err)
	}
	if _, err := db.Handle.Exec(`UPDATE tasks SET retention_pruned_through = 3 WHERE id = 'tsk_sse_163'`); err != nil {
		t.Fatalf("set retention watermark: %v", err)
	}

	h := sse.NewHandler(db.Handle, broker, sse.Config{CatchUpInterval: 200 * time.Millisecond})
	srv := httptest.NewServer(h)
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/v1/tasks/tsk_sse_163/stream", nil)
	if err != nil {
		t.Fatalf("new req: %v", err)
	}
	req.Header.Set("Last-Event-ID", "1") // below watermark 3

	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatalf("do req: %v", err)
	}
	defer resp.Body.Close()

	frames := readSSEFrames(t, resp, 3, 1*time.Second)
	if frames[0].Event != string(contract.EventRetentionReset) {
		t.Fatalf("a client below the watermark must receive retention_reset first: got %+v", frames[0])
	}
	var resetEv contract.TaskEvent
	if err := json.Unmarshal([]byte(frames[0].Data), &resetEv); err != nil {
		t.Fatalf("unmarshal retention_reset: %v", err)
	}
	if got, ok := resetEv.Payload["through_cursor"].(float64); !ok || int64(got) != 3 {
		t.Fatalf("retention_reset through_cursor = %v, want 3", resetEv.Payload["through_cursor"])
	}
	if frames[1].ID != "4" || frames[2].ID != "5" {
		t.Fatalf("retained frames after reset = [%s %s], want [4 5]", frames[1].ID, frames[2].ID)
	}
}
