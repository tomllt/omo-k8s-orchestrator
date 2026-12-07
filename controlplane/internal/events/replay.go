package events

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/contract"
)

const (
	// DefaultReplayLimit is the M0 §2 default page size for event replay.
	DefaultReplayLimit = 100
	// MaxReplayLimit is the M0 §2 upper bound for event replay.
	MaxReplayLimit = 500
)

// ErrInvalidLimit is returned when Replay receives a limit outside [0, 500].
var ErrInvalidLimit = errors.New("events: limit must be between 1 and 500")

// ErrInvalidCursor is returned when Replay receives a negative cursor.
var ErrInvalidCursor = errors.New("events: after cursor must be non-negative")

// Watermark captures a task's current retention and cursor boundaries.
type Watermark struct {
	LastEventCursor        int64
	RetentionPrunedThrough int64
}

// ReadWatermark loads a task's current last_event_cursor and
// retention_pruned_through counters.
func ReadWatermark(ctx context.Context, db *sql.DB, taskID string) (Watermark, error) {
	var wm Watermark
	err := db.QueryRowContext(
		ctx,
		`SELECT last_event_cursor, retention_pruned_through FROM tasks WHERE id = ?`,
		taskID,
	).Scan(&wm.LastEventCursor, &wm.RetentionPrunedThrough)
	if errors.Is(err, sql.ErrNoRows) {
		return Watermark{}, fmt.Errorf("%w: %s", ErrTaskNotFound, taskID)
	}
	if err != nil {
		return Watermark{}, fmt.Errorf("events: read watermark: %w", err)
	}
	return wm, nil
}

// Replay returns committed events for taskID strictly after the supplied cursor
// in ascending cursor order. A limit of 0 defaults to DefaultReplayLimit (100).
func Replay(ctx context.Context, db *sql.DB, taskID string, after int64, limit int) ([]contract.TaskEvent, error) {
	if after < 0 {
		return nil, ErrInvalidCursor
	}
	if limit == 0 {
		limit = DefaultReplayLimit
	}
	if limit < 0 || limit > MaxReplayLimit {
		return nil, fmt.Errorf("%w: got %d", ErrInvalidLimit, limit)
	}

	rows, err := db.QueryContext(
		ctx,
		`SELECT task_id, attempt_id, cursor, type, at, payload
		 FROM task_events
		 WHERE task_id = ? AND cursor > ?
		 ORDER BY cursor ASC
		 LIMIT ?`,
		taskID, after, limit,
	)
	if err != nil {
		return nil, fmt.Errorf("events: query replay: %w", err)
	}
	defer rows.Close()

	var out []contract.TaskEvent
	for rows.Next() {
		var (
			ev          contract.TaskEvent
			attemptNull sql.NullString
			eventType   string
			payloadRaw  string
		)
		ev.V = contract.EnvelopeVersion
		if err := rows.Scan(&ev.TaskID, &attemptNull, &ev.Cursor, &eventType, &ev.At, &payloadRaw); err != nil {
			return nil, fmt.Errorf("events: scan event: %w", err)
		}
		if attemptNull.Valid {
			a := attemptNull.String
			ev.AttemptID = &a
		}
		ev.Type = contract.EventType(eventType)
		var payload map[string]any
		if err := json.Unmarshal([]byte(payloadRaw), &payload); err != nil {
			return nil, fmt.Errorf("events: unmarshal payload at cursor %d: %w", ev.Cursor, err)
		}
		ev.Payload = payload
		out = append(out, ev)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("events: iterate replay rows: %w", err)
	}
	return out, nil
}
