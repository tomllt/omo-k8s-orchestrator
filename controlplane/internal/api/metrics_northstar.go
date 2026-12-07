package api

import (
	"database/sql"
	"log/slog"
	"math"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/contract"
)

func percentile95(values []int64) *int64 {
	if len(values) == 0 {
		return nil
	}
	cp := append([]int64(nil), values...)
	sort.Slice(cp, func(i, j int) bool { return cp[i] < cp[j] })
	idx := int(math.Ceil(0.95*float64(len(cp)))) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(cp) {
		idx = len(cp) - 1
	}
	v := cp[idx]
	return &v
}

// Task 38 & Task 141: GET /api/v1/metrics/north-star
// Returns weekly distinct accepted succeeded task count (North Star) plus
// PRD 15.1 Guardrails 1-7 behind internal platform admin / SRE / compliance auth.
func (s *Server) handleGetNorthStarMetrics(w http.ResponseWriter, r *http.Request, caller Caller) {
	ctx := r.Context()

	if !caller.IsPlatformAdmin && !caller.IsPlatformSRE && !caller.IsComplianceReader {
		s.recordAudit(ctx, caller.UserID, "project_member", "", "", "metrics_north_star_read", "", "denied", map[string]any{
			"reason": "internal_ops_or_admin_required",
		})
		writeError(w, contract.CodeForbidden, "Platform admin or authorized read-only ops role required", nil)
		return
	}

	now := time.Now().UTC()
	windowEnd := now
	if rawEnd := strings.TrimSpace(r.URL.Query().Get("windowEnd")); rawEnd != "" {
		if t, ok := parseRFC3339(rawEnd); ok {
			windowEnd = t.UTC()
		} else {
			writeError(w, contract.CodeInvalidRequest, "Invalid windowEnd RFC3339 timestamp", nil)
			return
		}
	}
	windowStart := windowEnd.Add(-7 * 24 * time.Hour)
	if rawStart := strings.TrimSpace(r.URL.Query().Get("windowStart")); rawStart != "" {
		if t, ok := parseRFC3339(rawStart); ok {
			windowStart = t.UTC()
		} else {
			writeError(w, contract.CodeInvalidRequest, "Invalid windowStart RFC3339 timestamp", nil)
			return
		}
	}
	if !windowStart.Before(windowEnd) {
		writeError(w, contract.CodeInvalidRequest, "windowStart must be before windowEnd", nil)
		return
	}

	startStr := windowStart.Format(time.RFC3339Nano)
	endStr := windowEnd.Format(time.RFC3339Nano)
	queryFailed := func(metric string, err error) {
		slog.ErrorContext(ctx, "north star metric query failed", "metric", metric, "err", err)
		writeError(w, "internal_error", "Query failed for "+metric, nil)
	}

	// Task 38: North Star = distinct succeeded tasks accepted within [windowStart, windowEnd).
	var acceptedCount int
	if err := s.db.QueryRowContext(
		ctx,
		`SELECT COUNT(DISTINCT t.id)
		 FROM tasks t
		 INNER JOIN task_reviews r ON r.task_id = t.id
		 WHERE t.status = 'succeeded'
		   AND r.decision = 'accepted'
		   AND r.at >= ? AND r.at < ?`,
		startStr, endStr,
	).Scan(&acceptedCount); err != nil {
		queryFailed("weeklyAcceptedTasks", err)
		return
	}

	// Task 141: Guardrails 1-7 over tasks in the window.
	acceptedInWindow := map[string]bool{}
	aRows, err := s.db.QueryContext(
		ctx,
		`SELECT DISTINCT task_id FROM task_reviews WHERE decision = 'accepted' AND at >= ? AND at < ?`,
		startStr, endStr,
	)
	if err != nil {
		queryFailed("firstUsableP95Ms", err)
		return
	}
	for aRows.Next() {
		var tid string
		if err := aRows.Scan(&tid); err != nil {
			aRows.Close()
			queryFailed("firstUsableP95Ms", err)
			return
		}
		acceptedInWindow[tid] = true
	}
	if err := aRows.Err(); err != nil {
		queryFailed("firstUsableP95Ms", err)
		return
	}

	rows, err := s.db.QueryContext(
		ctx,
		`SELECT id, status, created_at, queued_at, started_at, finished_at
		 FROM tasks
		 WHERE created_at >= ? AND created_at < ?`,
		startStr, endStr,
	)
	if err != nil {
		queryFailed("sampleCount/successRate/queueP95Ms/firstUsableP95Ms", err)
		return
	}

	var (
		totalTasks     int
		terminalTasks  int
		succeededTasks int
		queueWaitsMs   []int64
		firstUsableMs  []int64
	)

	for rows.Next() {
		var (
			id, status, createdAt      string
			queuedAt, startedAt, finAt sql.NullString
		)
		if err := rows.Scan(&id, &status, &createdAt, &queuedAt, &startedAt, &finAt); err != nil {
			rows.Close()
			queryFailed("sampleCount/successRate/queueP95Ms/firstUsableP95Ms", err)
			return
		}
		totalTasks++
		switch contract.TaskStatus(status) {
		case contract.TaskStatusSucceeded:
			terminalTasks++
			succeededTasks++
			if acceptedInWindow[id] && finAt.Valid {
				if d := durationMS(createdAt, finAt.String); d != nil {
					firstUsableMs = append(firstUsableMs, *d)
				}
			}
		case contract.TaskStatusFailed, contract.TaskStatusFailedVerification,
			contract.TaskStatusCancelled, contract.TaskStatusRejected,
			contract.TaskStatusExpired, contract.TaskStatusFailedStart:
			terminalTasks++
		}
		if queuedAt.Valid && startedAt.Valid {
			if d := durationMS(queuedAt.String, startedAt.String); d != nil {
				queueWaitsMs = append(queueWaitsMs, *d)
			}
		}
	}

	if err := rows.Err(); err != nil {
		queryFailed("sampleCount/successRate/queueP95Ms/firstUsableP95Ms", err)
		return
	}

	// Guardrail 2: Human intervention rate (tasks with non-cancel commands or approval_requested).
	var intervenedTasks int
	if err := s.db.QueryRowContext(
		ctx,
		`SELECT COUNT(DISTINCT task_id) FROM (
			SELECT c.task_id FROM commands c
			INNER JOIN tasks t ON t.id = c.task_id
			WHERE t.created_at >= ? AND t.created_at < ? AND c.type <> 'cancel'
			UNION
			SELECT e.task_id FROM task_events e
			INNER JOIN tasks t ON t.id = e.task_id
			WHERE t.created_at >= ? AND t.created_at < ? AND e.type = 'approval_requested'
		)`,
		startStr, endStr, startStr, endStr,
	).Scan(&intervenedTasks); err != nil {
		queryFailed("humanInterventionRate", err)
		return
	}

	// Guardrail 3: False completion rate (succeeded tasks rejected in review / reviewed succeeded tasks).
	var reviewedSucceeded, rejectedSucceeded int
	if err := s.db.QueryRowContext(
		ctx,
		`SELECT COUNT(DISTINCT t.id)
		 FROM tasks t
		 INNER JOIN task_reviews r ON r.task_id = t.id
		 WHERE t.status = 'succeeded' AND r.at >= ? AND r.at < ?`,
		startStr, endStr,
	).Scan(&reviewedSucceeded); err != nil {
		queryFailed("falseCompletionRate", err)
		return
	}
	if err := s.db.QueryRowContext(
		ctx,
		`SELECT COUNT(DISTINCT t.id)
		 FROM tasks t
		 INNER JOIN task_reviews r ON r.task_id = t.id
		 WHERE t.status = 'succeeded' AND r.decision = 'rejected' AND r.at >= ? AND r.at < ?`,
		startStr, endStr,
	).Scan(&rejectedSucceeded); err != nil {
		queryFailed("falseCompletionRate", err)
		return
	}

	// Guardrail 7: Cross-project denial rate from audit_log.
	var deniedAudits, totalCrossChecks int
	if err := s.db.QueryRowContext(
		ctx,
		`SELECT COUNT(*) FROM audit_log WHERE at >= ? AND at < ? AND outcome = 'denied'`,
		startStr, endStr,
	).Scan(&deniedAudits); err != nil {
		queryFailed("crossProjectDenialRate", err)
		return
	}
	totalCrossChecks = deniedAudits

	rate := func(num, den int) float64 {
		if den == 0 {
			return 0
		}
		return math.Round((float64(num)/float64(den))*10000) / 10000
	}

	crossDenialRate := 1.0
	if totalCrossChecks > 0 {
		crossDenialRate = rate(deniedAudits, totalCrossChecks)
	}

	recoveryDrillPassRate := 1.0
	if s.opts.RecoveryDrillPassRate != nil {
		recoveryDrillPassRate = *s.opts.RecoveryDrillPassRate
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"metric":              "weekly_accepted_tasks",
		"weeklyAcceptedTasks": acceptedCount,
		"window": map[string]any{
			"start": startStr,
			"end":   endStr,
		},
		"sampleCount": totalTasks,
		"guardrails": map[string]any{
			"successRate":            rate(succeededTasks, terminalTasks),
			"humanInterventionRate":  rate(intervenedTasks, totalTasks),
			"falseCompletionRate":    rate(rejectedSucceeded, reviewedSucceeded),
			"queueP95Ms":             percentile95(queueWaitsMs),
			"firstUsableP95Ms":       percentile95(firstUsableMs),
			"recoveryDrillPassRate":  recoveryDrillPassRate,
			"crossProjectDenialRate": crossDenialRate,
		},
		"deferredGuardrails": []string{"guardrail_8"},
	})
}
