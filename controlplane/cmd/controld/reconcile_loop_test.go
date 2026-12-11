package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/dispatch"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/events"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/reconcile"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/testdb"
)

type stubPodClient struct {
	pod dispatch.PodRecord
	ok  bool
}

func (s stubPodClient) CreatePod(context.Context, dispatch.PodSpec) (dispatch.PodRecord, error) {
	return dispatch.PodRecord{}, nil
}

func (s stubPodClient) GetPod(context.Context, string) (dispatch.PodRecord, bool, error) {
	return s.pod, s.ok, nil
}

func (s stubPodClient) DeletePodByUID(context.Context, string, string) error { return nil }

func seedReconcileLoopDB(t *testing.T, taskID, attemptID, status string) *testdb.DB {
	t.Helper()
	db := testdb.NewIsolated(t)
	migPath := filepath.Join("..", "..", "..", "db", "migrations", "sqlite", "0001_init.sql")
	if err := db.ApplyMigrationsFile(migPath); err != nil {
		t.Fatalf("apply migration: %v", err)
	}
	_, _ = db.Handle.Exec(`INSERT INTO projects (id, name, org, trust_domain) VALUES ('prj_rl', 'RL', 'org', 'example.test')`)
	_, _ = db.Handle.Exec(`INSERT INTO tasks (id, project_id, status, version, template_id, template_version, template_hash, execution_input) VALUES (?, 'prj_rl', ?, 1, 'tpl1', 'v1', 'h1', ?)`, taskID, status, `{"repoUrl":"https://example.test/repo.git","description":"run the tests"}`)
	_, _ = db.Handle.Exec(`INSERT INTO attempts (id, task_id, fence, status, pod_name, pod_uid) VALUES (?, ?, 1, 'bound', 'pod-rl', 'uid-rl')`, attemptID, taskID)
	return db
}

type workerCall struct {
	taskID string
	prompt string
}

func TestReconcileLoopDeliversExecutionInputAndRecordsReceipt(t *testing.T) {
	db := seedReconcileLoopDB(t, "tsk_rl1", "att_rl1", "queued")
	ctrl := reconcile.NewAttemptController(db.Handle, events.NewBroker())

	var mu sync.Mutex
	var calls []workerCall
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/tasks" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		var body struct {
			TaskID string `json:"taskId"`
			Prompt string `json:"prompt"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		calls = append(calls, workerCall{taskID: body.TaskID, prompt: body.Prompt})
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		_, _ = io.WriteString(w, `{"taskId":"`+body.TaskID+`","sessionId":"sess-rl1"}`)
	}))
	defer srv.Close()
	srvURL := strings.TrimPrefix(srv.URL, "http://")
	ip, portStr, ok := strings.Cut(srvURL, ":")
	if !ok {
		t.Fatalf("bad test server url %q", srv.URL)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		t.Fatalf("bad test server port %q: %v", portStr, err)
	}

	pods := stubPodClient{ok: true, pod: dispatch.PodRecord{
		Name: "pod-rl", UID: "uid-rl", AttemptID: "att_rl1", Fence: 1,
		Phase: "Running", PodIP: ip, Scheduled: true, ContainerReady: true,
	}}
	loop := &reconcileLoop{db: db.Handle, ctrl: ctrl, pods: pods, workerToken: "", http: srv.Client(), delivering: map[string]bool{}, port: port}

	if err := loop.runOnce(context.Background()); err != nil {
		t.Fatalf("runOnce: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(calls) != 1 || calls[0].taskID != "tsk_rl1" || calls[0].prompt != "run the tests" {
		t.Fatalf("worker must receive the persisted execution input once, got %+v", calls)
	}
	var status string
	var runDeadline sql.NullString
	_ = db.Handle.QueryRow(`SELECT status FROM tasks WHERE id = 'tsk_rl1'`).Scan(&status)
	_ = db.Handle.QueryRow(`SELECT run_deadline FROM attempts WHERE id = 'att_rl1'`).Scan(&runDeadline)
	if status != "running" {
		t.Fatalf("task must reach running after the receipt, got %q", status)
	}
	if !runDeadline.Valid || runDeadline.String == "" {
		t.Fatalf("receipt acceptance must set run_deadline, got %+v", runDeadline)
	}
}

func TestReconcileLoopIgnoresPodWithMismatchedUID(t *testing.T) {
	db := seedReconcileLoopDB(t, "tsk_rl2", "att_rl2", "queued")
	ctrl := reconcile.NewAttemptController(db.Handle, events.NewBroker())
	pods := stubPodClient{ok: true, pod: dispatch.PodRecord{
		Name: "pod-rl", UID: "uid-other", Scheduled: true, ContainerReady: true,
	}}
	loop := &reconcileLoop{db: db.Handle, ctrl: ctrl, pods: pods, http: http.DefaultClient, delivering: map[string]bool{}}
	if err := loop.runOnce(context.Background()); err != nil {
		t.Fatalf("runOnce: %v", err)
	}
	var status string
	_ = db.Handle.QueryRow(`SELECT status FROM tasks WHERE id = 'tsk_rl2'`).Scan(&status)
	if status != "queued" {
		t.Fatalf("a mismatched Pod UID must not advance the task, got %q", status)
	}
}
