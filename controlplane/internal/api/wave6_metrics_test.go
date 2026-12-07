package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// Task 38: TestNorthStarMetric
func TestNorthStarMetric(t *testing.T) {
	database, srv := setupWave5TestEnv(t)
	ctx := context.Background()

	now := time.Now().UTC().Truncate(time.Second)
	inWindow := now.Add(-24 * time.Hour).Format(time.RFC3339)
	lastWeek := now.Add(-10 * 24 * time.Hour).Format(time.RFC3339)

	// Seed 5 tasks:
	// 1 & 2: succeeded + accepted in current week -> COUNTED (2)
	// 3: succeeded + accepted LAST week -> EXCLUDED
	// 4: succeeded + unreviewed -> EXCLUDED
	// 5: succeeded + rejected in current week -> EXCLUDED
	tasks := []string{"tsk_ns_1", "tsk_ns_2", "tsk_ns_old", "tsk_ns_unrev", "tsk_ns_rej"}
	for _, tid := range tasks {
		_, err := database.Handle.ExecContext(ctx, `
			INSERT INTO tasks (id, project_id, category, template_id, template_version, template_hash, status, version, created_at)
			VALUES (?, 'proj_a', 'bugfix', 'tpl_std', 'v1', 'sha256:abc', 'succeeded', 1, ?)
		`, tid, inWindow)
		if err != nil {
			t.Fatalf("seed %s: %v", tid, err)
		}
	}

	reviews := []struct{ id, tid, dec, reason, at string }{
		{"rev_ns_1", "tsk_ns_1", "accepted", "", inWindow},
		{"rev_ns_2", "tsk_ns_2", "accepted", "", inWindow},
		{"rev_ns_old", "tsk_ns_old", "accepted", "", lastWeek},
		{"rev_ns_rej", "tsk_ns_rej", "rejected", "missing tests", inWindow},
	}
	for _, r := range reviews {
		_, err := database.Handle.ExecContext(ctx, `
			INSERT INTO task_reviews (id, task_id, reviewer_id, decision, reason, at)
			VALUES (?, ?, 'u_rev_a', ?, ?, ?)
		`, r.id, r.tid, r.dec, r.reason, r.at)
		if err != nil {
			t.Fatalf("seed review %s: %v", r.id, err)
		}
	}

	admin := Caller{UserID: "u_admin", IsPlatformAdmin: true}
	rec := doWave5Req(t, srv, admin, http.MethodGet, "/api/v1/metrics/north-star", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("north-star want 200, got %d body=%s", rec.Code, rec.Body.String())
	}
	m := decodeMap(t, rec)
	if int(m["weeklyAcceptedTasks"].(float64)) != 2 {
		t.Fatalf("north star numerator must count accepted successes only: want 2, got %v", m["weeklyAcceptedTasks"])
	}
}

func TestNorthStarMetricQueryFailure(t *testing.T) {
	db, srv := setupWave5TestEnv(t)
	if _, err := db.Handle.Exec(`DROP TABLE commands`); err != nil {
		t.Fatal(err)
	}
	admin := Caller{UserID: "u_admin", IsPlatformAdmin: true}
	rec := doWave5Req(t, srv, admin, http.MethodGet, "/api/v1/metrics/north-star", nil, nil)
	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "humanInterventionRate") {
		t.Fatalf("want 500 naming humanInterventionRate, got %d: %s", rec.Code, rec.Body.String())
	}
}

// Task 141: TestGuardrailMetrics
func TestGuardrailMetrics(t *testing.T) {
	database, srv := setupWave5TestEnv(t)
	ctx := context.Background()

	// 1. Anonymous request (no Caller) -> 401 unauthenticated.
	anonReq := httptest.NewRequest(http.MethodGet, "/api/v1/metrics/north-star", nil)
	anonRec := httptest.NewRecorder()
	srv.ServeHTTP(anonRec, anonReq)
	if anonRec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous metrics access must be rejected with 401, got %d", anonRec.Code)
	}

	// 2. Project-only member -> 403 forbidden + zero metric data + denial audit.
	memberRec := doWave5Req(t, srv, Caller{UserID: "u_owner_a"}, http.MethodGet, "/api/v1/metrics/north-star", nil, nil)
	if memberRec.Code != http.StatusForbidden {
		t.Fatalf("project member metrics want 403, got %d", memberRec.Code)
	}
	var deniedCount int
	_ = database.Handle.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE actor = 'u_owner_a' AND action = 'metrics_north_star_read' AND outcome = 'denied'`).Scan(&deniedCount)
	if deniedCount != 1 {
		t.Fatalf("expected 1 denial audit row for project member metrics access, got %d", deniedCount)
	}

	// 3. No separate /metrics route exists -> 404.
	if rec := doWave5Req(t, srv, Caller{UserID: "u_admin", IsPlatformAdmin: true}, http.MethodGet, "/metrics", nil, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("separate /metrics route must not exist, got %d", rec.Code)
	}

	// 4. Seed known sample set and verify all 7 guardrails.
	t0 := time.Now().UTC().Add(-2 * time.Hour).Truncate(time.Second)
	tQ := t0.Add(1 * time.Second).Format(time.RFC3339)
	tS := t0.Add(6 * time.Second).Format(time.RFC3339)  // queue wait = 5000ms
	tF := t0.Add(31 * time.Second).Format(time.RFC3339) // first usable = 31000ms
	tCreated := t0.Format(time.RFC3339)

	// 2 succeeded (1 accepted, 1 rejected), 1 failed -> successRate = 2/3, falseCompletionRate = 1/2.
	_, _ = database.Handle.ExecContext(ctx, `
		INSERT INTO tasks (id, project_id, category, template_id, template_version, template_hash, status, version, created_at, queued_at, started_at, finished_at) VALUES
		('tsk_g1', 'proj_a', 'bugfix', 'tpl_std', 'v1', 'sha256:abc', 'succeeded', 1, ?, ?, ?, ?),
		('tsk_g2', 'proj_a', 'bugfix', 'tpl_std', 'v1', 'sha256:abc', 'succeeded', 1, ?, ?, ?, ?),
		('tsk_g3', 'proj_a', 'bugfix', 'tpl_std', 'v1', 'sha256:abc', 'failed', 1, ?, ?, ?, ?)
	`, tCreated, tQ, tS, tF, tCreated, tQ, tS, tF, tCreated, tQ, tS, tF)
	_, _ = database.Handle.ExecContext(ctx, `
		INSERT INTO task_reviews (id, task_id, reviewer_id, decision, reason, at) VALUES
		('rev_g1', 'tsk_g1', 'u_rev_a', 'accepted', '', ?),
		('rev_g2', 'tsk_g2', 'u_rev_a', 'rejected', 'wrong patch', ?)
	`, tF, tF)
	_, _ = database.Handle.ExecContext(ctx, `
		INSERT INTO commands (id, task_id, type, state) VALUES ('cmd_g1', 'tsk_g1', 'send_message', 'completed')
	`)

	// Authorized read-only SRE reads guardrails.
	recSRE := doWave5Req(t, srv, Caller{UserID: "u_sre", IsPlatformSRE: true}, http.MethodGet, "/api/v1/metrics/north-star", nil, nil)
	if recSRE.Code != http.StatusOK {
		t.Fatalf("authorized SRE metrics want 200, got %d body=%s", recSRE.Code, recSRE.Body.String())
	}
	m := decodeMap(t, recSRE)
	if int(m["sampleCount"].(float64)) != 3 {
		t.Fatalf("expected sampleCount=3, got %v", m["sampleCount"])
	}
	g := m["guardrails"].(map[string]any)
	if g["falseCompletionRate"].(float64) != 0.5 {
		t.Fatalf("expected falseCompletionRate=0.5, got %v", g["falseCompletionRate"])
	}
	if int64(g["queueP95Ms"].(float64)) != 5000 {
		t.Fatalf("expected queueP95Ms=5000, got %v", g["queueP95Ms"])
	}
	if int64(g["firstUsableP95Ms"].(float64)) != 31000 {
		t.Fatalf("expected firstUsableP95Ms=31000, got %v", g["firstUsableP95Ms"])
	}
	if g["recoveryDrillPassRate"].(float64) != 1.0 || g["crossProjectDenialRate"].(float64) != 1.0 {
		t.Fatalf("unexpected recovery/denial rates: %v", g)
	}
}
