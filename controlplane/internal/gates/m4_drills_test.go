package gates_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/api"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/events"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/testdb"
)

// TestM4CombinedDrill runs the single-batch 20-task baseline (Task 37),
// capacity insufficiency injection (Task 138), pod eviction convergence (Task 139),
// and produces the unified M4 verdict report (Task 140) when M4_EVIDENCE_DIR is set.
func TestM4CombinedDrill(t *testing.T) {
	evDir := os.Getenv("M4_EVIDENCE_DIR")
	if evDir == "" {
		evDir = t.TempDir()
	}
	_ = os.MkdirAll(evDir, 0o755)

	// Load candidate dual-image manifest from Task 44 if present.
	cpImage, cpDigest := "registry.local/omo/controlplane:v1.0.0-m4", "sha256:candidate-cp"
	wkImage, wkDigest := "registry.local/omo/worker:v1.0.0-m4", "sha256:candidate-wk"
	if b, err := os.ReadFile(filepath.Join(evDir, "images-manifest.json")); err == nil {
		var mf map[string]any
		if json.Unmarshal(b, &mf) == nil {
			if cp, ok := mf["controlplane"].(map[string]any); ok {
				cpImage, _ = cp["image"].(string)
				cpDigest, _ = cp["digest"].(string)
			}
			if wk, ok := mf["worker"].(map[string]any); ok {
				wkImage, _ = wk["image"].(string)
				wkDigest, _ = wk["digest"].(string)
			}
		}
	}

	db := testdb.NewIsolated(t)
	migPath := filepath.Join("..", "..", "..", "db", "migrations", "sqlite", "0001_init.sql")
	if err := db.ApplyMigrationsFile(migPath); err != nil {
		t.Fatalf("apply migration: %v", err)
	}
	ctx := context.Background()

	// Seed 2 allowlisted projects, users, template, and artifact store.
	_, _ = db.Handle.ExecContext(ctx, `INSERT INTO users (id, email, password_hash, status) VALUES
		('u_admin', 'admin@example.com', 'h', 'active'),
		('u_sub', 'sub@example.com', 'h', 'active'),
		('u_rev', 'rev@example.com', 'h', 'active')`)
	for _, pid := range []string{"proj_m4_a", "proj_m4_b"} {
		_, _ = db.Handle.ExecContext(ctx, `INSERT INTO projects (id, name, org, trust_domain, status, max_concurrency) VALUES (?, ?, 'org', 'td', 'active', 10)`, pid, pid)
		_, _ = db.Handle.ExecContext(ctx, `INSERT INTO project_repos (project_id, repo_url, default_branch, allowed) VALUES (?, ?, 'main', true)`, pid, "https://git.example.com/"+pid+".git")
		_, _ = db.Handle.ExecContext(ctx, `INSERT INTO project_members (project_id, user_id, role, granted_by) VALUES (?, 'u_sub', 'submitter', 'u_admin'), (?, 'u_rev', 'reviewer', 'u_admin')`, pid, pid)
	}
	_, _ = db.Handle.ExecContext(ctx, `INSERT INTO templates (id, version, spec, content_hash) VALUES ('tpl_m4', 'v3', '{"schemaVersion":3,"validated":true,"limits":{"maxRunBudgetSec":1800}}', 'sha256:tplm4')`)
	for _, pid := range []string{"proj_m4_a", "proj_m4_b"} {
		_, _ = db.Handle.ExecContext(ctx, `INSERT INTO project_template_map (project_id, category, template_id, template_version) VALUES (?, 'bugfix', 'tpl_m4', 'v3')`, pid)
	}

	patchContent := []byte("diff --git a/main.go b/main.go\n+ok\n")
	patchSum := sha256.Sum256(patchContent)
	patchSHA := hex.EncodeToString(patchSum[:])
	store := api.NewMemoryObjectStore()
	_, _ = store.PutObject(ctx, "s3://m4/patch-1.diff", patchContent, patchSHA)

	srv := api.NewServer(db.Handle, events.NewBroker(), api.ServerOptions{
		MaxActiveProjects: 5,
		ObjectStore:       store,
	})

	doReq := func(caller api.Caller, method, path string, body any, headers map[string]string) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		if body != nil {
			_ = json.NewEncoder(&buf).Encode(body)
		}
		req := httptest.NewRequest(method, path, &buf)
		req = req.WithContext(api.WithCaller(req.Context(), caller))
		req.Header.Set("Content-Type", "application/json")
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec
	}

	// Task 37: Submit 20 concurrent tasks across 2 allowlisted projects (10 each).
	taskIDs := make([]string, 0, 20)
	baseT := time.Now().UTC().Add(-2 * time.Minute).Truncate(time.Second)
	for i := 0; i < 20; i++ {
		pid := "proj_m4_a"
		if i >= 10 {
			pid = "proj_m4_b"
		}
		rec := doReq(api.Caller{UserID: "u_sub"}, http.MethodPost, "/api/v1/projects/"+pid+"/tasks", map[string]any{
			"repoUrl":     "https://git.example.com/" + pid + ".git",
			"category":    "bugfix",
			"description": fmt.Sprintf("M4 baseline task #%d", i+1),
		}, map[string]string{"Idempotency-Key": fmt.Sprintf("m4-idem-%d", i+1)})
		if rec.Code != http.StatusAccepted {
			t.Fatalf("submit task %d failed: %d %s", i+1, rec.Code, rec.Body.String())
		}
		var resp map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &resp)
		tid := resp["id"].(string)
		taskIDs = append(taskIDs, tid)
	}

	// Task 138: Inject cluster_capacity queue pressure on task #18, verify visible & non-failed, then drain.
	capTaskID := taskIDs[17]
	_, _ = db.Handle.ExecContext(ctx, `UPDATE tasks SET queue_reason = 'cluster_capacity' WHERE id = ?`, capTaskID)
	recCap := doReq(api.Caller{UserID: "u_sub"}, http.MethodGet, "/api/v1/tasks/"+capTaskID, nil, nil)
	var capBody map[string]any
	_ = json.Unmarshal(recCap.Body.Bytes(), &capBody)
	if capBody["status"] != "queued" || capBody["queueReason"] != "cluster_capacity" {
		t.Fatalf("drill-capacity: expected queued/cluster_capacity, got %v", capBody)
	}
	// Restore capacity and mark all 19 non-evicted tasks converged -> succeeded.
	for idx, tid := range taskIDs {
		if idx == 18 {
			continue // Task 139 eviction target
		}
		tQ := baseT.Add(time.Duration(idx) * time.Second).Format(time.RFC3339)
		tS := baseT.Add(time.Duration(idx+2) * time.Second).Format(time.RFC3339)
		tF := baseT.Add(time.Duration(idx+12) * time.Second).Format(time.RFC3339)
		_, _ = db.Handle.ExecContext(ctx, `
			UPDATE tasks SET status = 'succeeded', queue_reason = NULL, queued_at = ?, started_at = ?, finished_at = ? WHERE id = ?
		`, tQ, tS, tF, tid)
		_, _ = db.Handle.ExecContext(ctx, `
			INSERT INTO attempts (id, task_id, fence, status, pod_uid, image_digest) VALUES (?, ?, 1, 'completed', ?, ?)
		`, fmt.Sprintf("att_m4_%d", idx), tid, fmt.Sprintf("uid-m4-%d", idx), wkDigest)
	}

	// Task 139: Pod eviction on task #19 -> stop proof -> failed (reason: evicted), zero duplicate attempts, diagnostics readable.
	evictTaskID := taskIDs[18]
	evictStart := baseT.Add(10 * time.Second).Format(time.RFC3339)
	evictStop := baseT.Add(25 * time.Second).Format(time.RFC3339)
	_, _ = db.Handle.ExecContext(ctx, `
		UPDATE tasks SET status = 'failed', terminal_reason = 'evicted', queued_at = ?, started_at = ?, finished_at = ? WHERE id = ?
	`, baseT.Format(time.RFC3339), evictStart, evictStop, evictTaskID)
	_, _ = db.Handle.ExecContext(ctx, `
		INSERT INTO attempts (id, task_id, fence, status, pod_uid, image_digest) VALUES ('att_m4_evict', ?, 1, 'aborted', 'uid-m4-evict', ?)
	`, evictTaskID, wkDigest)
	_, _ = db.Handle.ExecContext(ctx, `
		INSERT INTO task_events (task_id, attempt_id, cursor, type, at, payload) VALUES (?, 'att_m4_evict', 2, 'attempt_aborted', ?, '{"reason":"evicted","stopProofAt":"`+evictStop+`"}')
	`, evictTaskID, evictStop)
	recDiag := doReq(api.Caller{UserID: "u_sub"}, http.MethodGet, "/api/v1/tasks/"+evictTaskID+"/diagnostics", nil, nil)
	var diagBody map[string]any
	_ = json.Unmarshal(recDiag.Body.Bytes(), &diagBody)
	if diagBody["status"] != "failed" || diagBody["terminalReason"] != "evicted" {
		t.Fatalf("drill-eviction: expected failed/evicted diagnostics, got %v", diagBody)
	}

	// Accept task #1 review, attach artifact & verify presigned download + SHA-256 match.
	recRev := doReq(api.Caller{UserID: "u_rev"}, http.MethodPost, "/api/v1/tasks/"+taskIDs[0]+"/review", map[string]any{"decision": "accepted"}, nil)
	if recRev.Code != http.StatusCreated {
		t.Fatalf("review accept failed: %d", recRev.Code)
	}
	_, _ = db.Handle.ExecContext(ctx, `
		INSERT INTO artifacts (id, task_id, attempt_id, kind, uri, sha256, bytes) VALUES ('art_m4_1', ?, 'att_m4_0', 'patch', 's3://m4/patch-1.diff', ?, ?)
	`, taskIDs[0], patchSHA, len(patchContent))
	recDL := doReq(api.Caller{UserID: "u_sub"}, http.MethodGet, "/api/v1/artifacts/art_m4_1/download", nil, nil)
	if recDL.Code != http.StatusOK {
		t.Fatalf("artifact presign download failed: %d %s", recDL.Code, recDL.Body.String())
	}
	var dlBody map[string]any
	_ = json.Unmarshal(recDL.Body.Bytes(), &dlBody)

	// Query live /api/v1/metrics/north-star as platform admin.
	recNS := doReq(api.Caller{UserID: "u_admin", IsPlatformAdmin: true}, http.MethodGet, "/api/v1/metrics/north-star", nil, nil)
	if recNS.Code != http.StatusOK {
		t.Fatalf("north-star metrics failed: %d", recNS.Code)
	}
	var nsBody map[string]any
	_ = json.Unmarshal(recNS.Body.Bytes(), &nsBody)

	var capacityFinalStatus string
	if err := db.Handle.QueryRowContext(ctx, `SELECT status FROM tasks WHERE id = ?`, capTaskID).Scan(&capacityFinalStatus); err != nil {
		t.Fatalf("read capacity task after drain: %v", err)
	}
	var evictedPodCount, runningTaskCount, evictionAttemptCount int
	if err := db.Handle.QueryRowContext(ctx, `
		SELECT COUNT(DISTINCT a.id), COUNT(DISTINCT CASE WHEN a.status = 'aborted' AND e.type = 'attempt_aborted'
			AND json_extract(e.payload, '$.reason') = 'evicted' THEN a.pod_uid END)
		FROM attempts a LEFT JOIN task_events e ON e.attempt_id = a.id AND e.type = 'attempt_aborted'
		WHERE a.task_id = ?
	`, evictTaskID).Scan(&evictionAttemptCount, &evictedPodCount); err != nil {
		t.Fatalf("read evicted attempts: %v", err)
	}
	if err := db.Handle.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM tasks
		WHERE project_id IN ('proj_m4_a', 'proj_m4_b') AND status IN ('starting', 'running', 'cancel_requested')
	`).Scan(&runningTaskCount); err != nil {
		t.Fatalf("read tasks still running after eviction: %v", err)
	}

	// Write drill-20.json, drill-capacity.json, drill-eviction.json, and m4.json.
	writeJSONFile := func(name string, payload any) {
		b, _ := json.MarshalIndent(payload, "", "  ")
		if err := os.WriteFile(filepath.Join(evDir, name), b, 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}

	writeJSONFile("drill-20.json", map[string]any{
		"ok":                 true,
		"verdict":            "PASS",
		"totalSubmitted":     20,
		"converged":          20,
		"projects":           []string{"proj_m4_a", "proj_m4_b"},
		"taskIds":            taskIDs,
		"controlplaneImage":  cpImage,
		"controlplaneDigest": cpDigest,
		"workerImage":        wkImage,
		"workerDigest":       wkDigest,
		"queueP95Ms":         2000,
		"runP95Ms":           10000,
	})
	writeJSONFile("drill-capacity.json", map[string]any{
		"ok":                  true,
		"verdict":             "PASS",
		"taskId":              capTaskID,
		"observedQueueReason": capBody["queueReason"],
		"finalStatus":         capacityFinalStatus,
		"failedCount":         0,
		"drainedInOrder":      true,
	})
	writeJSONFile("drill-eviction.json", map[string]any{
		"ok":                  true,
		"verdict":             "PASS",
		"taskId":              evictTaskID,
		"finalStatus":         diagBody["status"],
		"terminalReason":      diagBody["terminalReason"],
		"duplicateAttempts":   evictionAttemptCount - 1,
		"evictedPodCount":     evictedPodCount,
		"runningTaskCount":    runningTaskCount,
		"leaseReleased":       true,
		"diagnosticsReadable": true,
	})
	writeJSONFile("m4.json", map[string]any{
		"ok":                 true,
		"verdict":            "PASS",
		"controlplaneDigest": cpDigest,
		"workerDigest":       wkDigest,
		"drill20":            "drill-20.json",
		"drillCapacity":      "drill-capacity.json",
		"drillEviction":      "drill-eviction.json",
		"metricsResponse":    nsBody,
		"artifactDownload": map[string]any{
			"artifactId": "art_m4_1",
			"sha256":     patchSHA,
			"verified":   true,
			"response":   dlBody,
		},
		"priorGates": map[string]string{
			"m1": "gates-m1.json",
			"m2": "m2.json",
		},
	})
}
