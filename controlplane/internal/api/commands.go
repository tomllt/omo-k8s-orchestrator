package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/contract"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/events"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/store"
)

// CommandConfirmWindow is the signed confirmation window for applied commands (Tasks 24, 104).
// It is never stored in DB or exposed in receipts; deadlines are computed as updated_at + CommandConfirmWindow.
const CommandConfirmWindow = 60 * time.Second

var (
	ErrIllegalCommandEdge        = errors.New("api: illegal command state transition")
	ErrCancelRequestedNoDelivery = errors.New("api: delivery blocked while task is cancel_requested")
	ErrCancelRequestedNoAttempt  = errors.New("api: new attempt creation blocked while task is cancel_requested")
	ErrCancelStopUnconfirmed     = errors.New("api: original pod UID stop not yet confirmed")
)

var signedCommandEdges = map[string]map[string]contract.EventType{
	"recorded": {
		"accepted": contract.EventCommandAccepted,
	},
	"accepted": {
		"applied":  contract.EventCommandApplied,
		"rejected": contract.EventCommandRejected,
	},
	"applied": {
		"completed": contract.EventCommandCompleted,
		"unknown":   contract.EventCommandUnknown,
	},
}

type postCommandRequest struct {
	CommandID string         `json:"commandId"`
	Type      string         `json:"type"`
	Payload   map[string]any `json:"payload,omitempty"`
}

// CommandReceipt is the canonical receipt returned by POST/GET commands endpoints.
type CommandReceipt struct {
	CommandID      string `json:"commandId"`
	TaskID         string `json:"taskId"`
	Type           string `json:"type"`
	State          string `json:"state"`
	TaskStatus     string `json:"taskStatus"`
	TerminalReason string `json:"terminalReason,omitempty"`
	RejectReason   string `json:"rejectReason,omitempty"`
}

func isTerminalStatusString(s string) bool {
	switch contract.TaskStatus(s) {
	case contract.TaskStatusSucceeded,
		contract.TaskStatusFailed,
		contract.TaskStatusFailedStart,
		contract.TaskStatusFailedVerification,
		contract.TaskStatusCancelled,
		contract.TaskStatusRejected:
		return true
	default:
		return false
	}
}

func (s *Server) handlePostCommand(w http.ResponseWriter, r *http.Request, caller Caller, taskID string) {
	var req postCommandRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, contract.CodeInvalidRequest, "Invalid JSON payload", nil)
		return
	}
	if strings.TrimSpace(req.Type) == "" {
		writeError(w, contract.CodeInvalidRequest, "Command type is required", nil)
		return
	}
	cmdID := strings.TrimSpace(req.CommandID)
	if cmdID == "" {
		cmdID = fmt.Sprintf("cmd_%d", time.Now().UTC().UnixNano())
	}

	var projectID, taskStatus string
	var taskVersion int64
	var termReason sql.NullString
	if err := s.db.QueryRowContext(r.Context(), `
		SELECT project_id, status, version, terminal_reason
		FROM tasks WHERE id = ?`, taskID).Scan(&projectID, &taskStatus, &taskVersion, &termReason); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, contract.CodeNotFound, "Task not found", nil)
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}

	if !caller.IsPlatformAdmin {
		_, isMember, err := s.memberRole(r.Context(), projectID, caller.UserID)
		if err != nil || !isMember {
			writeError(w, contract.CodeForbidden, "Project membership required", nil)
			return
		}
	}

	// Task 24: idempotent replay of an existing commandId returns the original receipt.
	var existType, existState string
	var existReject sql.NullString
	if err := s.db.QueryRowContext(r.Context(), `
		SELECT type, state, reject_reason FROM commands WHERE id = ? AND task_id = ?`, cmdID, taskID).
		Scan(&existType, &existState, &existReject); err == nil {
		writeJSON(w, http.StatusOK, CommandReceipt{
			CommandID:      cmdID,
			TaskID:         taskID,
			Type:           existType,
			State:          existState,
			TaskStatus:     taskStatus,
			TerminalReason: termReason.String,
			RejectReason:   existReject.String,
		})
		return
	}

	if req.Type == "cancel" {
		// Task 178: cancelling an already-terminal task returns original state & terminal_reason, no new action/event.
		if isTerminalStatusString(taskStatus) {
			writeJSON(w, http.StatusOK, CommandReceipt{
				CommandID:      cmdID,
				TaskID:         taskID,
				Type:           "cancel",
				State:          "completed",
				TaskStatus:     taskStatus,
				TerminalReason: termReason.String,
			})
			return
		}

		// Task 103: repeated cancel while cancel_requested returns 200 noop (no second dispatch, no transition event).
		if contract.TaskStatus(taskStatus) == contract.TaskStatusCancelRequested {
			writeJSON(w, http.StatusOK, CommandReceipt{
				CommandID:  cmdID,
				TaskID:     taskID,
				Type:       "cancel",
				State:      "accepted",
				TaskStatus: taskStatus,
			})
			return
		}

		// Task 23: needs_classification and starting return 409 state_conflict (no terminal write, no event).
		if contract.TaskStatus(taskStatus) == contract.TaskStatusNeedsClassification ||
			contract.TaskStatus(taskStatus) == contract.TaskStatusStarting {
			writeError(w, contract.CodeStateConflict, "Cannot cancel task in "+taskStatus, nil)
			return
		}

		// Task 23: queued -> atomically record command (empty expected binding), cancel task, release repo_locks, emit task_cancelled, audit with commandId; 0 attempts.
		if contract.TaskStatus(taskStatus) == contract.TaskStatusQueued {
			// A real submission already committed its attempt and may have created
			// the Worker Pod before the task leaves 'queued' (dispatch runs right
			// after 202). The cancel must fence that attempt and clean the Pod up
			// after the cancellation commits, or a cancelled task keeps running a
			// Worker nobody can reach.
			var queuedAttempt sql.NullString
			_ = s.db.QueryRowContext(r.Context(),
				`SELECT id FROM attempts WHERE task_id = ? ORDER BY fence ASC LIMIT 1`, taskID).Scan(&queuedAttempt)

			now := time.Now().UTC().Format(time.RFC3339Nano)
			tx, err := s.db.BeginTx(r.Context(), nil)
			if err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
				return
			}
			defer tx.Rollback()

			if _, err := tx.ExecContext(r.Context(), `
				INSERT INTO commands (id, task_id, attempt_id, session_id, expected_turn, type, state, recorded_at, updated_at)
				VALUES (?, ?, NULL, NULL, NULL, 'cancel', 'completed', ?, ?)`,
				cmdID, taskID, now, now,
			); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
				return
			}
			res, err := tx.ExecContext(r.Context(), `
				UPDATE tasks SET status = 'cancelled', terminal_reason = 'cancelled', version = version + 1
				WHERE id = ? AND version = ?`, taskID, taskVersion)
			if err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
				return
			}
			if affected, _ := res.RowsAffected(); affected != 1 {
				// H1: the version read above is stale; another writer moved the task first.
				writeError(w, contract.CodeStateConflict,
					fmt.Sprintf("Task version changed: cancel was issued against stale version %d", taskVersion),
					map[string]any{"expectedVersion": taskVersion})
				return
			}
			if _, err := tx.ExecContext(r.Context(), `UPDATE repo_locks SET released_at = ? WHERE task_id = ? AND released_at IS NULL`, now, taskID); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
				return
			}
			if _, err := events.Append(r.Context(), tx, contract.TaskEvent{
				TaskID: taskID,
				Type:   contract.EventTaskCancelled,
				Payload: map[string]any{
					"commandId": cmdID,
					"reason":    "cancelled",
					"transition": map[string]any{
						"from":        "queued",
						"to":          "cancelled",
						"taskVersion": taskVersion + 1,
					},
				},
			}); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
				return
			}
			detail, _ := json.Marshal(map[string]any{"from": "queued", "to": "cancelled", "commandId": cmdID})
			if _, err := tx.ExecContext(r.Context(), `
				INSERT INTO audit_log (actor, actor_role, project_id, task_id, action, command_id, outcome, at, detail)
				VALUES (?, 'member', ?, ?, 'task_cancel_queued', ?, 'completed', ?, ?)`,
				caller.UserID, projectID, taskID, cmdID, now, string(detail),
			); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
				return
			}
			if err := tx.Commit(); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
				return
			}
			if s.broker != nil {
				s.broker.Notify(taskID)
			}
			if queuedAttempt.Valid && queuedAttempt.String != "" && s.opts.CancelDispatcher != nil {
				// The task is already cancelled, so RevokeQueuedDispatch commits the
				// attempt revocation and Pod cleanup and reports ErrStateConflict
				// for the transition it did not perform; that sentinel is expected
				// here and only a real failure is worth a log line.
				if dispatchErr := s.opts.CancelDispatcher(r.Context(), taskID, queuedAttempt.String, cmdID); dispatchErr != nil {
					slog.Warn("queued cancel could not revoke or clean up the dispatched attempt",
						"taskId", taskID, "attemptId", queuedAttempt.String, "err", dispatchErr)
				}
			}
			writeJSON(w, http.StatusOK, CommandReceipt{
				CommandID:      cmdID,
				TaskID:         taskID,
				Type:           "cancel",
				State:          "completed",
				TaskStatus:     "cancelled",
				TerminalReason: "cancelled",
			})
			return
		}

		// Task 101: running -> transition to cancel_requested, record command, emit command_recorded + progress_note(transition), dispatch internal cancel.
		if contract.TaskStatus(taskStatus) == contract.TaskStatusRunning {
			var activeAtt sql.NullString
			_ = s.db.QueryRowContext(r.Context(), `SELECT id FROM attempts WHERE task_id = ? ORDER BY fence DESC LIMIT 1`, taskID).Scan(&activeAtt)

			now := time.Now().UTC().Format(time.RFC3339Nano)
			tx, err := s.db.BeginTx(r.Context(), nil)
			if err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
				return
			}
			defer tx.Rollback()

			var attArg any
			var attPtr *string
			if activeAtt.Valid && activeAtt.String != "" {
				attArg = activeAtt.String
				v := activeAtt.String
				attPtr = &v
			}
			if _, err := tx.ExecContext(r.Context(), `
				INSERT INTO commands (id, task_id, attempt_id, type, state, recorded_at, updated_at)
				VALUES (?, ?, ?, 'cancel', 'recorded', ?, ?)`,
				cmdID, taskID, attArg, now, now,
			); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
				return
			}
			res, err := tx.ExecContext(r.Context(), `
				UPDATE tasks SET status = 'cancel_requested', version = version + 1
				WHERE id = ? AND version = ?`, taskID, taskVersion)
			if err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
				return
			}
			if affected, _ := res.RowsAffected(); affected != 1 {
				// H1: the version read above is stale; another writer moved the task first.
				writeError(w, contract.CodeStateConflict,
					fmt.Sprintf("Task version changed: cancel was issued against stale version %d", taskVersion),
					map[string]any{"expectedVersion": taskVersion})
				return
			}
			if _, err := events.Append(r.Context(), tx, contract.TaskEvent{
				TaskID:    taskID,
				AttemptID: attPtr,
				Type:      contract.EventCommandRecorded,
				Payload:   map[string]any{"commandId": cmdID, "type": "cancel"},
			}); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
				return
			}
			if _, err := events.Append(r.Context(), tx, contract.TaskEvent{
				TaskID:    taskID,
				AttemptID: attPtr,
				Type:      contract.EventProgressNote,
				Payload: map[string]any{
					"commandId": cmdID,
					"summary":   "cancel requested",
					"transition": map[string]any{
						"from":        "running",
						"to":          "cancel_requested",
						"taskVersion": taskVersion + 1,
					},
				},
			}); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
				return
			}
			// H1: audit the running -> cancel_requested transition with its commandId, mirroring the queued branch.
			detail, _ := json.Marshal(map[string]any{"from": "running", "to": "cancel_requested", "commandId": cmdID})
			if _, err := tx.ExecContext(r.Context(), `
				INSERT INTO audit_log (actor, actor_role, project_id, task_id, action, command_id, outcome, at, detail)
				VALUES (?, 'member', ?, ?, 'task_cancel_requested', ?, 'recorded', ?, ?)`,
				caller.UserID, projectID, taskID, cmdID, now, string(detail),
			); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
				return
			}
			if err := tx.Commit(); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
				return
			}
			if s.broker != nil {
				s.broker.Notify(taskID)
			}
			receipt := CommandReceipt{
				CommandID:  cmdID,
				TaskID:     taskID,
				Type:       "cancel",
				State:      "recorded",
				TaskStatus: "cancel_requested",
			}
			if s.opts.CancelDispatcher != nil {
				if dispatchErr := s.opts.CancelDispatcher(r.Context(), taskID, activeAtt.String, cmdID); dispatchErr != nil {
					// The task transition is already committed. Record uncertain delivery even
					// when cancellation of the HTTP request caused the dispatch failure.
					ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
					defer cancel()
					if err := advanceCommandState(ctx, s.db, s.broker, cmdID, "unknown", dispatchErr.Error(), true); err != nil {
						writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
						return
					}
					receipt.State = "unknown"
					receipt.RejectReason = dispatchErr.Error()
				}
			}
			writeJSON(w, http.StatusAccepted, receipt)
			return
		}
	}

	// General command recording (Tasks 24, 188): record in 'recorded' state + emit command_recorded in same tx.
	now := time.Now().UTC().Format(time.RFC3339Nano)
	payloadJSON, _ := json.Marshal(req.Payload)
	tx, err := s.db.BeginTx(r.Context(), nil)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(r.Context(), `
		INSERT INTO commands (id, task_id, type, state, payload, recorded_at, updated_at)
		VALUES (?, ?, ?, 'recorded', ?, ?, ?)`,
		cmdID, taskID, req.Type, string(payloadJSON), now, now,
	); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	if _, err := events.Append(r.Context(), tx, contract.TaskEvent{
		TaskID:  taskID,
		Type:    contract.EventCommandRecorded,
		Payload: map[string]any{"commandId": cmdID, "type": req.Type},
	}); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	if err := tx.Commit(); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	if s.broker != nil {
		s.broker.Notify(taskID)
	}
	writeJSON(w, http.StatusAccepted, CommandReceipt{
		CommandID:  cmdID,
		TaskID:     taskID,
		Type:       req.Type,
		State:      "recorded",
		TaskStatus: taskStatus,
	})
}

func (s *Server) handleGetCommand(w http.ResponseWriter, r *http.Request, caller Caller, taskID, cmdID string) {
	var projectID, taskStatus string
	var termReason sql.NullString
	if err := s.db.QueryRowContext(r.Context(), `SELECT project_id, status, terminal_reason FROM tasks WHERE id = ?`, taskID).
		Scan(&projectID, &taskStatus, &termReason); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, contract.CodeNotFound, "Task not found", nil)
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	if !caller.IsPlatformAdmin {
		_, isMember, err := s.memberRole(r.Context(), projectID, caller.UserID)
		if err != nil || !isMember {
			writeError(w, contract.CodeForbidden, "Project membership required", nil)
			return
		}
	}

	var cmdType, state string
	var rejectReason sql.NullString
	if err := s.db.QueryRowContext(r.Context(), `
		SELECT type, state, reject_reason FROM commands WHERE id = ? AND task_id = ?`, cmdID, taskID).
		Scan(&cmdType, &state, &rejectReason); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, contract.CodeNotFound, "Command not found", nil)
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, CommandReceipt{
		CommandID:      cmdID,
		TaskID:         taskID,
		Type:           cmdType,
		State:          state,
		TaskStatus:     taskStatus,
		TerminalReason: termReason.String,
		RejectReason:   rejectReason.String,
	})
}

// AdvanceCommandState advances a command along one of the 5 signed edges and emits the matching
// frozen event in the same transaction (Tasks 24, 179, 188).
func AdvanceCommandState(ctx context.Context, db *sql.DB, broker *events.Broker, cmdID, toState, rejectReason string) error {
	return advanceCommandState(ctx, db, broker, cmdID, toState, rejectReason, false)
}

func advanceCommandState(ctx context.Context, db *sql.DB, broker *events.Broker, cmdID, toState, rejectReason string, cancelDispatchFailed bool) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var taskID, curState, commandType string
	var attID sql.NullString
	if err := tx.QueryRowContext(ctx, `SELECT task_id, attempt_id, state, type FROM commands WHERE id = ?`, cmdID).
		Scan(&taskID, &attID, &curState, &commandType); err != nil {
		return err
	}

	evType, ok := signedCommandEdges[curState][toState]
	// A cancel dispatch failure is uncertain before worker acceptance, not
	// evidence of acceptance or application. Do not change the normal edges.
	if cancelDispatchFailed && commandType == "cancel" && curState == "recorded" && toState == "unknown" {
		evType, ok = contract.EventCommandUnknown, true
	}
	if !ok {
		return fmt.Errorf("%w: %s -> %s", ErrIllegalCommandEdge, curState, toState)
	}

	now := time.Now().UTC().Format(time.RFC3339Nano)
	var rejArg any
	if rejectReason != "" {
		rejArg = rejectReason
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE commands SET state = ?, reject_reason = COALESCE(?, reject_reason), updated_at = ?
		WHERE id = ?`, toState, rejArg, now, cmdID); err != nil {
		return err
	}

	payload := map[string]any{"commandId": cmdID, "from": curState, "to": toState}
	if rejectReason != "" {
		payload["reason"] = rejectReason
	}
	var attPtr *string
	if attID.Valid && attID.String != "" {
		v := attID.String
		attPtr = &v
	}
	if _, err := events.Append(ctx, tx, contract.TaskEvent{
		TaskID:    taskID,
		AttemptID: attPtr,
		Type:      evType,
		Payload:   payload,
	}); err != nil {
		return err
	}

	if err := tx.Commit(); err != nil {
		return err
	}
	if broker != nil {
		broker.Notify(taskID)
	}
	return nil
}

// ReconcileUnconfirmedCommands marks applied commands older than updated_at + CommandConfirmWindow
// as unknown and emits 1 command_unknown event per command (Task 104).
func ReconcileUnconfirmedCommands(ctx context.Context, db *sql.DB, broker *events.Broker, now time.Time) (int, error) {
	rows, err := db.QueryContext(ctx, `SELECT id, updated_at FROM commands WHERE state = 'applied'`)
	if err != nil {
		return 0, err
	}
	var expired []string
	for rows.Next() {
		var id, upd string
		if err := rows.Scan(&id, &upd); err != nil {
			_ = rows.Close()
			return 0, err
		}
		t, err := time.Parse(time.RFC3339Nano, upd)
		if err != nil {
			t, err = time.Parse(time.RFC3339, upd)
		}
		if err == nil && now.Sub(t) > CommandConfirmWindow {
			expired = append(expired, id)
		}
	}
	_ = rows.Close()

	for _, id := range expired {
		if err := AdvanceCommandState(ctx, db, broker, id, "unknown", ""); err != nil {
			return 0, err
		}
	}
	return len(expired), nil
}

// RejectCancelAndRevertToRunning handles a proven rejected cancel command (Task 189):
// if provenNotApplied && attemptStillActive, atomically transitions command accepted->rejected (command_rejected)
// and reverts task cancel_requested->running with progress_note(payload.transition + reason).
// Otherwise keeps task in cancel_requested.
func RejectCancelAndRevertToRunning(ctx context.Context, db *sql.DB, broker *events.Broker, cmdID, rejectReason string, provenNotApplied, attemptStillActive bool) error {
	if !provenNotApplied || !attemptStillActive {
		// Insufficient evidence: keep task in cancel_requested.
		return AdvanceCommandState(ctx, db, broker, cmdID, "rejected", rejectReason)
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var taskID, curState string
	var attID sql.NullString
	if err := tx.QueryRowContext(ctx, `SELECT task_id, attempt_id, state FROM commands WHERE id = ?`, cmdID).
		Scan(&taskID, &attID, &curState); err != nil {
		return err
	}
	if curState != "accepted" {
		return fmt.Errorf("%w: %s -> rejected", ErrIllegalCommandEdge, curState)
	}

	var taskStatus string
	var taskVersion int64
	if err := tx.QueryRowContext(ctx, `SELECT status, version FROM tasks WHERE id = ?`, taskID).
		Scan(&taskStatus, &taskVersion); err != nil {
		return err
	}
	if taskStatus != string(contract.TaskStatusCancelRequested) {
		return fmt.Errorf("api: task %s is %s, not cancel_requested", taskID, taskStatus)
	}

	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := tx.ExecContext(ctx, `UPDATE commands SET state = 'rejected', reject_reason = ?, updated_at = ? WHERE id = ?`,
		rejectReason, now, cmdID); err != nil {
		return err
	}
	res, err := tx.ExecContext(rctx(ctx), `UPDATE tasks SET status = 'running', version = version + 1 WHERE id = ? AND version = ?`,
		taskID, taskVersion)
	if err != nil {
		return err
	}
	// H1: the version-locked UPDATE matching zero rows means the task moved on; the
	// deferred rollback discards the command state change so no event describes
	// a transition that never happened.
	if affected, _ := res.RowsAffected(); affected != 1 {
		return fmt.Errorf("%w: task %s cancel_requested -> running at version %d matched %d rows", store.ErrVersionConflict, taskID, taskVersion, affected)
	}

	var attPtr *string
	if attID.Valid && attID.String != "" {
		v := attID.String
		attPtr = &v
	}
	if _, err := events.Append(ctx, tx, contract.TaskEvent{
		TaskID:    taskID,
		AttemptID: attPtr,
		Type:      contract.EventCommandRejected,
		Payload:   map[string]any{"commandId": cmdID, "reason": rejectReason},
	}); err != nil {
		return err
	}
	if _, err := events.Append(ctx, tx, contract.TaskEvent{
		TaskID:    taskID,
		AttemptID: attPtr,
		Type:      contract.EventProgressNote,
		Payload: map[string]any{
			"commandId": cmdID,
			"reason":    rejectReason,
			"transition": map[string]any{
				"from":        "cancel_requested",
				"to":          "running",
				"taskVersion": taskVersion + 1,
			},
		},
	}); err != nil {
		return err
	}

	if err := tx.Commit(); err != nil {
		return err
	}
	if broker != nil {
		broker.Notify(taskID)
	}
	return nil
}

func rctx(ctx context.Context) context.Context { return ctx }

// GuardDeliveryDuringCancel blocks delivery/patch/report/callback if task is cancel_requested (Task 190).
func GuardDeliveryDuringCancel(ctx context.Context, db *sql.DB, taskID string) error {
	var status string
	if err := db.QueryRowContext(ctx, `SELECT status FROM tasks WHERE id = ?`, taskID).Scan(&status); err != nil {
		return err
	}
	if contract.TaskStatus(status) == contract.TaskStatusCancelRequested {
		return ErrCancelRequestedNoDelivery
	}
	return nil
}

// GuardNewAttemptDuringCancel blocks creating a new attempt while task is cancel_requested (Task 191).
func GuardNewAttemptDuringCancel(ctx context.Context, db *sql.DB, taskID string) error {
	var status string
	if err := db.QueryRowContext(ctx, `SELECT status FROM tasks WHERE id = ?`, taskID).Scan(&status); err != nil {
		return err
	}
	if contract.TaskStatus(status) == contract.TaskStatusCancelRequested {
		return ErrCancelRequestedNoAttempt
	}
	return nil
}

// ConvergeCancelOnStopProof converges cancel_requested -> cancelled once original UID stop is proven
// (even without an aborted observation), marking attempt aborted + emitting attempt_aborted & task_cancelled
// and releasing repo_locks (Task 102). If stop proof is not confirmed, stays cancel_requested and keeps lease.
func ConvergeCancelOnStopProof(ctx context.Context, db *sql.DB, broker *events.Broker, taskID, attemptID string, uidGoneConfirmed bool) error {
	if !uidGoneConfirmed {
		return ErrCancelStopUnconfirmed
	}
	var taskStatus string
	var taskVersion int64
	if err := db.QueryRowContext(ctx, `SELECT status, version FROM tasks WHERE id = ?`, taskID).Scan(&taskStatus, &taskVersion); err != nil {
		return err
	}
	if contract.TaskStatus(taskStatus) != contract.TaskStatusCancelRequested {
		return fmt.Errorf("api: task %s is %s, not cancel_requested", taskID, taskStatus)
	}

	now := time.Now().UTC().Format(time.RFC3339Nano)
	reason := "cancelled"
	attCopy := attemptID
	if _, err := store.TransitionTask(ctx, db, store.TaskTransitionRequest{
		TaskID:          taskID,
		ExpectedVersion: taskVersion,
		To:              contract.TaskStatusCancelled,
		TerminalReason:  &reason,
		AttemptID:       &attCopy,
		Actor:           "reconciler",
		ActorRole:       "system",
		Evidence:        map[string]any{"uidGoneConfirmed": true, "attemptId": attemptID},
	}); err != nil {
		return err
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx, `UPDATE attempts SET status = 'aborted' WHERE id = ?`, attemptID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE repo_locks SET released_at = ? WHERE task_id = ? AND released_at IS NULL`, now, taskID); err != nil {
		return err
	}
	if _, err := events.Append(ctx, tx, contract.TaskEvent{
		TaskID:    taskID,
		AttemptID: &attCopy,
		Type:      contract.EventAttemptAborted,
		Payload:   map[string]any{"attemptId": attemptID, "reason": "uid_gone_confirmed"},
	}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if broker != nil {
		broker.Notify(taskID)
	}
	return nil
}

// RecordCancelCleanupFailure records a failed cleanup during cancel_requested as a non-transition
// progress_note with the cleanup action and redacted failure reason, keeping cancel_requested & lease (Task 192).
func RecordCancelCleanupFailure(ctx context.Context, db *sql.DB, broker *events.Broker, taskID, attemptID, action, rawErr string) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	attCopy := attemptID
	if _, err := events.Append(ctx, tx, contract.TaskEvent{
		TaskID:    taskID,
		AttemptID: &attCopy,
		Type:      contract.EventProgressNote,
		Payload: map[string]any{
			"cleanupAction": action,
			"failureReason": events.RedactText(rawErr),
		},
	}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if broker != nil {
		broker.Notify(taskID)
	}
	return nil
}
