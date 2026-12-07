// Package events provides caller-owned transactional event appending,
// strictly ordered cursor replay, and post-commit wakeup notifications.
package events

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/contract"
)

// ErrTaskNotFound is returned when Append targets a task that does not exist.
var ErrTaskNotFound = errors.New("events: task not found")

// Append allocates the next monotonic per-task cursor from
// tasks.last_event_cursor inside the caller's transaction, validates the
// envelope against the frozen contract, and inserts the row into task_events.
//
// Append NEVER commits the transaction and NEVER fires notifications; the
// caller owns commit/rollback and calls Broker.Notify only after Commit.
func Append(ctx context.Context, tx *sql.Tx, ev contract.TaskEvent) (contract.TaskEvent, error) {
	if tx == nil {
		return contract.TaskEvent{}, errors.New("events: tx is required")
	}
	if ev.V == 0 {
		ev.V = contract.EnvelopeVersion
	}
	if ev.At == "" {
		ev.At = time.Now().UTC().Format(time.RFC3339Nano)
	}
	if ev.Payload == nil {
		ev.Payload = map[string]any{}
	}
	// Pre-validate everything except cursor (which is allocated below).
	probe := ev
	probe.Cursor = 1
	if err := contract.ValidateEvent(probe); err != nil {
		return contract.TaskEvent{}, err
	}
	if err := contract.ValidateTransitionMarker(probe); err != nil {
		return contract.TaskEvent{}, err
	}

	var cursor int64
	err := tx.QueryRowContext(
		ctx,
		`UPDATE tasks SET last_event_cursor = last_event_cursor + 1 WHERE id = ? RETURNING last_event_cursor`,
		ev.TaskID,
	).Scan(&cursor)
	if errors.Is(err, sql.ErrNoRows) {
		return contract.TaskEvent{}, fmt.Errorf("%w: %s", ErrTaskNotFound, ev.TaskID)
	}
	if err != nil {
		return contract.TaskEvent{}, fmt.Errorf("events: increment task cursor: %w", err)
	}

	ev.Cursor = cursor
	if err := contract.ValidateEvent(ev); err != nil {
		return contract.TaskEvent{}, err
	}

	payloadBytes, err := json.Marshal(ev.Payload)
	if err != nil {
		return contract.TaskEvent{}, fmt.Errorf("events: marshal payload: %w", err)
	}

	var attemptID any
	if ev.AttemptID != nil {
		attemptID = *ev.AttemptID
	}

	if _, err := tx.ExecContext(
		ctx,
		`INSERT INTO task_events (task_id, attempt_id, cursor, type, at, payload) VALUES (?, ?, ?, ?, ?, ?)`,
		ev.TaskID,
		attemptID,
		ev.Cursor,
		string(ev.Type),
		ev.At,
		string(payloadBytes),
	); err != nil {
		return contract.TaskEvent{}, fmt.Errorf("events: insert task_events: %w", err)
	}

	return ev, nil
}
