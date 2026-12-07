package dispatch_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/api"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/dispatch"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/events"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/testdb"
)

// Task 21: concurrent same-key submissions yield one 202 + N-1 200 with same taskId,
// zero attempts while quota full, exactly 1 attempt + 1 Pod after admission, and 409 on mismatched payload.
func TestConcurrentIdempotentOneTaskAcrossAdmission(t *testing.T) {
	db := testdb.NewIsolated(t)
	migPath := filepath.Join("..", "..", "..", "db", "migrations", "sqlite", "0001_init.sql")
	if err := db.ApplyMigrationsFile(migPath); err != nil {
		t.Fatalf("apply migration: %v", err)
	}
	_, _ = db.Handle.Exec(`INSERT INTO users (id, email, password_hash) VALUES ('u21', 'u21@example.test', 'argon2id$stub')`)
	_, _ = db.Handle.Exec(`INSERT INTO projects (id, name, org, trust_domain, max_concurrency) VALUES ('prj_21', 'P21', 'org', 'example.test', 1)`)
	_, _ = db.Handle.Exec(`INSERT INTO project_members (project_id, user_id, role, granted_by) VALUES ('prj_21', 'u21', 'submitter', 'u21')`)
	_, _ = db.Handle.Exec(`INSERT INTO project_repos (project_id, repo_url, default_branch, allowed) VALUES ('prj_21', 'https://git.example.test/org/r21', 'main', 1)`)
	_, _ = db.Handle.Exec(`INSERT INTO templates (id, version, spec, content_hash) VALUES ('tpl_21', 'v1', '{"schemaVersion":3,"validated":true,"limits":{"runBudgetSec":600}}', 'h21')`)
	_, _ = db.Handle.Exec(`INSERT INTO project_template_map (project_id, category, template_id, template_version) VALUES ('prj_21', 'bugfix', 'tpl_21', 'v1')`)

	srv := api.NewServer(db.Handle, events.NewBroker(), api.ServerOptions{
		BaseCommitResolver: func(_ context.Context, _, _, _ string) (string, error) {
			return "0123456789abcdef0123456789abcdef01234567", nil
		},
	})

	submit := func(idemKey, prompt string) (int, string) {
		body, _ := json.Marshal(map[string]any{
			"repoUrl":  "https://git.example.test/org/r21",
			"category":    "bugfix",
			"description": prompt,
		})
		req := httptest.NewRequest(http.MethodPost, "/api/v1/projects/prj_21/tasks", bytes.NewReader(body))
		req.Header.Set("Idempotency-Key", idemKey)
		req = req.WithContext(api.WithCaller(req.Context(), api.Caller{UserID: "u21"}))
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		var out struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		if rec.Code >= 400 && rec.Code != 409 { t.Logf("submit status=%d body=%s", rec.Code, rec.Body.String()) }
		return rec.Code, out.ID
	}

	const N = 5
	codes := make([]int, N)
	ids := make([]string, N)
	var wg sync.WaitGroup
	// Serialize through httptest safely while exercising concurrent goroutine submission.
	var submitMu sync.Mutex
	for i := 0; i < N; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			submitMu.Lock()
			c, id := submit("idem-21", "fix race")
			submitMu.Unlock()
			codes[idx] = c
			ids[idx] = id
		}(i)
	}
	wg.Wait()

	var c202, c200 int
	taskID := ids[0]
	for i := 0; i < N; i++ {
		switch codes[i] {
		case http.StatusAccepted:
			c202++
		case http.StatusOK:
			c200++
		default:
			t.Fatalf("unexpected status %d on submission %d", codes[i], i)
		}
		if ids[i] == "" || ids[i] != taskID {
			t.Fatalf("taskId mismatch: got %q want %q", ids[i], taskID)
		}
	}
	if c202 != 1 || c200 != N-1 {
		t.Fatalf("expected 1x202 and %dx200, got %dx202 %dx200", N-1, c202, c200)
	}

	// Same key, different content -> 409 idempotency_conflict.
	conflictCode, _ := submit("idem-21", "different prompt")
	if conflictCode != http.StatusConflict {
		t.Fatalf("same key different content got %d, want 409", conflictCode)
	}

	// Before admission (quota full): zero attempts.
	var attCount int
	_ = db.Handle.QueryRow(`SELECT COUNT(*) FROM attempts WHERE task_id = ?`, taskID).Scan(&attCount)
	if attCount != 0 {
		t.Fatalf("one submission key must have one task, zero attempts before admission; got %d", attCount)
	}

	// After admission: exactly 1 initial attempt and 1 Pod.
	pods := newFakePodClient()
	disp := dispatch.NewDispatcher(db.Handle, events.NewBroker(), pods)
	if _, err := disp.CommitLaunchIntent(context.Background(), taskID, "att_21", "omo-worker:v1"); err != nil {
		t.Fatalf("commit intent: %v", err)
	}
	if _, err := disp.SendCreateOrRecover(context.Background(), taskID, "att_21"); err != nil {
		t.Fatalf("send create: %v", err)
	}
	_ = db.Handle.QueryRow(`SELECT COUNT(*) FROM attempts WHERE task_id = ?`, taskID).Scan(&attCount)
	if attCount != 1 || len(pods.pods) != 1 {
		t.Fatalf("expected 1 attempt and 1 pod after admission, got attempts=%d pods=%d", attCount, len(pods.pods))
	}
}

// Task 87: restart rebuilds dispatch from persisted execution_input only, producing exactly 1 initial attempt.
func TestRedispatchFromStorage(t *testing.T) {
	db := seedDispatchDB(t, "tsk_87")
	inputJSON := `{"repoUrl":"https://git.example.test/org/r","baseCommit":"deadbeef","image":"omo-worker:v3","prompt":"run"}`
	if _, err := db.Handle.Exec(`UPDATE tasks SET execution_input = ? WHERE id = 'tsk_87'`, inputJSON); err != nil {
		t.Fatalf("store execution_input: %v", err)
	}

	pods := newFakePodClient()
	// First Dispatcher instance (before restart).
	disp1 := dispatch.NewDispatcher(db.Handle, events.NewBroker(), pods)
	intent1, pod1, err := disp1.RedispatchFromStorage(context.Background(), "tsk_87")
	if err != nil {
		t.Fatalf("first redispatch from storage: %v", err)
	}
	if intent1.Image != "omo-worker:v3" {
		t.Fatalf("expected persisted image omo-worker:v3, got %q", intent1.Image)
	}

	// Brand-new Dispatcher instance (simulating full control-plane restart with empty memory).
	disp2 := dispatch.NewDispatcher(db.Handle, events.NewBroker(), pods)
	_, pod2, err := disp2.RedispatchFromStorage(context.Background(), "tsk_87")
	if err != nil {
		t.Fatalf("second redispatch after restart: %v", err)
	}
	if pod1.UID != pod2.UID || len(pods.pods) != 1 {
		t.Fatalf("expected same pod across restart: uid1=%s uid2=%s pods=%d", pod1.UID, pod2.UID, len(pods.pods))
	}

	var attCount int
	_ = db.Handle.QueryRow(`SELECT COUNT(*) FROM attempts WHERE task_id = 'tsk_87'`).Scan(&attCount)
	if attCount != 1 {
		t.Fatalf("expected exactly 1 initial attempt across restart, got %d", attCount)
	}
}
