package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/contract"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/events"
)

// AuditProbeInput exposes the exact transition metadata to an optional test
// probe before audit_log insertion (used by Task 59 rollback verification).
type AuditProbeInput struct {
	Actor       string
	ActorRole   string
	AttemptID   *string
	NewVersion  int64
	EventCursor int64
	Evidence    map[string]any
}

// TaskTransitionRequest describes one atomic task state transition.
type TaskTransitionRequest struct {
	TaskID          string
	ExpectedVersion int64
	To              contract.TaskStatus
	TerminalReason  *string
	AttemptID       *string
	Actor           string
	ActorRole       string
	CommandID       *string
	Evidence        map[string]any
	AuditProbe      func(AuditProbeInput) error
}

// TaskTransitionResult reports the committed version and emitted event.
type TaskTransitionResult struct {
	From       contract.TaskStatus
	To         contract.TaskStatus
	NewVersion int64
	Event      contract.TaskEvent
}

// TransitionTask executes terminal arbitration, edge validation, optimistic
// version update, event append (with payload.transition), and audit_log write
// in a single atomic transaction. Any failure rolls back all writes.
func TransitionTask(ctx context.Context, db *sql.DB, req TaskTransitionRequest) (TaskTransitionResult, error) {
	if req.Actor == "" || req.ActorRole == "" {
		return TaskTransitionResult{}, ErrMissingActor
	}
	if len(req.Evidence) == 0 {
		return TaskTransitionResult{}, ErrMissingEvidence
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return TaskTransitionResult{}, fmt.Errorf("store: begin transition tx: %w", err)
	}
	defer tx.Rollback()

	var (
		projectID     string
		currentStatus string
		currentVer    int64
	)
	err = tx.QueryRowContext(
		ctx,
		`SELECT project_id, status, version FROM tasks WHERE id = ?`,
		req.TaskID,
	).Scan(&projectID, &currentStatus, &currentVer)
	if errors.Is(err, sql.ErrNoRows) {
		return TaskTransitionResult{}, fmt.Errorf("%w: %s", ErrTaskNotFound, req.TaskID)
	}
	if err != nil {
		return TaskTransitionResult{}, fmt.Errorf("store: load task: %w", err)
	}

	from := contract.TaskStatus(currentStatus)
	// Terminal arbitration inside the transaction: terminal states are immutable.
	if from.Terminal() {
		return TaskTransitionResult{}, fmt.Errorf("%w: %s is already %s", ErrTaskTerminal, req.TaskID, from)
	}
	if currentVer != req.ExpectedVersion {
		return TaskTransitionResult{}, fmt.Errorf("%w: expected %d, current %d", ErrVersionConflict, req.ExpectedVersion, currentVer)
	}
	if err := ValidateTaskTransition(from, req.To); err != nil {
		return TaskTransitionResult{}, err
	}

	evType, err := TransitionEventType(from, req.To)
	if err != nil {
		return TaskTransitionResult{}, err
	}

	newVer := currentVer + 1
	nowStr := time.Now().UTC().Format(time.RFC3339Nano)

	var termReason any
	if req.TerminalReason != nil {
		termReason = *req.TerminalReason
	}
	var finishedAt any
	if req.To.Terminal() {
		finishedAt = nowStr
	}

	res, err := tx.ExecContext(
		ctx,
		`UPDATE tasks
		 SET status = ?, version = ?, terminal_reason = COALESCE(?, terminal_reason), finished_at = COALESCE(?, finished_at)
		 WHERE id = ? AND version = ?`,
		string(req.To), newVer, termReason, finishedAt, req.TaskID, currentVer,
	)
	if err != nil {
		return TaskTransitionResult{}, fmt.Errorf("store: update task: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return TaskTransitionResult{}, fmt.Errorf("store: task rows affected: %w", err)
	}
	if affected != 1 {
		return TaskTransitionResult{}, ErrVersionConflict
	}

	fromCopy := from
	evPayload := map[string]any{
		"transition": contract.TransitionPayload{
			From:        &fromCopy,
			To:          req.To,
			TaskVersion: newVer,
		},
		"evidence": req.Evidence,
	}
	ev, err := events.Append(ctx, tx, contract.TaskEvent{
		V:         contract.EnvelopeVersion,
		TaskID:    req.TaskID,
		AttemptID: req.AttemptID,
		Type:      evType,
		At:        nowStr,
		Payload:   evPayload,
	})
	if err != nil {
		return TaskTransitionResult{}, fmt.Errorf("store: append transition event: %w", err)
	}

	if req.AuditProbe != nil {
		if err := req.AuditProbe(AuditProbeInput{
			Actor:       req.Actor,
			ActorRole:   req.ActorRole,
			AttemptID:   req.AttemptID,
			NewVersion:  newVer,
			EventCursor: ev.Cursor,
			Evidence:    req.Evidence,
		}); err != nil {
			return TaskTransitionResult{}, err
		}
	}

	auditDetail, err := json.Marshal(map[string]any{
		"from":        from,
		"to":          req.To,
		"taskVersion": newVer,
		"eventCursor": ev.Cursor,
		"evidence":    req.Evidence,
	})
	if err != nil {
		return TaskTransitionResult{}, fmt.Errorf("store: marshal audit detail: %w", err)
	}

	var cmdID any
	if req.CommandID != nil {
		cmdID = *req.CommandID
	}
	if _, err := tx.ExecContext(
		ctx,
		`INSERT INTO audit_log (actor, actor_role, project_id, task_id, action, command_id, outcome, at, detail)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		req.Actor,
		req.ActorRole,
		projectID,
		req.TaskID,
		fmt.Sprintf("task_transition:%s->%s", from, req.To),
		cmdID,
		"succeeded",
		nowStr,
		string(auditDetail),
	); err != nil {
		return TaskTransitionResult{}, fmt.Errorf("store: insert audit_log: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return TaskTransitionResult{}, fmt.Errorf("store: commit transition: %w", err)
	}

	return TaskTransitionResult{
		From:       from,
		To:         req.To,
		NewVersion: newVer,
		Event:      ev,
	}, nil
}

// RecordLateRefsViolation records at most one deduplicated
// delivery_contract_violated audit row per (taskID, attemptID) without altering
// the task's terminal status, version, or event log.
func RecordLateRefsViolation(ctx context.Context, db *sql.DB, taskID, attemptID, actor, actorRole string, detail map[string]any) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store: begin violation tx: %w", err)
	}
	defer tx.Rollback()

	var projectID string
	if err := tx.QueryRowContext(ctx, `SELECT project_id FROM tasks WHERE id = ?`, taskID).Scan(&projectID); err != nil {
		return fmt.Errorf("store: load task project: %w", err)
	}

	// Deduplicate by (task_id, action='delivery_contract_violated', command_id=attemptID).
	var existing int
	if err := tx.QueryRowContext(
		ctx,
		`SELECT COUNT(*) FROM audit_log WHERE task_id = ? AND action = 'delivery_contract_violated' AND command_id = ?`,
		taskID, attemptID,
	).Scan(&existing); err != nil {
		return fmt.Errorf("store: check existing violation audit: %w", err)
	}
	if existing > 0 {
		return tx.Commit()
	}

	merged := map[string]any{"attemptId": attemptID}
	for k, v := range detail {
		merged[k] = v
	}
	detailJSON, err := json.Marshal(merged)
	if err != nil {
		return fmt.Errorf("store: marshal violation detail: %w", err)
	}

	if _, err := tx.ExecContext(
		ctx,
		`INSERT INTO audit_log (actor, actor_role, project_id, task_id, action, command_id, outcome, at, detail)
		 VALUES (?, ?, ?, ?, 'delivery_contract_violated', ?, 'recorded', ?, ?)`,
		actor, actorRole, projectID, taskID, attemptID, time.Now().UTC().Format(time.RFC3339Nano), string(detailJSON),
	); err != nil {
		return fmt.Errorf("store: insert violation audit: %w", err)
	}

	return tx.Commit()
}

// StopEvidence summarizes an observed worker stop signal.
type StopEvidence struct {
	ObservedStopped    bool
	WillRetry          bool
	ContinuationQueued bool
	Compacting         bool
}

// IsStopEvidence reports whether ev proves execution has actually stopped
// (M0 §3: willRetry, compaction, or queued continuation are NOT stop evidence).
func IsStopEvidence(ev StopEvidence) bool {
	if !ev.ObservedStopped {
		return false
	}
	if ev.WillRetry || ev.ContinuationQueued || ev.Compacting {
		return false
	}
	return true
}
