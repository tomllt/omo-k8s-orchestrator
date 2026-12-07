package reconcile_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/contract"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/dispatch"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/events"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/reconcile"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/testdb"
)

type stubPodClient struct {
	created int
	deleted []string
}

func (s *stubPodClient) CreatePod(_ context.Context, _ dispatch.PodSpec) (dispatch.PodRecord, error) {
	s.created++
	return dispatch.PodRecord{}, nil
}
func (s *stubPodClient) GetPod(_ context.Context, _ string) (dispatch.PodRecord, bool, error) {
	return dispatch.PodRecord{}, false, nil
}
func (s *stubPodClient) DeletePodByUID(_ context.Context, _, uid string) error {
	s.deleted = append(s.deleted, uid)
	return nil
}

func seedReconcileDB(t *testing.T) *testdb.DB {
	t.Helper()
	db := testdb.NewIsolated(t)
	migPath := filepath.Join("..", "..", "..", "db", "migrations", "sqlite", "0001_init.sql")
	if err := db.ApplyMigrationsFile(migPath); err != nil {
		t.Fatalf("apply migration: %v", err)
	}
	_, _ = db.Handle.Exec(`INSERT INTO projects (id, name, org, trust_domain) VALUES ('prj_r', 'Rec', 'org', 'example.test')`)
	return db
}

// Task 14: startup adopts a running attempt without starting it twice.
func TestStartupAdoptsRunning(t *testing.T) {
	db := seedReconcileDB(t)
	_, _ = db.Handle.Exec(`INSERT INTO tasks (id, project_id, status, template_id, template_version, template_hash) VALUES ('tsk_r14', 'prj_r', 'running', 'tpl1', 'v1', 'h1')`)
	_, _ = db.Handle.Exec(`INSERT INTO attempts (id, task_id, fence, status, pod_name, pod_uid) VALUES ('att_r14', 'tsk_r14', 1, 'active', 'omo-w-r14', 'uid-r14')`)

	pods := &stubPodClient{}
	rec := reconcile.NewReconciler(db.Handle, events.NewBroker(), pods)
	sum, err := rec.ReconcileStartup(context.Background(), []dispatch.PodRecord{
		{Name: "omo-w-r14", UID: "uid-r14", AttemptID: "att_r14"},
	})
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if len(sum.AdoptedAttempts) != 1 || sum.AdoptedAttempts[0] != "att_r14" || pods.created != 0 {
		t.Fatalf("startup must adopt a running attempt without starting it twice: sum=%+v created=%d", sum, pods.created)
	}
}

// Task 154: orphan Pod cleanup deletes orphan by UID, converges attempt, and never rewrites terminal task state.
func TestOrphanCleanupNoTerminalRewrite(t *testing.T) {
	db := seedReconcileDB(t)
	_, _ = db.Handle.Exec(`INSERT INTO tasks (id, project_id, status, version, template_id, template_version, template_hash) VALUES ('tsk_r154', 'prj_r', 'succeeded', 3, 'tpl1', 'v1', 'h1')`)
	_, _ = db.Handle.Exec(`INSERT INTO attempts (id, task_id, fence, status, pod_name, pod_uid) VALUES ('att_r154', 'tsk_r154', 1, 'active', 'omo-w-r154', 'uid-orphan')`)

	pods := &stubPodClient{}
	rec := reconcile.NewReconciler(db.Handle, events.NewBroker(), pods)
	sum, err := rec.ReconcileStartup(context.Background(), []dispatch.PodRecord{
		{Name: "omo-w-r154", UID: "uid-orphan", AttemptID: "att_r154"},
	})
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if len(sum.CleanedOrphans) != 1 || len(pods.deleted) != 1 || pods.deleted[0] != "uid-orphan" {
		t.Fatalf("orphan pod must be deleted by UID: sum=%+v deleted=%v", sum, pods.deleted)
	}

	var tStatus, aStatus string
	var tVer int64
	_ = db.Handle.QueryRow(`SELECT status, version FROM tasks WHERE id = 'tsk_r154'`).Scan(&tStatus, &tVer)
	_ = db.Handle.QueryRow(`SELECT status FROM attempts WHERE id = 'att_r154'`).Scan(&aStatus)
	if tStatus != string(contract.TaskStatusSucceeded) || tVer != 3 {
		t.Fatalf("startup must not rewrite a committed terminal state: status=%s version=%d", tStatus, tVer)
	}
	if aStatus != string(contract.AttemptStatusLost) {
		t.Fatalf("orphan active attempt must converge to lost, got %s", aStatus)
	}
	var evCount int
	_ = db.Handle.QueryRow(`SELECT COUNT(*) FROM task_events WHERE task_id = 'tsk_r154' AND type = 'attempt_lost'`).Scan(&evCount)
	if evCount != 1 {
		t.Fatalf("expected 1 attempt_lost event, got %d", evCount)
	}
}
