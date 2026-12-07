package dispatch

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
)

// PersistedExecutionInput represents the durable execution_input snapshot stored in tasks (Task 87).
type PersistedExecutionInput struct {
	RepoURL    string `json:"repoUrl"`
	BaseCommit string `json:"baseCommit"`
	Image      string `json:"image"`
	Prompt     string `json:"prompt"`
}

// RedispatchFromStorage rebuilds the launch request solely from persisted DB state
// (no in-memory cache), ensuring a task creates at most one initial attempt across restarts (Task 87).
func (d *Dispatcher) RedispatchFromStorage(ctx context.Context, taskID string) (LaunchIntent, PodRecord, error) {
	var rawInput sql.NullString
	var status string
	if err := d.db.QueryRowContext(ctx, `SELECT status, execution_input FROM tasks WHERE id = ?`, taskID).Scan(&status, &rawInput); err != nil {
		return LaunchIntent{}, PodRecord{}, fmt.Errorf("dispatch: load persisted task %s: %w", taskID, err)
	}
	if !rawInput.Valid || rawInput.String == "" {
		return LaunchIntent{}, PodRecord{}, fmt.Errorf("dispatch: task %s has no persisted execution_input", taskID)
	}

	var input PersistedExecutionInput
	if err := json.Unmarshal([]byte(rawInput.String), &input); err != nil {
		return LaunchIntent{}, PodRecord{}, fmt.Errorf("dispatch: decode execution_input: %w", err)
	}
	if input.Image == "" {
		input.Image = "omo-worker:default"
	}

	// Reuse existing initial attempt if one already exists (idempotent across restart).
	var existingAttemptID, attStatus string
	var rawIntent, podName, podUID sql.NullString
	err := d.db.QueryRowContext(ctx, `
		SELECT id, status, launch_intent, pod_name, pod_uid
		FROM attempts WHERE task_id = ? ORDER BY fence ASC LIMIT 1`, taskID).
		Scan(&existingAttemptID, &attStatus, &rawIntent, &podName, &podUID)
	if err == nil && existingAttemptID != "" {
		var intent LaunchIntent
		if rawIntent.Valid {
			_ = json.Unmarshal([]byte(rawIntent.String), &intent)
		}
		if podName.Valid && podName.String != "" && podUID.Valid && podUID.String != "" {
			if rec, ok, gerr := d.pods.GetPod(ctx, podName.String); gerr == nil && ok {
				return intent, rec, nil
			}
			return intent, PodRecord{Name: podName.String, UID: podUID.String, AttemptID: existingAttemptID}, nil
		}
		rec, err := d.SendCreateOrRecover(ctx, taskID, existingAttemptID)
		return intent, rec, err
	}

	attemptID := "att_init_" + taskID
	intent, err := d.CommitLaunchIntent(ctx, taskID, attemptID, input.Image)
	if err != nil {
		return LaunchIntent{}, PodRecord{}, err
	}
	rec, err := d.SendCreateOrRecover(ctx, taskID, attemptID)
	return intent, rec, err
}
