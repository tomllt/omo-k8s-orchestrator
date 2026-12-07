// Package admission implements explainable queue decisions, single-writer repo
// locks, reason-change-only event emission, idempotent quota reservation,
// classification/queue/start/run timeout scanners, and stop-proof lease release.
package admission

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/contract"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/events"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/store"
)

const (
	ReasonProjectConcurrency = "project_concurrency"
	ReasonRepoWriteLock      = "repo_write_lock"
	ReasonClusterCapacity    = "cluster_capacity"
	ReasonImagePending       = "image_pending"
)

// Decision is the result of evaluating admission for one queued task.
type Decision struct {
	Admitted     bool
	QueueReason  string
	HolderTaskID string
	ReservedNew  bool
}

// EvaluateAndReserve evaluates project concurrency quota and repo write lock
// for taskID inside a single transaction.
//   - If blocked: updates tasks.queue_reason and appends task_queued ONLY if the
//     queue reason changed (Task 73).
//   - If admitted: acquires the repo_locks row idempotently (Task 186) and clears
//     tasks.queue_reason.
func EvaluateAndReserve(ctx context.Context, db *sql.DB, taskID, repoURL string) (Decision, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return Decision{}, fmt.Errorf("admission: begin tx: %w", err)
	}
	defer tx.Rollback()

	var (
		projectID  string
		status     string
		prevReason sql.NullString
		maxConc    int
	)
	err = tx.QueryRowContext(
		ctx,
		`SELECT t.project_id, t.status, t.queue_reason, p.max_concurrency
		 FROM tasks t
		 INNER JOIN projects p ON p.id = t.project_id
		 WHERE t.id = ?`,
		taskID,
	).Scan(&projectID, &status, &prevReason, &maxConc)
	if err != nil {
		return Decision{}, fmt.Errorf("admission: load task: %w", err)
	}
	if status != string(contract.TaskStatusQueued) {
		return Decision{}, fmt.Errorf("admission: task %s is %s, not queued", taskID, status)
	}

	// Check if this task already holds an unreleased lock (idempotent repeated admission: Task 186).
	var alreadyHeld int
	if repoURL != "" {
		_ = tx.QueryRowContext(
			ctx,
			`SELECT COUNT(*) FROM repo_locks WHERE project_id = ? AND repo_url = ? AND task_id = ? AND released_at IS NULL`,
			projectID, repoURL, taskID,
		).Scan(&alreadyHeld)
	}
	if alreadyHeld > 0 {
		if _, err := tx.ExecContext(ctx, `UPDATE tasks SET queue_reason = NULL WHERE id = ?`, taskID); err != nil {
			return Decision{}, err
		}
		if err := tx.Commit(); err != nil {
			return Decision{}, err
		}
		return Decision{Admitted: true, ReservedNew: false}, nil
	}

	// 1. Check project concurrency quota (counts non-terminal active leases:
	//    attempts in planned/launching/bound/active — including timed-out tasks
	//    whose attempts have not yet received stop proof, Task 74).
	var activeLeases int
	if err := tx.QueryRowContext(
		ctx,
		`SELECT COUNT(DISTINCT a.task_id)
		 FROM attempts a
		 INNER JOIN tasks t ON t.id = a.task_id
		 WHERE t.project_id = ? AND a.task_id <> ?
		   AND a.status IN ('planned','launching','bound','active')`,
		projectID, taskID,
	).Scan(&activeLeases); err != nil {
		return Decision{}, fmt.Errorf("admission: count active leases: %w", err)
	}
	// Also count tasks in starting/running/cancel_requested without attempts yet.
	var activeTasksNoAttempt int
	if err := tx.QueryRowContext(
		ctx,
		`SELECT COUNT(*) FROM tasks t
		 WHERE t.project_id = ? AND t.id <> ?
		   AND t.status IN ('starting','running','cancel_requested')
		   AND NOT EXISTS (SELECT 1 FROM attempts a WHERE a.task_id = t.id AND a.status IN ('planned','launching','bound','active'))`,
		projectID, taskID,
	).Scan(&activeTasksNoAttempt); err != nil {
		return Decision{}, fmt.Errorf("admission: count active tasks: %w", err)
	}
	if activeLeases+activeTasksNoAttempt >= maxConc {
		if err := recordQueueReasonIfChanged(ctx, tx, taskID, prevReason.String, ReasonProjectConcurrency, ""); err != nil {
			return Decision{}, err
		}
		if err := tx.Commit(); err != nil {
			return Decision{}, err
		}
		return Decision{Admitted: false, QueueReason: ReasonProjectConcurrency}, nil
	}

	// 2. Acquire the single-writer repo lock (Task 153). The partial unique index
	//    repo_locks_single_unreleased_idx (project_id, repo_url) WHERE released_at IS NULL
	//    is the arbiter, so the conflict target must name that index: a concurrent
	//    admission that commits between our read and this INSERT would otherwise
	//    surface as a UNIQUE constraint error instead of a queue decision (H6).
	//    0 rows inserted means another task holds the unreleased lock.
	if repoURL != "" {
		res, err := tx.ExecContext(
			ctx,
			`INSERT INTO repo_locks (project_id, repo_url, task_id, acquired_at, released_at)
			 VALUES (?, ?, ?, ?, NULL)
			 ON CONFLICT (project_id, repo_url) WHERE released_at IS NULL DO NOTHING`,
			projectID, repoURL, taskID, time.Now().UTC().Format(time.RFC3339Nano),
		)
		if err != nil {
			return Decision{}, fmt.Errorf("admission: acquire repo lock: %w", err)
		}
		inserted, err := res.RowsAffected()
		if err != nil {
			return Decision{}, fmt.Errorf("admission: acquire repo lock: rows affected: %w", err)
		}
		if inserted == 0 {
			var holder string
			err := tx.QueryRowContext(
				ctx,
				`SELECT task_id FROM repo_locks WHERE project_id = ? AND repo_url = ? AND released_at IS NULL AND task_id <> ?`,
				projectID, repoURL, taskID,
			).Scan(&holder)
			if errors.Is(err, sql.ErrNoRows) {
				return Decision{}, fmt.Errorf("admission: repo lock %s/%s conflicted without an unreleased holder", projectID, repoURL)
			}
			if err != nil {
				return Decision{}, fmt.Errorf("admission: read repo lock holder: %w", err)
			}
			if err := recordQueueReasonIfChanged(ctx, tx, taskID, prevReason.String, ReasonRepoWriteLock, holder); err != nil {
				return Decision{}, err
			}
			if err := tx.Commit(); err != nil {
				return Decision{}, err
			}
			return Decision{Admitted: false, QueueReason: ReasonRepoWriteLock, HolderTaskID: holder}, nil
		}
	}

	if _, err := tx.ExecContext(ctx, `UPDATE tasks SET queue_reason = NULL WHERE id = ?`, taskID); err != nil {
		return Decision{}, err
	}
	if err := tx.Commit(); err != nil {
		return Decision{}, err
	}
	return Decision{Admitted: true, ReservedNew: true}, nil
}

func recordQueueReasonIfChanged(ctx context.Context, tx *sql.Tx, taskID, prevReason, newReason, holderTaskID string) error {
	if prevReason == newReason {
		return nil // Task 73: unchanged reason must not append a second task_queued
	}
	if _, err := tx.ExecContext(ctx, `UPDATE tasks SET queue_reason = ? WHERE id = ?`, newReason, taskID); err != nil {
		return err
	}
	payload := map[string]any{"queueReason": newReason}
	if holderTaskID != "" {
		payload["holderTaskId"] = holderTaskID
	}
	_, err := events.Append(ctx, tx, contract.TaskEvent{
		V:       contract.EnvelopeVersion,
		TaskID:  taskID,
		Type:    contract.EventTaskQueued,
		At:      time.Now().UTC().Format(time.RFC3339Nano),
		Payload: payload,
	})
	return err
}

// ReleaseLeaseWithStopProof releases an attempt's lease (converging bound->abandoned
// or active->aborted and releasing repo_locks) ONLY when stop proof is confirmed (Task 74).
// A bare delete receipt or cleanup error is NOT stop proof and must not release.
func ReleaseLeaseWithStopProof(ctx context.Context, db *sql.DB, taskID, attemptID string, fence int64, proof store.StopEvidence) (bool, error) {
	if !store.IsStopEvidence(proof) {
		return false, nil
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()

	curStatus, err := store.ValidateCurrentAttemptFence(ctx, tx, taskID, attemptID, fence)
	if err != nil {
		return false, err
	}

	var target contract.AttemptStatus
	switch curStatus {
	case contract.AttemptStatusBound:
		target = contract.AttemptStatusAbandoned
	case contract.AttemptStatusActive:
		target = contract.AttemptStatusAborted
	default:
		return false, nil
	}

	if err := store.TransitionAttemptWithFence(ctx, tx, taskID, attemptID, fence, target); err != nil {
		return false, err
	}
	nowStr := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := tx.ExecContext(ctx, `UPDATE repo_locks SET released_at = ? WHERE task_id = ? AND released_at IS NULL`, nowStr, taskID); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

// deadlineUpperBound is a SQL prefilter. Comparing against the next whole
// second includes all deadlines in the cutoff second, including legacy UTC
// values without a fraction or with trailing zeros omitted.
func deadlineUpperBound(cutoff time.Time) string {
	return contract.FormatDeadline(cutoff.Truncate(time.Second).Add(time.Second))
}

func deadlineReached(value any, cutoff time.Time) (bool, error) {
	if deadline, ok := value.(time.Time); ok {
		return !deadline.After(cutoff), nil // PostgreSQL timestamp
	}
	text, ok := value.(string)
	if !ok {
		return false, fmt.Errorf("admission: unexpected deadline type %T", value)
	}
	deadline, err := time.Parse(time.RFC3339Nano, text)
	if err != nil {
		// SQLite's created_at default is UTC but uses a space and no zone.
		deadline, err = time.Parse("2006-01-02 15:04:05", text)
	}
	return !deadline.After(cutoff), err
}

// ExpireClassifications scans needs_classification tasks older than cutoff and
// atomically rejects them with terminal_reason='classification_timeout' (Task 11 & 187).
func ExpireClassifications(ctx context.Context, db *sql.DB, cutoff time.Time) (int, error) {
	rows, err := db.QueryContext(
		ctx,
		`SELECT id, version, created_at FROM tasks WHERE status = 'needs_classification' AND created_at <= ?`,
		deadlineUpperBound(cutoff),
	)
	if err != nil {
		return 0, err
	}
	type cand struct {
		id  string
		ver int64
	}
	var cands []cand
	for rows.Next() {
		var c cand
		var deadline any
		if err := rows.Scan(&c.id, &c.ver, &deadline); err != nil {
			rows.Close()
			return 0, err
		}
		if reached, err := deadlineReached(deadline, cutoff); err != nil {
			rows.Close()
			return 0, err
		} else if reached {
			cands = append(cands, c)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}

	reason := "classification_timeout"
	expired := 0
	for _, c := range cands {
		_, err := store.TransitionTask(ctx, db, store.TaskTransitionRequest{
			TaskID:          c.id,
			ExpectedVersion: c.ver,
			To:              contract.TaskStatusRejected,
			TerminalReason:  &reason,
			Actor:           "admission-scanner",
			ActorRole:       "system",
			Evidence:        map[string]any{"reason": reason, "cutoff": cutoff.UTC().Format(time.RFC3339Nano)},
		})
		if err == nil {
			expired++
		}
		// ErrVersionConflict / ErrIllegalTransition means a concurrent classification PATCH won (Task 187).
	}
	return expired, nil
}

// ExpireQueuedTasks scans the tasks table (never attempts) for queued tasks
// whose queued_deadline <= now and converges them to failed/queue_timeout (Task 75).
func ExpireQueuedTasks(ctx context.Context, db *sql.DB, now time.Time) (int, error) {
	rows, err := db.QueryContext(
		ctx,
		`SELECT id, version, queued_deadline FROM tasks WHERE status = 'queued' AND queued_deadline <= ?`,
		deadlineUpperBound(now),
	)
	if err != nil {
		return 0, err
	}
	type cand struct {
		id  string
		ver int64
	}
	var cands []cand
	for rows.Next() {
		var c cand
		var deadline any
		if err := rows.Scan(&c.id, &c.ver, &deadline); err != nil {
			rows.Close()
			return 0, err
		}
		if reached, err := deadlineReached(deadline, now); err != nil {
			rows.Close()
			return 0, err
		} else if reached {
			cands = append(cands, c)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}

	reason := "queue_timeout"
	expired := 0
	for _, c := range cands {
		_, err := store.TransitionTask(ctx, db, store.TaskTransitionRequest{
			TaskID:          c.id,
			ExpectedVersion: c.ver,
			To:              contract.TaskStatusFailed,
			TerminalReason:  &reason,
			Actor:           "admission-scanner",
			ActorRole:       "system",
			Evidence:        map[string]any{"reason": reason, "now": now.UTC().Format(time.RFC3339Nano)},
		})
		if err == nil {
			expired++
		}
	}
	return expired, nil
}

// ExpireStartDeadlines transitions starting tasks whose current bound attempt
// passed start_deadline to failed_start/start_timeout while keeping the bound
// attempt and lease intact until stop proof arrives (Task 76).
func ExpireStartDeadlines(ctx context.Context, db *sql.DB, now time.Time) (int, error) {
	rows, err := db.QueryContext(
		ctx,
		`SELECT t.id, t.version, a.id, a.start_deadline
		 FROM tasks t
		 INNER JOIN attempts a ON a.task_id = t.id
		 WHERE t.status = 'starting' AND a.status = 'bound'
		   AND a.start_deadline <= ?`,
		deadlineUpperBound(now),
	)
	if err != nil {
		return 0, err
	}
	type cand struct {
		taskID    string
		ver       int64
		attemptID string
	}
	var cands []cand
	for rows.Next() {
		var c cand
		var deadline any
		if err := rows.Scan(&c.taskID, &c.ver, &c.attemptID, &deadline); err != nil {
			rows.Close()
			return 0, err
		}
		if reached, err := deadlineReached(deadline, now); err != nil {
			rows.Close()
			return 0, err
		} else if reached {
			cands = append(cands, c)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}

	reason := "start_timeout"
	expired := 0
	for _, c := range cands {
		attID := c.attemptID
		_, err := store.TransitionTask(ctx, db, store.TaskTransitionRequest{
			TaskID:          c.taskID,
			ExpectedVersion: c.ver,
			To:              contract.TaskStatusFailedStart,
			TerminalReason:  &reason,
			AttemptID:       &attID,
			Actor:           "admission-scanner",
			ActorRole:       "system",
			Evidence:        map[string]any{"reason": reason, "attemptId": attID},
		})
		if err == nil {
			expired++
		}
	}
	return expired, nil
}

// ExpireRunDeadlines transitions running tasks whose current active attempt
// passed run_deadline to failed/execution_timeout while keeping the active
// attempt and lease intact until stop proof arrives (Task 170).
func ExpireRunDeadlines(ctx context.Context, db *sql.DB, now time.Time) (int, error) {
	rows, err := db.QueryContext(
		ctx,
		`SELECT t.id, t.version, a.id, a.run_deadline
		 FROM tasks t
		 INNER JOIN attempts a ON a.task_id = t.id
		 WHERE t.status = 'running' AND a.status = 'active'
		   AND a.run_deadline <= ?`,
		deadlineUpperBound(now),
	)
	if err != nil {
		return 0, err
	}
	type cand struct {
		taskID    string
		ver       int64
		attemptID string
	}
	var cands []cand
	for rows.Next() {
		var c cand
		var deadline any
		if err := rows.Scan(&c.taskID, &c.ver, &c.attemptID, &deadline); err != nil {
			rows.Close()
			return 0, err
		}
		if reached, err := deadlineReached(deadline, now); err != nil {
			rows.Close()
			return 0, err
		} else if reached {
			cands = append(cands, c)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}

	reason := "execution_timeout"
	expired := 0
	for _, c := range cands {
		attID := c.attemptID
		_, err := store.TransitionTask(ctx, db, store.TaskTransitionRequest{
			TaskID:          c.taskID,
			ExpectedVersion: c.ver,
			To:              contract.TaskStatusFailed,
			TerminalReason:  &reason,
			AttemptID:       &attID,
			Actor:           "admission-scanner",
			ActorRole:       "system",
			Evidence:        map[string]any{"reason": reason, "attemptId": attID},
		})
		if err == nil {
			expired++
		}
	}
	return expired, nil
}
