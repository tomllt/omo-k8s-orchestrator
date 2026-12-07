package main

import (
	"context"
	"database/sql"
	"strings"
	"testing"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/dispatch"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/events"
)

// TestNoopPodClient pins the no-cluster fallback: with neither the in-cluster
// service variables nor K8S_API_SERVER set, the backend is the noop client,
// which refuses to create a Pod with an error naming the missing Kubernetes
// configuration and answers "not found" / no-op for the probe and delete paths.
func TestNoopPodClient(t *testing.T) {
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	t.Setenv("K8S_API_SERVER", "")

	pods, err := newPodClient()
	if err != nil {
		t.Fatalf("newPodClient() error = %v, want nil", err)
	}
	if _, ok := pods.(noopPodClient); !ok {
		t.Fatalf("newPodClient() = %T, want noopPodClient", pods)
	}

	_, err = pods.CreatePod(context.Background(), dispatch.PodSpec{Name: "pod-1"})
	if err == nil {
		t.Fatal("CreatePod on the noop client returned nil, want an error")
	}
	if !strings.Contains(err.Error(), "kubernetes") {
		t.Fatalf("CreatePod error = %q, want it to name the missing Kubernetes API", err)
	}

	if _, found, err := pods.GetPod(context.Background(), "pod-1"); err != nil || found {
		t.Fatalf("GetPod = (%v, %v), want (zero record, false, nil)", found, err)
	}
	if err := pods.DeletePodByUID(context.Background(), "pod-1", "uid-1"); err != nil {
		t.Fatalf("DeletePodByUID = %v, want nil", err)
	}
}

// TestObjectStoreFallsBackToMemory pins the no-S3 fallback: with the S3
// variables cleared the store is the in-memory implementation, and a Put
// followed by a Head round-trips size and digest for the same key.
func TestObjectStoreFallsBackToMemory(t *testing.T) {
	for _, key := range []string{"S3_ENDPOINT", "S3_BUCKET", "S3_ACCESS_KEY", "S3_SECRET_KEY"} {
		t.Setenv(key, "")
	}

	store := newObjectStore()
	if store == nil {
		t.Fatal("newObjectStore() = nil, want a usable store")
	}

	const key = "artifacts/tsk_1/report.json"
	body := []byte(`{"status":"ok"}`)
	put, err := store.PutObject(context.Background(), key, body, "")
	if err != nil {
		t.Fatalf("PutObject() error = %v", err)
	}
	head, found, err := store.HeadObject(context.Background(), key)
	if err != nil {
		t.Fatalf("HeadObject() error = %v", err)
	}
	if !found {
		t.Fatalf("HeadObject(%q) found = false after PutObject, want true", key)
	}
	if head.Key != key || head.Bytes != int64(len(body)) || head.SHA256 == "" || head.SHA256 != put.SHA256 {
		t.Fatalf("HeadObject = %+v, want the PutObject metadata %+v", head, put)
	}
}

// TestDispatchTaskLaunchesAttempt wires the control plane over the real SQLite
// schema with the noop Pod backend and drives the DispatchTask hook the API
// server is handed. A failed CreatePod surfaces as an error, but the launch
// intent is already persisted: the task has its initial attempt row, and the
// task itself is still queued with no terminal state, so a later redispatch
// can adopt the attempt instead of creating a second one.
func TestDispatchTaskLaunchesAttempt(t *testing.T) {
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	t.Setenv("K8S_API_SERVER", "")
	db := wiringTestDB(t)
	// newControlPlane applies the DDL and builds the API server with the
	// noop Pod client, proving the wiring starts without a cluster.
	_, stop, err := newControlPlane(&startConfig{db: db, driver: "sqlite", migrationsFile: migPath})
	if err != nil {
		t.Fatalf("newControlPlane() error = %v, want nil", err)
	}
	t.Cleanup(stop)

	seedDispatchTask(t, db, "tsk_launch", "proj_launch")

	// The same hook newControlPlane passes as ServerOptions.DispatchTask,
	// built over the same noop Pod client and database.
	pods, err := newPodClient()
	if err != nil {
		t.Fatalf("newPodClient() error = %v, want nil", err)
	}
	dispatchTask := dispatchTaskFromStorage(dispatch.NewDispatcher(db, events.NewBroker(), pods))

	err = dispatchTask(context.Background(), "tsk_launch")
	if err == nil {
		t.Fatal("DispatchTask with no Kubernetes API returned nil, want the CreatePod error")
	}
	if !strings.Contains(err.Error(), "kubernetes") {
		t.Fatalf("DispatchTask error = %q, want the noop CreatePod failure", err)
	}

	var attemptID, attemptStatus string
	var fence int64
	err = db.QueryRowContext(context.Background(),
		`SELECT id, status, fence FROM attempts WHERE task_id = ?`, "tsk_launch",
	).Scan(&attemptID, &attemptStatus, &fence)
	if err != nil {
		t.Fatalf("load attempt for tsk_launch: %v (want the launch intent persisted)", err)
	}
	if attemptID != "att_init_tsk_launch" || attemptStatus != "launching" || fence != 1 {
		t.Fatalf("attempt = (%s, %s, fence %d), want (att_init_tsk_launch, launching, fence 1)", attemptID, attemptStatus, fence)
	}

	var status string
	var terminal sql.NullString
	if err := db.QueryRowContext(context.Background(),
		`SELECT status, terminal_reason FROM tasks WHERE id = ?`, "tsk_launch",
	).Scan(&status, &terminal); err != nil {
		t.Fatalf("load task tsk_launch: %v", err)
	}
	if status != "queued" {
		t.Fatalf("task status = %q after a failed CreatePod, want queued", status)
	}
	if terminal.Valid {
		t.Fatalf("task terminal_reason = %q after a failed CreatePod, want NULL", terminal.String)
	}
}

// seedDispatchTask inserts the minimum persisted state a launch needs: an
// active project, a published template bound to the task's category (the
// tasks CHECK constraint requires a template binding on a queued row), and a
// queued task carrying the durable execution_input snapshot.
func seedDispatchTask(t *testing.T, db *sql.DB, taskID, projectID string) {
	t.Helper()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(context.Background(), query, args...); err != nil {
			t.Fatalf("seed %s: %v", taskID, err)
		}
	}
	exec(`INSERT INTO projects (id, name, org, trust_domain) VALUES (?, 'Launch', 'org', 'example.test')`, projectID)
	exec(`INSERT INTO templates (id, version, spec, content_hash) VALUES ('tpl_launch', 'v1', '{"schemaVersion":3,"validated":true,"limits":{"runBudgetSec":600}}', 'hash_launch')`)
	exec(`INSERT INTO project_template_map (project_id, category, template_id, template_version) VALUES (?, 'bugfix', 'tpl_launch', 'v1')`, projectID)
	exec(`INSERT INTO tasks (
		id, project_id, category, template_id, template_version, template_hash,
		status, version, execution_input
	) VALUES (?, ?, 'bugfix', 'tpl_launch', 'v1', 'hash_launch', 'queued', 0, ?)`,
		taskID, projectID,
		`{"repoUrl":"https://example.test/r.git","baseCommit":"0000000000000000000000000000000000000000","image":"omo-senpi-worker:latest","prompt":"x"}`)
}
