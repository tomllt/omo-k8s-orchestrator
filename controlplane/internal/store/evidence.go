package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/contract"
)

// ErrInsufficientSuccessEvidence is returned when a completion attempt lacks any
// of the three mandatory success proofs (Task 17).
var ErrInsufficientSuccessEvidence = errors.New("store: insufficient success evidence")

// ErrExecutionStillActive is returned when an abort signal has willRetry/resuming set (Task 94).
var ErrExecutionStillActive = errors.New("store: execution will retry or resume; not stopped")

// SuccessEvidence captures the 3 mandatory conditions for declaring task success (Task 17):
// 1. Expected input matched and succeeded (AgentEnd alone is insufficient).
// 2. Fresh quiescence proof observed.
// 3. Artifact verification passed.
type SuccessEvidence struct {
	AgentEnd             bool
	ExpectedInputMatched bool
	ResultSuccess        bool
	FreshQuiescence      bool
	ArtifactsVerified    bool
}

// Ready reports whether all 3 required success conditions hold simultaneously.
func (e SuccessEvidence) Ready() bool {
	return e.ExpectedInputMatched && e.ResultSuccess && e.FreshQuiescence && e.ArtifactsVerified
}

// EvaluateAndComplete transitions a running task to completed ONLY when all three
// success evidence conditions hold (Task 17).
func EvaluateAndComplete(ctx context.Context, db *sql.DB, taskID string, expectedVersion int64, attemptID string, actor string, ev SuccessEvidence) (TaskTransitionResult, error) {
	if !ev.Ready() {
		return TaskTransitionResult{}, fmt.Errorf("%w: expectedInput=%v resultSuccess=%v quiescence=%v artifacts=%v",
			ErrInsufficientSuccessEvidence, ev.ExpectedInputMatched, ev.ResultSuccess, ev.FreshQuiescence, ev.ArtifactsVerified)
	}
	return TransitionTask(ctx, db, TaskTransitionRequest{
		TaskID:          taskID,
		ExpectedVersion: expectedVersion,
		To:              contract.TaskStatusSucceeded,
		AttemptID:       &attemptID,
		Actor:           actor,
		ActorRole:       "system",
		Evidence: map[string]any{
			"expectedInputMatched": ev.ExpectedInputMatched,
			"resultSuccess":        ev.ResultSuccess,
			"freshQuiescence":      ev.FreshQuiescence,
			"artifactsVerified":    ev.ArtifactsVerified,
		},
	})
}

// AbortEvidence describes a confirmed or in-flight abort observation (Task 94).
type AbortEvidence struct {
	TaskID          string
	ExpectedVersion int64
	AttemptID       string
	Actor           string
	ConfirmedStop   bool
	WillRetry       bool
	Resuming        bool
	Reason          string
}

// FinalizeAbortedExecution converges a confirmed-stopped aborted execution (Task 94):
// - If willRetry, resuming, or !confirmedStop -> returns ErrExecutionStillActive (no transition).
// - If task is in cancel_requested -> transitions to cancelled.
// - If task is in running -> transitions to failed with terminal_reason = "aborted".
// - Never converges to completed.
func FinalizeAbortedExecution(ctx context.Context, db *sql.DB, in AbortEvidence) (TaskTransitionResult, error) {
	if !in.ConfirmedStop || in.WillRetry || in.Resuming {
		return TaskTransitionResult{}, ErrExecutionStillActive
	}

	var currentStatus string
	if err := db.QueryRowContext(ctx, `SELECT status FROM tasks WHERE id = ?`, in.TaskID).Scan(&currentStatus); err != nil {
		return TaskTransitionResult{}, fmt.Errorf("store: read task status for abort: %w", err)
	}

	var target contract.TaskStatus
	var reasonPtr *string
	switch contract.TaskStatus(currentStatus) {
	case contract.TaskStatusCancelRequested:
		target = contract.TaskStatusCancelled
		r := "cancelled_by_request"
		reasonPtr = &r
	case contract.TaskStatusRunning:
		target = contract.TaskStatusFailed
		r := "aborted"
		reasonPtr = &r
	default:
		return TaskTransitionResult{}, fmt.Errorf("store: cannot abort task in status %q", currentStatus)
	}

	return TransitionTask(ctx, db, TaskTransitionRequest{
		TaskID:          in.TaskID,
		ExpectedVersion: in.ExpectedVersion,
		To:              target,
		TerminalReason:  reasonPtr,
		AttemptID:       &in.AttemptID,
		Actor:           in.Actor,
		ActorRole:       "system",
		Evidence: map[string]any{
			"confirmedStop": true,
			"willRetry":     false,
			"abortReason":   in.Reason,
		},
	})
}

// DeliveryCheckInput holds the delivery verification evidence including before/after git refs (Task 95).
type DeliveryCheckInput struct {
	TaskID          string
	ExpectedVersion int64
	AttemptID       string
	Actor           string
	Success         SuccessEvidence
	InitialRefsHash string
	FinalRefsHash   string
}

// FinalizeDelivery decides task delivery (Task 95):
// - If task is already terminal: writes a late_refs_audit record into audit_log and leaves task status unchanged.
// - If still deliverable and refs changed: transitions to failed_verification (reason "refs_changed").
// - If still deliverable, refs unchanged, and all 3 success proofs hold: transitions to completed.
func FinalizeDelivery(ctx context.Context, db *sql.DB, in DeliveryCheckInput) (TaskTransitionResult, error) {
	var currentStatus string
	var projectID string
	if err := db.QueryRowContext(ctx, `SELECT status, project_id FROM tasks WHERE id = ?`, in.TaskID).Scan(&currentStatus, &projectID); err != nil {
		return TaskTransitionResult{}, fmt.Errorf("store: read task for delivery: %w", err)
	}

	st := contract.TaskStatus(currentStatus)
	if len(signedTaskEdges[st]) == 0 {
		// Task 60 / Task 95: late refs on an already terminal task only write audit, never rewrite status.
		evJSON, _ := json.Marshal(map[string]any{
			"lateRefsCheck":   true,
			"initialRefsHash": in.InitialRefsHash,
			"finalRefsHash":   in.FinalRefsHash,
			"terminalStatus":  currentStatus,
		})
		_, err := db.ExecContext(ctx, `
			INSERT INTO audit_log (actor, actor_role, project_id, task_id, action, command_id, outcome, at, detail)
			VALUES (?, 'system', ?, ?, 'late_refs_observed', ?, 'ignored_terminal', ?, ?)`,
			in.Actor, projectID, in.TaskID, in.AttemptID, time.Now().UTC().Format(time.RFC3339Nano), string(evJSON),
		)
		if err != nil {
			return TaskTransitionResult{}, fmt.Errorf("store: audit late refs: %w", err)
		}
		return TaskTransitionResult{From: st, To: st}, ErrTaskTerminal
	}

	if in.InitialRefsHash != in.FinalRefsHash {
		reason := "refs_changed"
		return TransitionTask(ctx, db, TaskTransitionRequest{
			TaskID:          in.TaskID,
			ExpectedVersion: in.ExpectedVersion,
			To:              contract.TaskStatusFailedVerification,
			TerminalReason:  &reason,
			AttemptID:       &in.AttemptID,
			Actor:           in.Actor,
			ActorRole:       "system",
			Evidence: map[string]any{
				"initialRefsHash": in.InitialRefsHash,
				"finalRefsHash":   in.FinalRefsHash,
				"reason":          reason,
			},
		})
	}

	return EvaluateAndComplete(ctx, db, in.TaskID, in.ExpectedVersion, in.AttemptID, in.Actor, in.Success)
}
