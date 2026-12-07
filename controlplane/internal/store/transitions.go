// Package store implements the signed task, attempt and command state machines,
// monotonic fence enforcement, atomic state+event+audit transitions, and
// terminal arbitration.
package store

import (
	"errors"
	"fmt"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/contract"
)

var (
	// ErrIllegalTransition is returned when an edge is not in the M0 signed table.
	ErrIllegalTransition = errors.New("store: illegal state transition")
	// ErrTaskTerminal is returned when a task is already in a terminal state.
	ErrTaskTerminal = errors.New("store: task is already terminal")
	// ErrVersionConflict is returned when optimistic locking detects a stale version.
	ErrVersionConflict = errors.New("store: task version conflict")
	// ErrMissingActor is returned when a transition omits actor or actor_role.
	ErrMissingActor = errors.New("store: transition requires actor and actor_role")
	// ErrMissingEvidence is returned when a transition omits trigger evidence.
	ErrMissingEvidence = errors.New("store: transition requires trigger evidence")
	// ErrStaleFence is returned when a write carries a non-current (attemptId, fence).
	ErrStaleFence = errors.New("store: stale attempt or fence")
	// ErrTaskNotFound is returned when the target task does not exist.
	ErrTaskNotFound = errors.New("store: task not found")
)

var signedTaskEdges = map[contract.TaskStatus]map[contract.TaskStatus]struct{}{
	contract.TaskStatusNeedsClassification: {
		contract.TaskStatusQueued:   {},
		contract.TaskStatusRejected: {},
	},
	contract.TaskStatusQueued: {
		contract.TaskStatusStarting:    {},
		contract.TaskStatusFailed:      {},
		contract.TaskStatusFailedStart: {},
		contract.TaskStatusCancelled:   {},
	},
	contract.TaskStatusStarting: {
		contract.TaskStatusRunning:     {},
		contract.TaskStatusFailedStart: {},
	},
	contract.TaskStatusRunning: {
		contract.TaskStatusSucceeded:          {},
		contract.TaskStatusFailedVerification: {},
		contract.TaskStatusFailed:             {},
		contract.TaskStatusCancelRequested:    {},
	},
	contract.TaskStatusCancelRequested: {
		contract.TaskStatusCancelled: {},
		contract.TaskStatusRunning:   {},
	},
}

var signedAttemptEdges = map[contract.AttemptStatus]map[contract.AttemptStatus]struct{}{
	contract.AttemptStatusPlanned: {
		contract.AttemptStatusLaunching:  {},
		contract.AttemptStatusSuperseded: {},
	},
	contract.AttemptStatusLaunching: {
		contract.AttemptStatusBound:        {},
		contract.AttemptStatusLaunchFailed: {},
	},
	contract.AttemptStatusBound: {
		contract.AttemptStatusActive:    {},
		contract.AttemptStatusAbandoned: {},
	},
	contract.AttemptStatusActive: {
		contract.AttemptStatusCompleted: {},
		contract.AttemptStatusFailed:    {},
		contract.AttemptStatusAborted:   {},
		contract.AttemptStatusLost:      {},
	},
}

var signedCommandEdges = map[contract.CommandStatus]map[contract.CommandStatus]struct{}{
	contract.CommandStatusRecorded: {
		contract.CommandStatusAccepted: {},
	},
	contract.CommandStatusAccepted: {
		contract.CommandStatusApplied:  {},
		contract.CommandStatusRejected: {},
	},
	contract.CommandStatusApplied: {
		contract.CommandStatusCompleted: {},
		contract.CommandStatusUnknown:   {},
	},
}

// ValidateTaskTransition checks whether from->to is in the M0 §3 task edge table.
func ValidateTaskTransition(from, to contract.TaskStatus) error {
	if !from.Valid() || !to.Valid() {
		return fmt.Errorf("%w: %s->%s", ErrIllegalTransition, from, to)
	}
	if from.Terminal() {
		return fmt.Errorf("%w: terminal state %s cannot transition to %s", ErrIllegalTransition, from, to)
	}
	next, ok := signedTaskEdges[from]
	if !ok {
		return fmt.Errorf("%w: %s->%s", ErrIllegalTransition, from, to)
	}
	if _, ok := next[to]; !ok {
		return fmt.Errorf("%w: %s->%s", ErrIllegalTransition, from, to)
	}
	return nil
}

// ValidateAttemptTransition checks whether from->to is in the PRD 9.2 attempt edge table.
func ValidateAttemptTransition(from, to contract.AttemptStatus) error {
	if !from.Valid() || !to.Valid() {
		return fmt.Errorf("%w: attempt %s->%s", ErrIllegalTransition, from, to)
	}
	next, ok := signedAttemptEdges[from]
	if !ok {
		return fmt.Errorf("%w: attempt %s->%s", ErrIllegalTransition, from, to)
	}
	if _, ok := next[to]; !ok {
		return fmt.Errorf("%w: attempt %s->%s", ErrIllegalTransition, from, to)
	}
	return nil
}

// ValidateCommandTransition checks whether from->to is in the M0 §3 six-state command edge table.
func ValidateCommandTransition(from, to contract.CommandStatus) error {
	if !from.Valid() || !to.Valid() {
		return fmt.Errorf("%w: command %s->%s", ErrIllegalTransition, from, to)
	}
	next, ok := signedCommandEdges[from]
	if !ok {
		return fmt.Errorf("%w: command %s->%s", ErrIllegalTransition, from, to)
	}
	if _, ok := next[to]; !ok {
		return fmt.Errorf("%w: command %s->%s", ErrIllegalTransition, from, to)
	}
	return nil
}

// TransitionEventType maps a signed task edge (from->to) to its frozen M0 §5 event type.
func TransitionEventType(from, to contract.TaskStatus) (contract.EventType, error) {
	switch to {
	case contract.TaskStatusQueued:
		return contract.EventTaskQueued, nil
	case contract.TaskStatusNeedsClassification:
		return contract.EventTaskClassificationNeeded, nil
	case contract.TaskStatusStarting, contract.TaskStatusCancelRequested:
		return contract.EventProgressNote, nil
	case contract.TaskStatusRunning:
		if from == contract.TaskStatusCancelRequested {
			return contract.EventProgressNote, nil
		}
		return contract.EventTaskStarted, nil
	case contract.TaskStatusSucceeded:
		return contract.EventTaskSucceeded, nil
	case contract.TaskStatusFailed:
		return contract.EventTaskFailed, nil
	case contract.TaskStatusFailedVerification:
		return contract.EventTaskFailedVerification, nil
	case contract.TaskStatusFailedStart:
		return contract.EventTaskFailedStart, nil
	case contract.TaskStatusCancelled:
		return contract.EventTaskCancelled, nil
	case contract.TaskStatusRejected:
		return contract.EventTaskRejected, nil
	case contract.TaskStatusExpired:
		return contract.EventTaskExpired, nil
	default:
		return "", fmt.Errorf("%w: no event mapping for %s->%s", ErrIllegalTransition, from, to)
	}
}
