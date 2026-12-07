package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/contract"
)

// AllocateAttempt reserves the next strictly monotonic fence for taskID inside
// the caller's transaction and inserts a new planned attempt row.
func AllocateAttempt(ctx context.Context, tx *sql.Tx, taskID, attemptID string) (int64, error) {
	if tx == nil {
		return 0, errors.New("store: tx is required")
	}
	var nextFence int64
	if err := tx.QueryRowContext(
		ctx,
		`SELECT COALESCE(MAX(fence), 0) + 1 FROM attempts WHERE task_id = ?`,
		taskID,
	).Scan(&nextFence); err != nil {
		return 0, fmt.Errorf("store: compute next fence: %w", err)
	}
	if _, err := tx.ExecContext(
		ctx,
		`INSERT INTO attempts (id, task_id, fence, status) VALUES (?, ?, ?, ?)`,
		attemptID, taskID, nextFence, string(contract.AttemptStatusPlanned),
	); err != nil {
		return 0, fmt.Errorf("store: insert attempt: %w", err)
	}
	return nextFence, nil
}

// ValidateCurrentAttemptFence verifies that (attemptID, fence) matches the
// highest-fence attempt currently bound to taskID.
func ValidateCurrentAttemptFence(ctx context.Context, tx *sql.Tx, taskID, attemptID string, fence int64) (contract.AttemptStatus, error) {
	var (
		currentID     string
		currentFence  int64
		currentStatus string
	)
	err := tx.QueryRowContext(
		ctx,
		`SELECT id, fence, status FROM attempts WHERE task_id = ? ORDER BY fence DESC LIMIT 1`,
		taskID,
	).Scan(&currentID, &currentFence, &currentStatus)
	if errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("%w: no attempts for task %s", ErrStaleFence, taskID)
	}
	if err != nil {
		return "", fmt.Errorf("store: load current attempt: %w", err)
	}
	if currentID != attemptID || currentFence != fence {
		return "", fmt.Errorf("%w: got (%s, %d), current (%s, %d)", ErrStaleFence, attemptID, fence, currentID, currentFence)
	}
	return contract.AttemptStatus(currentStatus), nil
}

// TransitionAttemptWithFence validates the current (attemptID, fence) pair and
// advances the attempt status along a signed PRD 9.2 edge.
func TransitionAttemptWithFence(ctx context.Context, tx *sql.Tx, taskID, attemptID string, fence int64, to contract.AttemptStatus) error {
	currentStatus, err := ValidateCurrentAttemptFence(ctx, tx, taskID, attemptID, fence)
	if err != nil {
		return err
	}
	if err := ValidateAttemptTransition(currentStatus, to); err != nil {
		return err
	}
	res, err := tx.ExecContext(
		ctx,
		`UPDATE attempts SET status = ? WHERE id = ? AND task_id = ? AND fence = ?`,
		string(to), attemptID, taskID, fence,
	)
	if err != nil {
		return fmt.Errorf("store: update attempt status: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("store: attempt rows affected: %w", err)
	}
	if affected != 1 {
		return ErrStaleFence
	}
	return nil
}
