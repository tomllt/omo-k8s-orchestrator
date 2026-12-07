package events_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/contract"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/events"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/testdb"
)

type fakeObjectDeleter struct {
	deleted []string
}

func (f *fakeObjectDeleter) DeleteObject(_ context.Context, uri string) error {
	f.deleted = append(f.deleted, uri)
	return nil
}

// Task 46: TestRetentionCleanupAdvancesWatermark
func TestRetentionCleanupAdvancesWatermark(t *testing.T) {
	db := testdb.NewIsolated(t)
	migPath := filepath.Join("..", "..", "..", "db", "migrations", "sqlite", "0001_init.sql")
	if err := db.ApplyMigrationsFile(migPath); err != nil {
		t.Fatalf("apply migration: %v", err)
	}
	ctx := context.Background()

	_, _ = db.Handle.ExecContext(ctx, `INSERT INTO users (id, email, password_hash, status) VALUES ('u1', 'u1@example.com', 'h', 'active')`)
	_, _ = db.Handle.ExecContext(ctx, `INSERT INTO projects (id, name, org, trust_domain, status) VALUES ('p1', 'P1', 'o', 'td', 'active')`)
	_, _ = db.Handle.ExecContext(ctx, `
		INSERT INTO tasks (id, project_id, category, template_id, template_version, template_hash, status, version, last_event_cursor)
		VALUES ('tsk_ret_1', 'p1', 'bugfix', 'tpl1', 'v1', 'h', 'succeeded', 1, 3)
	`)

	oldAt := time.Now().UTC().Add(-40 * 24 * time.Hour).Format(time.RFC3339Nano)
	freshAt := time.Now().UTC().Add(-2 * time.Hour).Format(time.RFC3339Nano)

	// Cursors 1, 2 are expired; cursor 3 is within retention.
	_, _ = db.Handle.ExecContext(ctx, `
		INSERT INTO task_events (task_id, cursor, type, at, payload) VALUES
		('tsk_ret_1', 1, 'task_queued', ?, '{}'),
		('tsk_ret_1', 2, 'progress_note', ?, '{}'),
		('tsk_ret_1', 3, 'task_succeeded', ?, '{}')
	`, oldAt, oldAt, freshAt)
	_, _ = db.Handle.ExecContext(ctx, `
		INSERT INTO artifacts (id, task_id, attempt_id, kind, uri, sha256, bytes, created_at)
		VALUES ('art_old', 'tsk_ret_1', 'att_1', 'patch', 's3://bucket/old.patch', 'abc', 42, ?)
	`, oldAt)
	_, _ = db.Handle.ExecContext(ctx, `
		INSERT INTO audit_log (actor, actor_role, project_id, task_id, action, outcome, at, detail)
		VALUES ('u1', 'owner', 'p1', 'tsk_ret_1', 'task_submit', 'allowed', ?, '{}')
	`, oldAt)

	deleter := &fakeObjectDeleter{}
	cleaner := events.NewRetentionCleaner(db.Handle, deleter)
	cutoff := time.Now().UTC().Add(-30 * 24 * time.Hour)

	// Pass 1: prunes cursors 1..2, advances watermark to 2, emits 1 retention_reset, deletes old object.
	rep1, err := cleaner.RunOnce(ctx, cutoff)
	if err != nil {
		t.Fatalf("pass 1 failed: %v", err)
	}
	if rep1.TasksPruned != 1 || rep1.EventsDeleted != 2 || rep1.ResetsEmitted != 1 || rep1.ArtifactsDeleted != 1 {
		t.Fatalf("unexpected pass 1 report: %+v", rep1)
	}

	var watermark int64
	_ = db.Handle.QueryRow(`SELECT retention_pruned_through FROM tasks WHERE id = 'tsk_ret_1'`).Scan(&watermark)
	if watermark != 2 {
		t.Fatalf("expected watermark=2, got %d", watermark)
	}

	// Terminal task row & audit_log preserved.
	var taskCount, auditCount, resetCount int
	_ = db.Handle.QueryRow(`SELECT COUNT(*) FROM tasks WHERE id = 'tsk_ret_1' AND status = 'succeeded'`).Scan(&taskCount)
	_ = db.Handle.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE task_id = 'tsk_ret_1'`).Scan(&auditCount)
	_ = db.Handle.QueryRow(`SELECT COUNT(*) FROM task_events WHERE task_id = 'tsk_ret_1' AND type = ?`, string(contract.EventRetentionReset)).Scan(&resetCount)
	if taskCount != 1 || auditCount != 1 || resetCount != 1 {
		t.Fatalf("expected task=1 audit=1 reset=1, got task=%d audit=%d reset=%d", taskCount, auditCount, resetCount)
	}

	// Pass 2 (idempotent re-run): must NOT emit a second retention_reset.
	rep2, err := cleaner.RunOnce(ctx, cutoff)
	if err != nil {
		t.Fatalf("pass 2 failed: %v", err)
	}
	if rep2.ResetsEmitted != 0 {
		t.Fatalf("duplicate cleanup emitted second retention_reset: %+v", rep2)
	}
}
