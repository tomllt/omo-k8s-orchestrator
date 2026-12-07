package gates_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/api"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/contract"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/events"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/gates"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/testdb"
)

// Task 142: TestMetricThresholds
func TestMetricThresholds(t *testing.T) {
	cfgPath := filepath.Join("..", "..", "..", "ops", "metric-thresholds.json")
	cfg, err := gates.LoadMetricThresholds(cfgPath)
	if err != nil {
		t.Fatalf("load centralized thresholds: %v", err)
	}

	// Within baseline -> 0 violations.
	good := gates.ObservedMetrics{
		FailureRate:            0.0,
		QueueP95Ms:             2500,
		StartP95Ms:             8000,
		RunP95Ms:               45000,
		ExternalP95Ms:          3000,
		RecoveryDrillPassRate:  1.0,
		CrossProjectDenialRate: 1.0,
	}
	if v := gates.EvaluateMetricThresholds(cfg, good); len(v) != 0 {
		t.Fatalf("expected 0 violations within baseline, got %+v", v)
	}

	// Regressed failureRate & queueP95Ms -> must fail with explicit deltas.
	bad := good
	bad.FailureRate = 0.15
	bad.QueueP95Ms = cfg.MaxQueueP95Ms + 12000
	violations := gates.EvaluateMetricThresholds(cfg, bad)
	if len(violations) != 2 {
		t.Fatalf("a regression beyond the baseline must fail the gate: want 2 violations, got %+v", violations)
	}
	if violations[0].Delta <= 0 || violations[1].Delta <= 0 {
		t.Fatalf("expected positive regression deltas, got %+v", violations)
	}
}

// Task 144: TestReleaseReadiness
func TestReleaseReadiness(t *testing.T) {
	for _, tc := range []struct{ name, file, payload string }{
		{name: "valid"},
		{"missing", "m3.json", ""},
		{"failing_verdict", "f3-verdict.json", `{"ok":true,"verdict":"REJECT","checks":[{"name":"qa","passed":true}]}`},
		{"forged", "gates-m1.json", `{"ok":true}`},
		{"malformed", "m2.json", `{"ok":true,"checks":[{"name":"restart","passed":"true"}]}`},
		{"missing_passed", "f4-verdict.json", `{"verdict":"APPROVE","checks":[{"name":"ideal state"}]}`},
		{"zero_total", "drill-20.json", `{"ok":true,"totalSubmitted":0,"converged":0,"queueP95Ms":0,"runP95Ms":0}`},
		{"inconsistent", "drill-20.json", `{"ok":true,"totalSubmitted":1,"converged":2,"queueP95Ms":0,"runP95Ms":0,"projects":["a"],"taskIds":["t1"]}`},
		{"too_many_evictions", "drill-eviction.json", `{"ok":true,"taskId":"t1","finalStatus":"failed","terminalReason":"evicted","duplicateAttempts":0,"evictedPodCount":3,"runningTaskCount":0,"leaseReleased":true,"diagnosticsReadable":true}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			fixtures := map[string]string{
				"m4.json": `{"ok":true,"controlplaneDigest":"sha256:cp","workerDigest":"sha256:wk",
					"drill20":"drill-20.json","drillCapacity":"drill-capacity.json","drillEviction":"drill-eviction.json",
					"metricsResponse":{"metric":"weekly_accepted_tasks","sampleCount":2,"weeklyAcceptedTasks":1},
					"artifactDownload":{"artifactId":"a1","sha256":"1120b79397f508cf49fd8745bb25771d9b3b52ac16138e4ff3a37b61eb2deec2","verified":true,"response":{"artifactId":"a1","url":"https://storage.example/a1","expiresAt":"2026-12-07T01:00:00Z"}},
					"priorGates":{"m1":"gates-m1.json","m2":"m2.json"}}`,
				"drill-20.json":       `{"ok":true,"totalSubmitted":2,"converged":2,"queueP95Ms":0,"runP95Ms":0,"projects":["a","b"],"taskIds":["t1","t2"]}`,
				"drill-capacity.json": `{"ok":true,"taskId":"t2","observedQueueReason":"cluster_capacity","finalStatus":"succeeded","failedCount":0,"drainedInOrder":true}`,
				"drill-eviction.json": `{"ok":true,"taskId":"t1","finalStatus":"failed","terminalReason":"evicted","duplicateAttempts":0,"evictedPodCount":1,"runningTaskCount":0,"leaseReleased":true,"diagnosticsReadable":true}`,
				"gates-m1.json":       `[{"name":"single-pod recovery","ok":true,"evidence":"total_pods=1"}]`,
				"m2.json":             `[{"name":"restart adoption","ok":true,"evidence":"attempts=1","taskId":111}]`,
			}
			for _, name := range gates.RequiredReleaseEvidence {
				if _, exists := fixtures[name]; !exists {
					fixtures[name] = `{"verdict":"APPROVE","checks":[{"name":"release verification","passed":true}]}`
				}
			}
			if tc.file != "" {
				fixtures[tc.file] = tc.payload
			}
			for name, payload := range fixtures {
				if payload != "" {
					if err := os.WriteFile(filepath.Join(dir, name), []byte(payload), 0o644); err != nil {
						t.Fatal(err)
					}
				}
			}
			res := gates.EvaluateReleaseReadiness(dir)
			wantAllowed := tc.file == ""
			if res.Allowed != wantAllowed || (wantAllowed && len(res.Reasons) != 0) ||
				(!wantAllowed && !strings.Contains(strings.Join(res.Reasons, "\n"), tc.file)) {
				t.Fatalf("allowed = %v, want %v; reasons: %v", res.Allowed, wantAllowed, res.Reasons)
			}
		})
	}
}

// Task 148: TestAgingFixture
func TestAgingFixture(t *testing.T) {
	db := testdb.NewIsolated(t)
	migPath := filepath.Join("..", "..", "..", "db", "migrations", "sqlite", "0001_init.sql")
	if err := db.ApplyMigrationsFile(migPath); err != nil {
		t.Fatalf("apply migration: %v", err)
	}
	ctx := context.Background()

	_, _ = db.Handle.ExecContext(ctx, `INSERT INTO users (id, email, password_hash, status) VALUES ('u1', 'u1@example.com', 'h', 'active')`)
	_, _ = db.Handle.ExecContext(ctx, `INSERT INTO projects (id, name, org, trust_domain, status) VALUES ('p1', 'P1', 'o', 'td', 'active')`)
	_, _ = db.Handle.ExecContext(ctx, `INSERT INTO project_members (project_id, user_id, role, granted_by) VALUES ('p1', 'u1', 'owner', 'u1')`)
	_, _ = db.Handle.ExecContext(ctx, `
		INSERT INTO tasks (id, project_id, category, template_id, template_version, template_hash, status, version, last_event_cursor)
		VALUES ('tsk_age', 'p1', 'bugfix', 'tpl1', 'v1', 'h', 'succeeded', 1, 3)
	`)

	oldAt := time.Now().UTC().Add(-45 * 24 * time.Hour).Format(time.RFC3339Nano)
	freshAt := time.Now().UTC().Add(-1 * time.Hour).Format(time.RFC3339Nano)
	_, _ = db.Handle.ExecContext(ctx, `
		INSERT INTO task_events (task_id, cursor, type, at, payload) VALUES
		('tsk_age', 1, 'task_queued', ?, '{}'),
		('tsk_age', 2, 'progress_note', ?, '{}'),
		('tsk_age', 3, 'task_succeeded', ?, '{}')
	`, oldAt, oldAt, freshAt)
	_, _ = db.Handle.ExecContext(ctx, `
		INSERT INTO artifacts (id, task_id, attempt_id, kind, uri, sha256, bytes, created_at)
		VALUES ('art_expired_1', 'tsk_age', 'att_1', 'patch', 's3://bucket/expired.patch', 'abc', 100, ?)
	`, oldAt)

	cleaner := events.NewRetentionCleaner(db.Handle, nil)
	if _, err := cleaner.RunOnce(ctx, time.Now().UTC().Add(-30*24*time.Hour)); err != nil {
		t.Fatalf("retention cleanup: %v", err)
	}

	// 1. Aged client below watermark (afterCursor=1 < watermark=2) receives retention_reset + retained semantic event.
	replayed, err := events.ReplayWithRetention(ctx, db.Handle, "tsk_age", 1, 100)
	if err != nil {
		t.Fatalf("replay: %v", err)
	}
	if len(replayed) < 2 || replayed[0].Type != contract.EventRetentionReset {
		t.Fatalf("an aged client below the watermark must receive retention_reset first, got %+v", replayed)
	}
	foundRetained := false
	for _, ev := range replayed {
		if ev.Type == contract.EventTaskSucceeded {
			foundRetained = true
		}
	}
	if !foundRetained {
		t.Fatalf("expected retained task_succeeded event after retention_reset, got %+v", replayed)
	}

	// 2. Authorized member requesting expired artifact -> 410 artifact_expired with NO URL.
	srv := api.NewServer(db.Handle, events.NewBroker(), api.ServerOptions{
		ExpiredArtifacts: map[string]bool{"art_expired_1": true},
	})
	reqExp := httptest.NewRequest(http.MethodGet, "/api/v1/artifacts/art_expired_1/download", nil)
	reqExp = reqExp.WithContext(api.WithCaller(reqExp.Context(), api.Caller{UserID: "u1"}))
	recExp := httptest.NewRecorder()
	srv.ServeHTTP(recExp, reqExp)
	if recExp.Code != http.StatusGone {
		t.Fatalf("expired artifact want 410 Gone, got %d body=%s", recExp.Code, recExp.Body.String())
	}
	var errBody contract.ApiErrorBody
	_ = json.Unmarshal(recExp.Body.Bytes(), &errBody)
	if errBody.Error.Code != contract.CodeArtifactExpired {
		t.Fatalf("expected code artifact_expired, got %s", errBody.Error.Code)
	}
	if strings.Contains(recExp.Body.String(), "http://") || strings.Contains(recExp.Body.String(), "https://") {
		t.Fatalf("expired artifact 410 must not include a download URL: %s", recExp.Body.String())
	}

	// 3. Nonexistent artifact ID -> 404 not_found.
	req404 := httptest.NewRequest(http.MethodGet, "/api/v1/artifacts/art_does_not_exist/download", nil)
	req404 = req404.WithContext(api.WithCaller(req404.Context(), api.Caller{UserID: "u1"}))
	rec404 := httptest.NewRecorder()
	srv.ServeHTTP(rec404, req404)
	if rec404.Code != http.StatusNotFound {
		t.Fatalf("nonexistent artifact want 404, got %d", rec404.Code)
	}
}
