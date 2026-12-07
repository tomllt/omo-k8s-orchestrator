package reconcile

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/contract"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/events"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/store"
)

var (
	// ErrStalePodUID is returned when an observation or fact arrives from a non-bound Pod UID (Task 88).
	ErrStalePodUID = errors.New("reconcile: stale pod uid or cross-attempt identity")
	// ErrAttemptClosed is returned when a receipt arrives for a closed/terminal attempt (Task 177).
	ErrAttemptClosed = errors.New("reconcile: attempt is closed")
	// ErrStopProofPending is returned when a Pod stop cannot yet be confirmed (Task 176).
	ErrStopProofPending = errors.New("reconcile: pod stop proof not yet confirmed")
	// ErrProcessLostNoRerun is returned when a lost worker process attempts recovery (Task 93).
	ErrProcessLostNoRerun = errors.New("reconcile: worker process lost; refusing to start second execution")
)

// PodFacts captures Kubernetes Pod status observations for reconciliation (Tasks 16, 90, 91, 175).
type PodFacts struct {
	TaskID           string
	AttemptID        string
	PodUID           string
	Scheduled        bool
	ImageReady       bool
	ContainerReady   bool
	ImagePulling     bool
	ImagePullError   string // e.g., "ErrImagePull" or "InvalidImageName"
	Image            string
	Container        string
	ClusterCapacity  bool // true when unschedulable due to cluster capacity
}

// WorkerReceipt is a Worker execution-start receipt bound to (attempt, fence, podUID, processID, inputDigest) (Tasks 92, 93, 177).
type WorkerReceipt struct {
	TaskID      string
	AttemptID   string
	Fence       int64
	PodUID      string
	ProcessID   string
	InputDigest string
	AcceptedAt  time.Time
	RunBudget   time.Duration
}

// AttemptController coordinates UID binding, pod facts, queue reasons, image pull failures,
// execution receipts, stop-proof cleanup, and attempt closure (Tasks 16, 88, 90-93, 175-177).
type AttemptController struct {
	db     *sql.DB
	broker *events.Broker

	mu       sync.Mutex
	receipts map[string]WorkerReceipt // attemptID -> first accepted receipt
	closed   map[string]bool          // attemptID -> closed
}

// NewAttemptController constructs an AttemptController.
func NewAttemptController(db *sql.DB, broker *events.Broker) *AttemptController {
	return &AttemptController{
		db:       db,
		broker:   broker,
		receipts: make(map[string]WorkerReceipt),
		closed:   make(map[string]bool),
	}
}

// BindPodUID binds a Pod UID to the current attempt (advancing attempt -> bound without transitioning the task).
// Stale UIDs or cross-attempt identities are rejected with a `stale_observation` audit record (Task 88).
func (c *AttemptController) BindPodUID(ctx context.Context, taskID, attemptID, podUID string) error {
	var dbTaskID string
	var currentUID sql.NullString
	var projectID string
	err := c.db.QueryRowContext(ctx, `
		SELECT a.task_id, a.pod_uid, t.project_id
		FROM attempts a JOIN tasks t ON t.id = a.task_id
		WHERE a.id = ?`, attemptID).Scan(&dbTaskID, &currentUID, &projectID)
	if err != nil {
		return err
	}
	if dbTaskID != taskID || (currentUID.Valid && currentUID.String != "" && currentUID.String != podUID) {
		detail, _ := json.Marshal(map[string]any{
			"attemptId": attemptID,
			"gotUid":    podUID,
			"boundUid":  currentUID.String,
		})
		_, _ = c.db.ExecContext(ctx, `
			INSERT INTO audit_log (actor, actor_role, project_id, task_id, action, command_id, outcome, at, detail)
			VALUES ('reconciler', 'system', ?, ?, 'stale_observation', ?, 'rejected', ?, ?)`,
			projectID, dbTaskID, attemptID, time.Now().UTC().Format(time.RFC3339Nano), string(detail),
		)
		return ErrStalePodUID
	}

	if currentUID.Valid && currentUID.String == podUID {
		return nil
	}

	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx, `UPDATE attempts SET pod_uid = ?, status = 'bound' WHERE id = ?`, podUID, attemptID); err != nil {
		return err
	}
	attCopy := attemptID
	if _, err := events.Append(ctx, tx, contract.TaskEvent{
		TaskID:    taskID,
		AttemptID: &attCopy,
		Type:      contract.EventAttemptBound,
		Payload:   map[string]any{"podUid": podUID},
	}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if c.broker != nil {
		c.broker.Notify(taskID)
	}
	return nil
}

// ObservePodFacts processes scheduling, image, and readiness facts for the bound Pod UID (Tasks 16, 90, 91, 175).
// - Unbound or mismatched UID is ignored/rejected.
// - Bound-only or scheduled-only stays queued (no starting transition).
// - ClusterCapacity shortage -> queue_reason = "cluster_capacity" (change-only event).
// - ImagePulling -> stays queued with queue_reason = "image_pending" (not terminal).
// - ErrImagePull / InvalidImageName -> queued -> failed_start (reason "image_pull_failed") with redacted diagnostic.
// - ImageReady or ContainerReady -> queued -> starting (never running, never sets run_deadline).
func (c *AttemptController) ObservePodFacts(ctx context.Context, f PodFacts) (contract.TaskStatus, error) {
	var boundUID sql.NullString
	var taskStatus string
	var taskVersion int64
	var curReason sql.NullString
	err := c.db.QueryRowContext(ctx, `
		SELECT a.pod_uid, t.status, t.version, t.queue_reason
		FROM attempts a JOIN tasks t ON t.id = a.task_id
		WHERE a.id = ? AND a.task_id = ?`, f.AttemptID, f.TaskID).
		Scan(&boundUID, &taskStatus, &taskVersion, &curReason)
	if err != nil {
		return "", err
	}
	if !boundUID.Valid || boundUID.String == "" || boundUID.String != f.PodUID {
		return contract.TaskStatus(taskStatus), ErrStalePodUID
	}

	// Task 91: ErrImagePull / InvalidImageName -> failed_start with diagnostic (only when not merely pulling).
	if (f.ImagePullError == "ErrImagePull" || f.ImagePullError == "InvalidImageName") && !f.ImagePulling {
		reason := "image_pull_failed"
		attCopy := f.AttemptID
		res, err := store.TransitionTask(ctx, c.db, store.TaskTransitionRequest{
			TaskID:          f.TaskID,
			ExpectedVersion: taskVersion,
			To:              contract.TaskStatusFailedStart,
			TerminalReason:  &reason,
			AttemptID:       &attCopy,
			Actor:           "reconciler",
			ActorRole:       "system",
			Evidence: map[string]any{
				"image":     f.Image,
				"container": f.Container,
				"reason":    events.RedactText(f.ImagePullError),
				"podUid":    f.PodUID,
			},
		})
		if err != nil {
			return "", err
		}
		c.CloseAttempt(ctx, f.AttemptID)
		return res.To, nil
	}

	// Tasks 90 & 175: queue_reason updates (cluster_capacity / image_pending / cleared).
	desiredReason := ""
	switch {
	case f.ClusterCapacity:
		desiredReason = "cluster_capacity"
	case f.ImagePulling:
		desiredReason = "image_pending"
	}
	if desiredReason != curReason.String {
		tx, err := c.db.BeginTx(ctx, nil)
		if err != nil {
			return "", err
		}
		defer tx.Rollback()
		var reasonArg any = nil
		if desiredReason != "" {
			reasonArg = desiredReason
		}
		if _, err := tx.ExecContext(ctx, `UPDATE tasks SET queue_reason = ? WHERE id = ?`, reasonArg, f.TaskID); err != nil {
			return "", err
		}
		attCopy := f.AttemptID
		if _, err := events.Append(ctx, tx, contract.TaskEvent{
			TaskID:    f.TaskID,
			AttemptID: &attCopy,
			Type:      contract.EventTaskQueued,
			Payload:   map[string]any{"queueReason": desiredReason},
		}); err != nil {
			return "", err
		}
		if err := tx.Commit(); err != nil {
			return "", err
		}
		if c.broker != nil {
			c.broker.Notify(f.TaskID)
		}
	}

	// Task 16: ImageReady or ContainerReady advances queued -> starting (never running, never sets run_deadline).
	if contract.TaskStatus(taskStatus) == contract.TaskStatusQueued && (f.ImageReady || f.ContainerReady) {
		attCopy := f.AttemptID
		res, err := store.TransitionTask(ctx, c.db, store.TaskTransitionRequest{
			TaskID:          f.TaskID,
			ExpectedVersion: taskVersion,
			To:              contract.TaskStatusStarting,
			AttemptID:       &attCopy,
			Actor:           "reconciler",
			ActorRole:       "system",
			Evidence: map[string]any{
				"podUid":         f.PodUID,
				"imageReady":     f.ImageReady,
				"containerReady": f.ContainerReady,
			},
		})
		if err != nil {
			return "", err
		}
		return res.To, nil
	}

	return contract.TaskStatus(taskStatus), nil
}

// AcceptWorkerReceipt validates a bound Worker execution receipt, transitions starting -> running,
// and computes run_deadline from receipt acceptance time (Tasks 92, 93, 177).
func (c *AttemptController) AcceptWorkerReceipt(ctx context.Context, r WorkerReceipt) (WorkerReceipt, time.Time, error) {
	c.mu.Lock()
	if c.closed[r.AttemptID] {
		c.mu.Unlock()
		return WorkerReceipt{}, time.Time{}, ErrAttemptClosed
	}
	if prev, ok := c.receipts[r.AttemptID]; ok {
		c.mu.Unlock()
		// Task 93: same process/binding/input replay returns same receipt; different process refuses second execution.
		if prev.ProcessID == r.ProcessID && prev.PodUID == r.PodUID && prev.InputDigest == r.InputDigest && prev.Fence == r.Fence {
			return prev, prev.AcceptedAt.Add(prev.RunBudget), nil
		}
		return WorkerReceipt{}, time.Time{}, ErrProcessLostNoRerun
	}
	c.mu.Unlock()

	var dbTaskID, attStatus, taskStatus string
	var dbFence, taskVersion int64
	var boundUID sql.NullString
	err := c.db.QueryRowContext(ctx, `
		SELECT a.task_id, a.fence, a.status, a.pod_uid, t.status, t.version
		FROM attempts a JOIN tasks t ON t.id = a.task_id
		WHERE a.id = ?`, r.AttemptID).
		Scan(&dbTaskID, &dbFence, &attStatus, &boundUID, &taskStatus, &taskVersion)
	if err != nil {
		return WorkerReceipt{}, time.Time{}, err
	}

	// Task 177: closed/terminal task or attempt rejects new receipts.
	if attStatus == "completed" || attStatus == "failed" || attStatus == "aborted" || attStatus == "abandoned" ||
		taskStatus == string(contract.TaskStatusSucceeded) || taskStatus == string(contract.TaskStatusFailed) ||
		taskStatus == string(contract.TaskStatusCancelled) || taskStatus == string(contract.TaskStatusFailedStart) {
		return WorkerReceipt{}, time.Time{}, ErrAttemptClosed
	}

	if dbTaskID != r.TaskID || dbFence != r.Fence || !boundUID.Valid || boundUID.String != r.PodUID {
		return WorkerReceipt{}, time.Time{}, ErrStalePodUID
	}

	if r.AcceptedAt.IsZero() {
		r.AcceptedAt = time.Now().UTC()
	}
	if r.RunBudget <= 0 {
		r.RunBudget = 10 * time.Minute
	}
	runDeadline := r.AcceptedAt.Add(r.RunBudget).UTC()

	attCopy := r.AttemptID
	if _, err := store.TransitionTask(ctx, c.db, store.TaskTransitionRequest{
		TaskID:          r.TaskID,
		ExpectedVersion: taskVersion,
		To:              contract.TaskStatusRunning,
		AttemptID:       &attCopy,
		Actor:           "reconciler",
		ActorRole:       "system",
		Evidence: map[string]any{
			"podUid":      r.PodUID,
			"processId":   r.ProcessID,
			"inputDigest": r.InputDigest,
			"acceptedAt":  r.AcceptedAt.Format(time.RFC3339Nano),
		},
	}); err != nil {
		return WorkerReceipt{}, time.Time{}, err
	}

	if _, err := c.db.ExecContext(ctx, `UPDATE attempts SET status = 'active', run_deadline = ? WHERE id = ?`,
		contract.FormatDeadline(runDeadline), r.AttemptID); err != nil {
		return WorkerReceipt{}, time.Time{}, err
	}

	c.mu.Lock()
	c.receipts[r.AttemptID] = r
	c.mu.Unlock()
	return r, runDeadline, nil
}

// CloseAttempt marks an attempt closed after its task reaches a terminal state (Task 177).
func (c *AttemptController) CloseAttempt(ctx context.Context, attemptID string) {
	c.mu.Lock()
	c.closed[attemptID] = true
	c.mu.Unlock()
	_, _ = c.db.ExecContext(ctx, `UPDATE attempts SET status = 'abandoned' WHERE id = ? AND status IN ('planned','launching','bound','active')`, attemptID)
}

// StopProofDeleter deletes a Pod by (name, uid) and reports whether stop is confirmed (Task 176).
type StopProofDeleter interface {
	DeleteWithUIDPrecondition(ctx context.Context, podName, podUID string) (confirmedStopped bool, err error)
}

// CleanupTimedOutPod deletes a timed-out/revoked Pod using UID precondition and releases
// its repo_lock lease ONLY after stop proof is confirmed (Task 176).
func (c *AttemptController) CleanupTimedOutPod(ctx context.Context, deleter StopProofDeleter, taskID, attemptID, podName, podUID string) error {
	confirmed, err := deleter.DeleteWithUIDPrecondition(ctx, podName, podUID)
	if err != nil {
		return err
	}
	if !confirmed {
		return ErrStopProofPending
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err = c.db.ExecContext(ctx, `UPDATE repo_locks SET released_at = ? WHERE task_id = ? AND released_at IS NULL`, now, taskID)
	if err != nil {
		return err
	}
	c.CloseAttempt(ctx, attemptID)
	return nil
}
