// Package dispatch implements the two-phase admission-to-launch dispatcher,
// send-vs-revocation serialization, deterministic Pod specs, egress allowlist
// policies, same-name crash recovery, and late Pod cleanup.
package dispatch

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/contract"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/events"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/store"
)

var (
	// ErrPodAlreadyExists is returned by PodClient.CreatePod when a Pod with the
	// deterministic attempt name already exists in the cluster.
	ErrPodAlreadyExists = errors.New("dispatch: pod already exists")
	// ErrSecretAlreadyExists indicates a reusable Secret owned by this attempt.
	ErrSecretAlreadyExists = errors.New("dispatch: attempt secret already exists")
	// ErrDispatchRevoked is returned when cancellation committed before send.
	ErrDispatchRevoked = errors.New("dispatch: launch revoked before create send")
	// ErrStateConflict is returned by RevokeQueuedDispatch when the task left
	// 'queued' before its status-locked UPDATE ran: the attempt is still
	// revoked, but this caller did not perform the task transition.
	ErrStateConflict = errors.New("dispatch: task state changed before revocation")
)

// PodRecord models a cluster Pod observed or created by the dispatcher.
type PodRecord struct {
	Name      string
	UID       string
	Labels    map[string]string
	AttemptID string
	Fence     int64
	// Runtime facts read back from the Pod status; zero on create.
	Phase          string
	PodIP          string
	Scheduled      bool
	ContainerReady bool
	ImageReady     bool
	ImagePulling   bool
	ImagePullError string
}

// PodClient abstracts Kubernetes Pod create/get/delete with UID preconditions.
type PodClient interface {
	CreatePod(ctx context.Context, spec PodSpec) (PodRecord, error)
	GetPod(ctx context.Context, name string) (PodRecord, bool, error)
	DeletePodByUID(ctx context.Context, name, uid string) error
}

// SecretClient manages attempt-owned Secrets in the Pod client's namespace.
type SecretClient interface {
	CreateSecret(ctx context.Context, name, attemptID string, data map[string][]byte) error
	DeleteSecret(ctx context.Context, name, attemptID string) error
}

// LeafMaterial contains only the certificate, its private key, and public CA trust.
type LeafMaterial struct {
	CertPEM, LeafKeyPEM, TrustCAPEM string
}

// LeafIssuer issues an attempt identity before Kubernetes assigns the Pod UID.
type LeafIssuer interface {
	Issue(attemptID string, fence int64) (LeafMaterial, error)
}

// LaunchIntent is persisted in attempts.launch_intent BEFORE any CreatePod call (Task 12).
type LaunchIntent struct {
	AttemptID    string  `json:"attemptId"`
	TaskID       string  `json:"taskId"`
	Fence        int64   `json:"fence"`
	PodName      string  `json:"podName"`
	Image        string  `json:"image"`
	CreateSentAt *string `json:"createSentAt,omitempty"`
	Revoked      bool    `json:"revoked"`
}

// Dispatcher serializes launch intent commits, revocation checks, and Pod creation.
type Dispatcher struct {
	mu      sync.Mutex
	db      *sql.DB
	broker  *events.Broker
	pods    PodClient
	secrets SecretClient
	issuer  LeafIssuer
	claimed map[string]bool // tracks late/revoked UIDs claimed once (Task 171)

	controlPlaneURL   string        // exposed to Workers as CONTROL_PLANE_URL when set
	workerTokenSecret *SecretKeyRef // exposed to Workers as WORKER_API_TOKEN when set
}

// Option configures a Dispatcher in NewDispatcher.
type Option func(*Dispatcher)

// WithLeafIdentity configures Secret provisioning for Kubernetes dispatch.
func WithLeafIdentity(secrets SecretClient, issuer LeafIssuer) Option {
	return func(d *Dispatcher) {
		d.secrets = secrets
		d.issuer = issuer
	}
}

// WithControlPlaneURL sets the control-plane URL Workers report observations
// to. Empty (the default) emits no CONTROL_PLANE_URL env.
func WithControlPlaneURL(url string) Option {
	return func(d *Dispatcher) { d.controlPlaneURL = url }
}

// WithWorkerTokenSecret sets the Secret key the Worker reads its API token
// from. Nil (the default) emits no WORKER_API_TOKEN env.
func WithWorkerTokenSecret(ref *SecretKeyRef) Option {
	return func(d *Dispatcher) { d.workerTokenSecret = ref }
}

// NewDispatcher constructs a Dispatcher.
func NewDispatcher(db *sql.DB, broker *events.Broker, pods PodClient, opts ...Option) *Dispatcher {
	d := &Dispatcher{
		db:      db,
		broker:  broker,
		pods:    pods,
		claimed: make(map[string]bool),
	}
	for _, opt := range opts {
		opt(d)
	}
	return d
}

// CommitLaunchIntent atomically allocates a monotonic fence, inserts the
// launching attempt with launch_intent, and appends attempt_launching BEFORE
// any Pod create request is permitted (Task 12).
func (d *Dispatcher) CommitLaunchIntent(ctx context.Context, taskID, attemptID, image string) (LaunchIntent, error) {
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return LaunchIntent{}, fmt.Errorf("dispatch: begin intent tx: %w", err)
	}
	defer tx.Rollback()

	var status string
	if err := tx.QueryRowContext(ctx, `SELECT status FROM tasks WHERE id = ?`, taskID).Scan(&status); err != nil {
		return LaunchIntent{}, fmt.Errorf("dispatch: load task: %w", err)
	}
	if status != string(contract.TaskStatusQueued) {
		return LaunchIntent{}, fmt.Errorf("dispatch: task %s is %s, not queued", taskID, status)
	}

	fence, err := store.AllocateAttempt(ctx, tx, taskID, attemptID)
	if err != nil {
		return LaunchIntent{}, err
	}
	if err := store.TransitionAttemptWithFence(ctx, tx, taskID, attemptID, fence, contract.AttemptStatusLaunching); err != nil {
		return LaunchIntent{}, err
	}

	podName := DeterministicPodName(taskID, attemptID, fence)
	intent := LaunchIntent{
		AttemptID: attemptID,
		TaskID:    taskID,
		Fence:     fence,
		PodName:   podName,
		Image:     image,
	}
	intentJSON, _ := json.Marshal(intent)
	if _, err := tx.ExecContext(
		ctx,
		`UPDATE attempts SET pod_name = ?, launch_intent = ? WHERE id = ?`,
		podName, string(intentJSON), attemptID,
	); err != nil {
		return LaunchIntent{}, fmt.Errorf("dispatch: persist launch_intent: %w", err)
	}

	attCopy := attemptID
	if _, err := events.Append(ctx, tx, contract.TaskEvent{
		V:         contract.EnvelopeVersion,
		TaskID:    taskID,
		AttemptID: &attCopy,
		Type:      contract.EventAttemptLaunching,
		At:        time.Now().UTC().Format(time.RFC3339Nano),
		Payload: map[string]any{
			"podName": podName,
			"fence":   fence,
		},
	}); err != nil {
		return LaunchIntent{}, fmt.Errorf("dispatch: append attempt_launching: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return LaunchIntent{}, fmt.Errorf("dispatch: commit intent: %w", err)
	}
	if d.broker != nil {
		d.broker.Notify(taskID)
	}
	return intent, nil
}

// MarkCreateSent records createSentAt on the attempt's launch_intent (Task 77).
// Note: createSentAt only means "may have been sent"; actual transport send
// still re-checks revocation inside the lock.
func (d *Dispatcher) MarkCreateSent(ctx context.Context, attemptID string) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	var raw string
	if err := d.db.QueryRowContext(ctx, `SELECT launch_intent FROM attempts WHERE id = ?`, attemptID).Scan(&raw); err != nil {
		return err
	}
	var intent LaunchIntent
	if err := json.Unmarshal([]byte(raw), &intent); err != nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	intent.CreateSentAt = &now
	b, _ := json.Marshal(intent)
	_, err := d.db.ExecContext(ctx, `UPDATE attempts SET launch_intent = ? WHERE id = ?`, string(b), attemptID)
	return err
}

// RevokeQueuedDispatch revokes a queued task and its attempt before transport
// send (Task 77): the task becomes cancelled and the attempt is fenced off
// (launch_failed for a launch that never became a Pod, abandoned for an
// already bound Pod). A dispatched Pod that already exists is deleted by UID
// with its leaf Secret after the transaction commits, so a queued cancel never
// leaves a running Worker behind (Task 23: revoke dispatch, then clean up).
func (d *Dispatcher) RevokeQueuedDispatch(ctx context.Context, taskID, attemptID string) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var (
		raw       string
		fence     int64
		attStatus string
		podName   sql.NullString
		podUID    sql.NullString
	)
	if err := tx.QueryRowContext(ctx,
		`SELECT launch_intent, fence, status, pod_name, pod_uid FROM attempts WHERE id = ? AND task_id = ?`,
		attemptID, taskID).Scan(&raw, &fence, &attStatus, &podName, &podUID); err != nil {
		return err
	}
	var intent LaunchIntent
	if err := json.Unmarshal([]byte(raw), &intent); err != nil {
		return fmt.Errorf("dispatch: decode launch intent: %w", err)
	}
	intent.Revoked = true
	b, err := json.Marshal(intent)
	if err != nil {
		return fmt.Errorf("dispatch: encode revoked launch intent: %w", err)
	}

	if _, err := tx.ExecContext(ctx, `UPDATE attempts SET launch_intent = ? WHERE id = ?`, string(b), attemptID); err != nil {
		return err
	}
	target := contract.AttemptStatusLaunchFailed
	switch contract.AttemptStatus(attStatus) {
	case contract.AttemptStatusBound:
		target = contract.AttemptStatusAbandoned
	case contract.AttemptStatusPlanned:
		target = contract.AttemptStatusSuperseded
	}
	if err := store.TransitionAttemptWithFence(ctx, tx, taskID, attemptID, fence, target); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `UPDATE tasks SET status = 'cancelled', terminal_reason = 'dispatch_cancelled', version = version + 1 WHERE id = ? AND status = 'queued'`, taskID)
	if err != nil {
		return err
	}
	// H1: zero rows means another writer (the queued cancel command) moved the
	// task off 'queued' first. The attempt revocation above still commits so the
	// launch stays blocked; the sentinel tells the caller this path did not
	// transition the task.
	if affected, err := res.RowsAffected(); err != nil {
		return err
	} else if affected != 1 {
		if err := tx.Commit(); err != nil {
			return err
		}
		if err := d.deleteBoundPod(ctx, podName, podUID); err != nil {
			return fmt.Errorf("%w: task %s (pod cleanup: %v)", ErrStateConflict, taskID, err)
		}
		return fmt.Errorf("%w: task %s", ErrStateConflict, taskID)
	}

	var projectID string
	var version int64
	if err := tx.QueryRowContext(ctx, `SELECT project_id, version FROM tasks WHERE id = ?`, taskID).Scan(&projectID, &version); err != nil {
		return fmt.Errorf("dispatch: read cancelled task: %w", err)
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	ev, err := events.Append(ctx, tx, contract.TaskEvent{
		TaskID:    taskID,
		AttemptID: &attemptID,
		Type:      contract.EventTaskCancelled,
		At:        now,
		Payload: map[string]any{
			"reason": "dispatch_cancelled",
			"transition": map[string]any{
				"from":        string(contract.TaskStatusQueued),
				"to":          string(contract.TaskStatusCancelled),
				"taskVersion": version,
			},
		},
	})
	if err != nil {
		return fmt.Errorf("dispatch: append task_cancelled: %w", err)
	}
	detail, err := json.Marshal(map[string]any{"attemptId": attemptID, "eventCursor": ev.Cursor})
	if err != nil {
		return fmt.Errorf("dispatch: encode cancellation audit: %w", err)
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO audit_log (actor, actor_role, project_id, task_id, action, outcome, at, detail)
		 VALUES ('dispatcher', 'system', ?, ?, 'task_cancel_dispatched', 'completed', ?, ?)`,
		projectID, taskID, now, string(detail),
	); err != nil {
		return fmt.Errorf("dispatch: audit task cancellation: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if d.broker != nil {
		d.broker.Notify(taskID)
	}
	return d.deleteBoundPod(ctx, podName, podUID)
}

// deleteBoundPod removes a Pod that was already created for a cancelled
// attempt, addressed by name and UID so a same-named replacement is never
// touched. An attempt with no recorded Pod is a no-op.
func (d *Dispatcher) deleteBoundPod(ctx context.Context, podName, podUID sql.NullString) error {
	if !podName.Valid || podName.String == "" || !podUID.Valid || podUID.String == "" {
		return nil
	}
	if err := d.pods.DeletePodByUID(ctx, podName.String, podUID.String); err != nil {
		return fmt.Errorf("dispatch: delete pod %s for cancelled attempt: %w", podName.String, err)
	}
	return nil
}

// SendCreateOrRecover re-checks status, fence, and revocation under lock BEFORE
// sending CreatePod (Task 77). On AlreadyExists during crash recovery (Task 78),
// it verifies attempt labels and binds the existing Pod UID without creating a
// second Pod.
func (d *Dispatcher) SendCreateOrRecover(ctx context.Context, taskID, attemptID string) (PodRecord, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	var (
		taskStatus    string
		attemptStatus string
		fence         int64
		rawIntent     string
	)
	err := d.db.QueryRowContext(
		ctx,
		`SELECT t.status, a.status, a.fence, a.launch_intent
		 FROM tasks t
		 INNER JOIN attempts a ON a.task_id = t.id
		 WHERE t.id = ? AND a.id = ?`,
		taskID, attemptID,
	).Scan(&taskStatus, &attemptStatus, &fence, &rawIntent)
	if err != nil {
		return PodRecord{}, err
	}

	var intent LaunchIntent
	if err := json.Unmarshal([]byte(rawIntent), &intent); err != nil {
		return PodRecord{}, err
	}

	// Task 77: if task is no longer queued, attempt is not launching, or revoked -> 0 create requests!
	if taskStatus != string(contract.TaskStatusQueued) || attemptStatus != string(contract.AttemptStatusLaunching) || intent.Revoked {
		return PodRecord{}, ErrDispatchRevoked
	}

	spec := BuildHardenedPodSpec(PodSpecInput{
		TaskID:            taskID,
		AttemptID:         attemptID,
		Fence:             fence,
		Image:             intent.Image,
		ControlPlaneURL:   d.controlPlaneURL,
		WorkerTokenSecret: d.workerTokenSecret,
	})

	if d.secrets != nil {
		leaf, err := d.issuer.Issue(attemptID, fence)
		if err != nil {
			return PodRecord{}, fmt.Errorf("dispatch: issue leaf identity for attempt %s: %w", attemptID, err)
		}
		err = d.secrets.CreateSecret(ctx, spec.LeafIdentitySecretName, attemptID, map[string][]byte{
			"leaf.crt": []byte(leaf.CertPEM),
			"leaf.key": []byte(leaf.LeafKeyPEM),
			"ca.crt":   []byte(leaf.TrustCAPEM),
		})
		if err != nil && !errors.Is(err, ErrSecretAlreadyExists) {
			return PodRecord{}, fmt.Errorf("dispatch: create leaf identity secret %s: %w", spec.LeafIdentitySecretName, err)
		}
	}

	rec, err := d.pods.CreatePod(ctx, spec)
	if errors.Is(err, ErrPodAlreadyExists) {
		// Task 78: AlreadyExists is NOT ownership proof on its own; verify labels!
		existing, found, gerr := d.pods.GetPod(ctx, spec.Name)
		if gerr != nil || !found {
			return PodRecord{}, fmt.Errorf("dispatch: recover existing pod %s: %v", spec.Name, gerr)
		}
		if existing.Labels["omo.dev/attempt-id"] != attemptID || existing.Labels["omo.dev/task-id"] != taskID {
			return PodRecord{}, fmt.Errorf("dispatch: existing pod %s does not belong to attempt %s", spec.Name, attemptID)
		}
		rec = existing
	} else if err != nil {
		return PodRecord{}, err
	}

	// Bind Pod UID and advance attempt launching -> bound.
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return PodRecord{}, err
	}
	defer tx.Rollback()

	// Re-check the task inside the binding transaction: a cancel may have
	// committed after the guard above but before this bind.
	var currentTaskStatus string
	if err := tx.QueryRowContext(ctx, `SELECT status FROM tasks WHERE id = ?`, taskID).Scan(&currentTaskStatus); err != nil {
		return PodRecord{}, err
	}
	if currentTaskStatus != string(contract.TaskStatusQueued) {
		if err := store.TransitionAttemptWithFence(ctx, tx, taskID, attemptID, fence, contract.AttemptStatusLaunchFailed); err != nil {
			_ = tx.Rollback()
			return PodRecord{}, err
		}
		if err := tx.Commit(); err != nil {
			return PodRecord{}, err
		}
		name := sql.NullString{String: rec.Name, Valid: rec.Name != ""}
		uid := sql.NullString{String: rec.UID, Valid: rec.UID != ""}
		if cleanupErr := d.deleteBoundPod(ctx, name, uid); cleanupErr != nil {
			return PodRecord{}, fmt.Errorf("dispatch: task %s left queued before bind (late pod cleanup: %v)", taskID, cleanupErr)
		}
		return PodRecord{}, fmt.Errorf("%w: task %s left queued before bind", ErrDispatchRevoked, taskID)
	}
	if err := store.TransitionAttemptWithFence(ctx, tx, taskID, attemptID, fence, contract.AttemptStatusBound); err != nil {
		// The cancel path may have committed between the guard above and this
		// binding. The Pod this call created is then unowned: delete it by UID
		// (and its attempt Secret) instead of leaking a Worker nobody can reach.
		_ = tx.Rollback()
		name := sql.NullString{String: rec.Name, Valid: rec.Name != ""}
		uid := sql.NullString{String: rec.UID, Valid: rec.UID != ""}
		if cleanupErr := d.deleteBoundPod(ctx, name, uid); cleanupErr != nil {
			return PodRecord{}, fmt.Errorf("%w (late pod cleanup: %v)", err, cleanupErr)
		}
		return PodRecord{}, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE attempts SET pod_uid = ? WHERE id = ?`, rec.UID, attemptID); err != nil {
		return PodRecord{}, err
	}
	attCopy := attemptID
	if _, err := events.Append(ctx, tx, contract.TaskEvent{
		V:         contract.EnvelopeVersion,
		TaskID:    taskID,
		AttemptID: &attCopy,
		Type:      contract.EventAttemptBound,
		At:        time.Now().UTC().Format(time.RFC3339Nano),
		Payload:   map[string]any{"podName": rec.Name, "podUid": rec.UID},
	}); err != nil {
		return PodRecord{}, err
	}
	if err := tx.Commit(); err != nil {
		return PodRecord{}, err
	}
	// A cancel may have committed while this transaction was still open; then
	// the binding above can land after the cancel's own pod cleanup. Re-check
	// and compensate so the Worker is not left running unowned.
	var finalTaskStatus string
	if err := d.db.QueryRowContext(ctx, `SELECT status FROM tasks WHERE id = ?`, taskID).Scan(&finalTaskStatus); err == nil && finalTaskStatus != string(contract.TaskStatusQueued) {
		ctx2, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		cx, err := d.db.BeginTx(ctx2, nil)
		if err == nil {
			_ = store.TransitionAttemptWithFence(ctx2, cx, taskID, attemptID, fence, contract.AttemptStatusAbandoned)
			_ = cx.Commit()
		}
		name := sql.NullString{String: rec.Name, Valid: rec.Name != ""}
		uid := sql.NullString{String: rec.UID, Valid: rec.UID != ""}
		if cleanupErr := d.deleteBoundPod(ctx2, name, uid); cleanupErr != nil {
			return PodRecord{}, fmt.Errorf("dispatch: task %s left queued after bind (late pod cleanup: %v)", taskID, cleanupErr)
		}
		return PodRecord{}, fmt.Errorf("%w: task %s left queued after bind", ErrDispatchRevoked, taskID)
	}
	return rec, nil
}

// CleanupLatePod claims a revoked/late-appearing Pod at most once and deletes
// it with UID precondition without executing or creating a new attempt (Task 171).
func (d *Dispatcher) CleanupLatePod(ctx context.Context, pod PodRecord) (bool, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	if d.claimed[pod.UID] {
		return false, nil // already claimed once
	}
	if pod.AttemptID == "" {
		pod.AttemptID = pod.Labels["omo.dev/attempt-id"]
	}
	// Keep the attempt ID across retries even if the first call deleted the
	// Pod but could not delete its Secret.
	if deleter, ok := d.pods.(interface {
		DeleteAttemptPodByUID(context.Context, PodRecord) error
	}); ok && pod.AttemptID != "" {
		if err := deleter.DeleteAttemptPodByUID(ctx, pod); err != nil {
			return false, err
		}
	} else {
		if err := d.pods.DeletePodByUID(ctx, pod.Name, pod.UID); err != nil {
			return false, err
		}
		if d.secrets != nil && pod.AttemptID != "" {
			if err := d.secrets.DeleteSecret(ctx, LeafIdentitySecretName(pod.AttemptID), pod.AttemptID); err != nil {
				return false, err
			}
		}
	}
	d.claimed[pod.UID] = true
	return true, nil
}
