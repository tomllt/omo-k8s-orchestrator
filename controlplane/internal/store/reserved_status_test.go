package store_test

import (
	"errors"
	"testing"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/contract"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/store"
)

// waiting_approval and expired are frozen in the v1.0 vocabulary but reserved
// for v1.1: no signed edge enters them, so the event mapping for expired is
// present yet unreachable. Pinning both halves keeps a future edit from
// half-enabling one of them by adding an edge or an event mapping alone.
func TestReservedStatusesAreUnreachable(t *testing.T) {
	for _, to := range []contract.TaskStatus{contract.TaskStatusWaitingApproval, contract.TaskStatusExpired} {
		for _, from := range contract.TaskStatuses {
			if err := store.ValidateTaskTransition(from, to); !errors.Is(err, store.ErrIllegalTransition) {
				t.Fatalf("%s→%s must be rejected while the status is reserved: got %v", from, to, err)
			}
		}
	}

	if _, err := store.TransitionEventType(contract.TaskStatusQueued, contract.TaskStatusExpired); err != nil {
		t.Fatalf("expired keeps its frozen event mapping even though no edge reaches it: %v", err)
	}
	if _, err := store.TransitionEventType(contract.TaskStatusQueued, contract.TaskStatusWaitingApproval); !errors.Is(err, store.ErrIllegalTransition) {
		t.Fatalf("waiting_approval must have no event mapping in v1.0: got %v", err)
	}
}
