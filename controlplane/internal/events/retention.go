package events

import (
	"context"
	"database/sql"
	"fmt"
	"sync"
	"time"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/contract"
)

// ObjectDeleter removes expired artifact objects from object storage during retention cleanup.
type ObjectDeleter interface {
	DeleteObject(ctx context.Context, uri string) error
}

// RetentionReport summarizes a single retention cleanup pass.
type RetentionReport struct {
	TasksPruned       int
	EventsDeleted     int
	ResetsEmitted     int
	ArtifactsDeleted  int
}

// RetentionCleaner prunes expired task_events and artifact objects while advancing
// tasks.retention_pruned_through, emitting at most one retention_reset per advance,
// and preserving terminal task rows and audit_log rows.
type RetentionCleaner struct {
	db      *sql.DB
	deleter ObjectDeleter
	leaseMu sync.Mutex
	active  bool
}

// NewRetentionCleaner constructs a lease-guarded RetentionCleaner.
func NewRetentionCleaner(db *sql.DB, deleter ObjectDeleter) *RetentionCleaner {
	return &RetentionCleaner{db: db, deleter: deleter}
}

// RunOnce executes one idempotent retention pass for events/artifacts older than cutoff.
func (c *RetentionCleaner) RunOnce(ctx context.Context, cutoff time.Time) (RetentionReport, error) {
	c.leaseMu.Lock()
	if c.active {
		c.leaseMu.Unlock()
		return RetentionReport{}, fmt.Errorf("retention cleanup lease already held")
	}
	c.active = true
	c.leaseMu.Unlock()
	defer func() {
		c.leaseMu.Lock()
		c.active = false
		c.leaseMu.Unlock()
	}()

	cutoffStr := cutoff.UTC().Format(time.RFC3339Nano)
	var report RetentionReport

	// Find tasks with non-reset events older than cutoff.
	rows, err := c.db.QueryContext(
		ctx,
		`SELECT task_id, MAX(cursor)
		 FROM task_events
		 WHERE at < ? AND type <> ?
		 GROUP BY task_id
		 ORDER BY task_id ASC`,
		cutoffStr, string(contract.EventRetentionReset),
	)
	if err != nil {
		return report, err
	}
	type candidate struct {
		taskID    string
		maxCursor int64
	}
	var candidates []candidate
	for rows.Next() {
		var cand candidate
		if err := rows.Scan(&cand.taskID, &cand.maxCursor); err == nil {
			candidates = append(candidates, cand)
		}
	}
	rows.Close()

	nowStr := time.Now().UTC().Format(time.RFC3339Nano)
	for _, cand := range candidates {
		tx, err := c.db.BeginTx(ctx, nil)
		if err != nil {
			return report, err
		}

		var curWatermark int64
		if err := tx.QueryRowContext(
			ctx,
			`SELECT retention_pruned_through FROM tasks WHERE id = ?`,
			cand.taskID,
		).Scan(&curWatermark); err != nil {
			_ = tx.Rollback()
			continue
		}

		// Idempotency guard: if watermark already >= cand.maxCursor, do not emit another reset.
		if cand.maxCursor <= curWatermark {
			_ = tx.Rollback()
			continue
		}

		res, err := tx.ExecContext(
			ctx,
			`DELETE FROM task_events WHERE task_id = ? AND cursor <= ? AND type <> ?`,
			cand.taskID, cand.maxCursor, string(contract.EventRetentionReset),
		)
		if err != nil {
			_ = tx.Rollback()
			return report, err
		}
		deleted, _ := res.RowsAffected()

		if _, err := tx.ExecContext(
			ctx,
			`UPDATE tasks SET retention_pruned_through = ? WHERE id = ?`,
			cand.maxCursor, cand.taskID,
		); err != nil {
			_ = tx.Rollback()
			return report, err
		}

		if _, err := Append(ctx, tx, contract.TaskEvent{
			V:      contract.EnvelopeVersion,
			TaskID: cand.taskID,
			Type:   contract.EventRetentionReset,
			At:     nowStr,
			Payload: map[string]any{
				"prunedThrough": cand.maxCursor,
			},
		}); err != nil {
			_ = tx.Rollback()
			return report, err
		}

		if err := tx.Commit(); err != nil {
			return report, err
		}
		report.TasksPruned++
		report.EventsDeleted += int(deleted)
		report.ResetsEmitted++
	}

	// Delete expired artifact objects from object storage (preserving metadata rows / audit).
	if c.deleter != nil {
		aRows, err := c.db.QueryContext(
			ctx,
			`SELECT id, uri FROM artifacts WHERE created_at < ? ORDER BY id ASC`,
			cutoffStr,
		)
		if err == nil {
			type artRef struct{ id, uri string }
			var arts []artRef
			for aRows.Next() {
				var a artRef
				if err := aRows.Scan(&a.id, &a.uri); err == nil {
					arts = append(arts, a)
				}
			}
			aRows.Close()
			for _, a := range arts {
				if err := c.deleter.DeleteObject(ctx, a.uri); err == nil {
					report.ArtifactsDeleted++
				}
			}
		}
	}

	return report, nil
}

// ReplayWithRetention returns a leading retention_reset event followed by all
// retained semantic events whenever after < tasks.retention_pruned_through.
func ReplayWithRetention(ctx context.Context, db *sql.DB, taskID string, after int64, limit int) ([]contract.TaskEvent, error) {
	wm, err := ReadWatermark(ctx, db, taskID)
	if err != nil {
		return nil, err
	}
	replayed, err := Replay(ctx, db, taskID, after, limit)
	if err != nil {
		return nil, err
	}
	if wm.RetentionPrunedThrough == 0 || after >= wm.RetentionPrunedThrough {
		return replayed, nil
	}
	var (
		resetEv   *contract.TaskEvent
		semantic  []contract.TaskEvent
	)
	for i := range replayed {
		ev := replayed[i]
		if ev.Type == contract.EventRetentionReset {
			cp := ev
			resetEv = &cp
			continue
		}
		semantic = append(semantic, ev)
	}
	if resetEv == nil {
		resetEv = &contract.TaskEvent{
			V:      contract.EnvelopeVersion,
			TaskID: taskID,
			Cursor: wm.RetentionPrunedThrough,
			Type:   contract.EventRetentionReset,
			At:     time.Now().UTC().Format(time.RFC3339Nano),
			Payload: map[string]any{
				"prunedThrough": wm.RetentionPrunedThrough,
			},
		}
	}
	out := make([]contract.TaskEvent, 0, 1+len(semantic))
	out = append(out, *resetEv)
	out = append(out, semantic...)
	return out, nil
}
