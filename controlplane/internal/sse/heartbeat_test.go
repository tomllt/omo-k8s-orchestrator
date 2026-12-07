package sse_test

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/contract"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/events"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/sse"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/testdb"
)

// Task 18: idle SSE stream emits `: heartbeat` comments without allocating cursors or writing to DB.
func TestHeartbeatNoCursor(t *testing.T) {
	db := testdb.NewIsolated(t)
	migPath := filepath.Join("..", "..", "..", "db", "migrations", "sqlite", "0001_init.sql")
	if err := db.ApplyMigrationsFile(migPath); err != nil {
		t.Fatalf("apply migration: %v", err)
	}
	_, _ = db.Handle.Exec(`INSERT INTO projects (id, name, org, trust_domain) VALUES ('prj_hb', 'HB', 'org', 'example.test')`)
	_, _ = db.Handle.Exec(`INSERT INTO tasks (id, project_id, status, template_id, template_version, template_hash) VALUES ('tsk_hb', 'prj_hb', 'running', 'tpl1', 'v1', 'h1')`)

	broker := events.NewBroker()
	h := sse.NewHandler(db.Handle, broker, sse.Config{
		HeartbeatInterval: 30 * time.Millisecond,
		CatchUpInterval:   5 * time.Second,
	})
	srv := httptest.NewServer(h)
	defer srv.Close()

	reqCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, srv.URL+"/api/v1/tasks/tsk_hb/stream", nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do request: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status=%d, want 200", resp.StatusCode)
	}

	scanner := bufio.NewScanner(resp.Body)
	heartbeats := 0
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "id:") {
			t.Fatalf("a heartbeat must not allocate a cursor, got line %q", line)
		}
		if strings.HasPrefix(line, ": heartbeat") {
			heartbeats++
			if heartbeats >= 2 {
				cancel()
				break
			}
		}
	}
	if heartbeats < 2 {
		t.Fatalf("expected >= 2 heartbeat comments, got %d", heartbeats)
	}

	var count int
	var lastCursor int64
	if err := db.Handle.QueryRow(`SELECT COUNT(*) FROM task_events WHERE task_id = 'tsk_hb'`).Scan(&count); err != nil {
		t.Fatalf("count events: %v", err)
	}
	if err := db.Handle.QueryRow(`SELECT last_event_cursor FROM tasks WHERE id = 'tsk_hb'`).Scan(&lastCursor); err != nil {
		t.Fatalf("last_event_cursor: %v", err)
	}
	if count != 0 || lastCursor != 0 {
		t.Fatalf("a heartbeat must not allocate a cursor or write DB: count=%d lastCursor=%d", count, lastCursor)
	}

	// Subsequent real event must still receive cursor 1.
	tx, err := db.Handle.BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatalf("begin tx: %v", err)
	}
	ev, err := events.Append(context.Background(), tx, contract.TaskEvent{
		TaskID:  "tsk_hb",
		Type:    contract.EventProgressNote,
		Payload: map[string]any{"summary": "alive"},
	})
	if err != nil {
		_ = tx.Rollback()
		t.Fatalf("append real event: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit: %v", err)
	}
	if ev.Cursor != 1 {
		t.Fatalf("first business event cursor=%d, want 1", ev.Cursor)
	}
}
