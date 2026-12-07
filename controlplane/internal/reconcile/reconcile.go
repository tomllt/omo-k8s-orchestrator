// Package reconcile implements control-plane startup adoption of running
// attempts and UID-preconditioned orphan Pod cleanup that never rewrites
// committed terminal task states.
package reconcile

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/contract"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/dispatch"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/events"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/store"
)

// StartupSummary reports what a startup reconciliation pass adopted and cleaned.
type StartupSummary struct {
	AdoptedAttempts []string
	CleanedOrphans  []string
	DoubleStarts    int
}

// Reconciler reconciles DB attempts against observed cluster Pods.
type Reconciler struct {
	db     *sql.DB
	broker *events.Broker
	pods   dispatch.PodClient
}

// NewReconciler constructs a startup/periodic reconciler.
func NewReconciler(db *sql.DB, broker *events.Broker, pods dispatch.PodClient) *Reconciler {
	return &Reconciler{db: db, broker: broker, pods: pods}
}

// ReconcileStartup scans active/bound attempts against observedPods:
//   - Running task + matching live Pod UID -> adopt without starting twice (Task 14).
//   - Committed terminal task + lingering orphan Pod -> delete Pod by UID,
//     converge attempt to abandoned/lost and emit attempt event, NEVER rewriting
//     the task's committed terminal status (Task 154).
func (r *Reconciler) ReconcileStartup(ctx context.Context, observedPods []dispatch.PodRecord) (StartupSummary, error) {
	podByUID := make(map[string]dispatch.PodRecord, len(observedPods))
	for _, p := range observedPods {
		podByUID[p.UID] = p
	}

	rows, err := r.db.QueryContext(
		ctx,
		`SELECT a.id, a.task_id, a.fence, a.status, COALESCE(a.pod_name, ''), COALESCE(a.pod_uid, ''), t.status
		 FROM attempts a
		 INNER JOIN tasks t ON t.id = a.task_id
		 WHERE a.status IN ('bound', 'active')`,
	)
	if err != nil {
		return StartupSummary{}, fmt.Errorf("reconcile: query attempts: %w", err)
	}
	type row struct {
		attemptID, taskID, aStatus, podName, podUID, tStatus string
		fence                                                int64
	}
	var items []row
	for rows.Next() {
		var it row
		if err := rows.Scan(&it.attemptID, &it.taskID, &it.fence, &it.aStatus, &it.podName, &it.podUID, &it.tStatus); err != nil {
			rows.Close()
			return StartupSummary{}, err
		}
		items = append(items, it)
	}
	rows.Close()

	var sum StartupSummary
	for _, it := range items {
		ts := contract.TaskStatus(it.tStatus)
		as := contract.AttemptStatus(it.aStatus)

		if !ts.Terminal() {
			// Task 14: adopt running/starting attempt in-place; zero double starts.
			if _, alive := podByUID[it.podUID]; alive {
				sum.AdoptedAttempts = append(sum.AdoptedAttempts, it.attemptID)
				continue
			}
		}

		// Task 154: task is already terminal (or pod is orphaned) -> delete orphan Pod by UID,
		// converge attempt to abandoned/lost, emit attempt event, NEVER touch task terminal status.
		if pod, alive := podByUID[it.podUID]; alive && ts.Terminal() {
			if err := r.pods.DeletePodByUID(ctx, pod.Name, pod.UID); err != nil {
				return sum, fmt.Errorf("reconcile: delete orphan pod %s: %w", pod.Name, err)
			}
			targetAttempt := contract.AttemptStatusAbandoned
			evType := contract.EventAttemptAbandoned
			if as == contract.AttemptStatusActive {
				targetAttempt = contract.AttemptStatusLost
				evType = contract.EventAttemptLost
			}
			tx, err := r.db.BeginTx(ctx, nil)
			if err != nil {
				return sum, err
			}
			if err := store.TransitionAttemptWithFence(ctx, tx, it.taskID, it.attemptID, it.fence, targetAttempt); err != nil {
				_ = tx.Rollback()
				return sum, err
			}
			attCopy := it.attemptID
			if _, err := events.Append(ctx, tx, contract.TaskEvent{
				V:         contract.EnvelopeVersion,
				TaskID:    it.taskID,
				AttemptID: &attCopy,
				Type:      evType,
				At:        time.Now().UTC().Format(time.RFC3339Nano),
				Payload:   map[string]any{"podUid": pod.UID, "reason": "orphan_cleanup"},
			}); err != nil {
				_ = tx.Rollback()
				return sum, err
			}
			if err := tx.Commit(); err != nil {
				return sum, err
			}
			sum.CleanedOrphans = append(sum.CleanedOrphans, pod.UID)
		}
	}
	return sum, nil
}
