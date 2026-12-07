package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/contract"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/events"
)

const maxDiagnosticTextBytes = 4096

// PlatformSettingsSummary describes the read-only deployment configuration returned
// by GET /api/v1/platform/settings (Task 150).
type PlatformSettingsSummary struct {
	ClusterName             string   `json:"clusterName"`
	IsolationTier           string   `json:"isolationTier"`
	DefaultQueueTTLSec      int      `json:"defaultQueueTtlSec"`
	MaxActiveProjects       int      `json:"maxActiveProjects"`
	AllowedResourceProfiles []string `json:"allowedResourceProfiles"`
	RetentionDays           int      `json:"retentionDays"`
	PresignMaxTTLSec        int      `json:"presignMaxTtlSec"`
}

func (s *Server) recordAudit(
	ctx context.Context,
	actor, actorRole, projectID, taskID, action, commandID, outcome string,
	detail map[string]any,
) {
	if actor == "" {
		actor = "anonymous"
	}
	if actorRole == "" {
		actorRole = "non_member"
	}
	var projVal, taskVal, cmdVal any
	if projectID != "" {
		projVal = projectID
	}
	if taskID != "" {
		taskVal = taskID
	}
	if commandID != "" {
		cmdVal = commandID
	}
	var detailStr string
	if detail != nil {
		if b, err := json.Marshal(detail); err == nil {
			detailStr = string(b)
		}
	} else {
		detailStr = "{}"
	}
	_, _ = s.db.ExecContext(
		ctx,
		`INSERT INTO audit_log (actor, actor_role, project_id, task_id, action, command_id, outcome, at, detail)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		actor, actorRole, projVal, taskVal, action, cmdVal, outcome,
		time.Now().UTC().Format(time.RFC3339Nano), detailStr,
	)
}

func callerHasAuthorizedProject(caller Caller, projectID string) bool {
	if len(caller.AuthorizedProjects) == 0 {
		return true
	}
	for _, p := range caller.AuthorizedProjects {
		if p == projectID {
			return true
		}
	}
	return false
}

// ---------- Task 28 & 116: Project Member Management ----------

func (s *Server) handleListProjectMembers(w http.ResponseWriter, r *http.Request, caller Caller, projectID string) {
	ctx := r.Context()
	role, isMember, err := s.memberRole(ctx, projectID, caller.UserID)
	if err != nil || !isMember {
		s.recordAudit(ctx, caller.UserID, "non_member", projectID, "", "members_list", "", "denied", map[string]any{"reason": "forbidden"})
		writeError(w, contract.CodeForbidden, "Project membership required", nil)
		return
	}
	_ = role

	rows, err := s.db.QueryContext(
		ctx,
		`SELECT user_id, role, granted_by, granted_at FROM project_members WHERE project_id = ? ORDER BY user_id ASC`,
		projectID,
	)
	if err != nil {
		writeError(w, contract.CodeInvalidRequest, "Query failed", nil)
		return
	}
	defer rows.Close()

	items := make([]map[string]any, 0)
	for rows.Next() {
		var uid, mrole, grantedBy, grantedAt string
		if err := rows.Scan(&uid, &mrole, &grantedBy, &grantedAt); err != nil {
			writeError(w, contract.CodeInvalidRequest, "Scan failed", nil)
			return
		}
		items = append(items, map[string]any{
			"userId":    uid,
			"role":      mrole,
			"grantedBy": grantedBy,
			"grantedAt": grantedAt,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleUpsertProjectMember(w http.ResponseWriter, r *http.Request, caller Caller, projectID string) {
	ctx := r.Context()
	role, isMember, err := s.memberRole(ctx, projectID, caller.UserID)
	if err != nil || !isMember || role != "owner" {
		actorRole := "non_member"
		if isMember {
			actorRole = role
		} else if caller.IsPlatformAdmin {
			actorRole = "platform_admin"
		}
		s.recordAudit(ctx, caller.UserID, actorRole, projectID, "", "member_grant", "", "denied", map[string]any{"reason": "project_owner_required"})
		writeError(w, contract.CodeForbidden, "Project owner required", nil)
		return
	}

	var req struct {
		UserID string `json:"userId"`
		Role   string `json:"role"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.UserID) == "" {
		writeError(w, contract.CodeInvalidRequest, "userId and role are required", nil)
		return
	}
	if req.Role != "owner" && req.Role != "submitter" && req.Role != "reviewer" {
		writeError(w, contract.CodeInvalidRequest, "role must be owner, submitter, or reviewer", nil)
		return
	}

	// Ensure target user exists.
	var targetExists int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE id = ?`, req.UserID).Scan(&targetExists); err != nil || targetExists == 0 {
		writeError(w, contract.CodeInvalidRequest, "Target user does not exist", nil)
		return
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		writeError(w, contract.CodeInvalidRequest, "Begin tx failed", nil)
		return
	}
	defer tx.Rollback()

	var existingRole string
	err = tx.QueryRowContext(
		ctx,
		`SELECT role FROM project_members WHERE project_id = ? AND user_id = ?`,
		projectID, req.UserID,
	).Scan(&existingRole)
	existed := err == nil
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		writeError(w, contract.CodeInvalidRequest, "Lookup failed", nil)
		return
	}

	// Task 116: Prevent demoting the last owner of a project.
	if existed && existingRole == "owner" && req.Role != "owner" {
		var ownerCount int
		if err := tx.QueryRowContext(
			ctx,
			`SELECT COUNT(*) FROM project_members WHERE project_id = ? AND role = 'owner'`,
			projectID,
		).Scan(&ownerCount); err != nil {
			writeError(w, contract.CodeInvalidRequest, "Owner count failed", nil)
			return
		}
		if ownerCount <= 1 {
			writeError(w, contract.CodeStateConflict, "Cannot demote the last project owner", nil)
			return
		}
	}

	nowStr := time.Now().UTC().Format(time.RFC3339Nano)
	var action string
	var fromRole any
	if existed {
		action = "member_role_updated"
		fromRole = existingRole
		if _, err := tx.ExecContext(
			ctx,
			`UPDATE project_members SET role = ?, granted_by = ?, granted_at = ? WHERE project_id = ? AND user_id = ?`,
			req.Role, caller.UserID, nowStr, projectID, req.UserID,
		); err != nil {
			writeError(w, contract.CodeInvalidRequest, "Update failed", nil)
			return
		}
	} else {
		action = "member_added"
		if _, err := tx.ExecContext(
			ctx,
			`INSERT INTO project_members (project_id, user_id, role, granted_by, granted_at) VALUES (?, ?, ?, ?, ?)`,
			projectID, req.UserID, req.Role, caller.UserID, nowStr,
		); err != nil {
			writeError(w, contract.CodeInvalidRequest, "Insert failed", nil)
			return
		}
	}

	detailBytes, _ := json.Marshal(map[string]any{
		"actor":        caller.UserID,
		"targetUserId": req.UserID,
		"role":         req.Role,
		"fromRole":     fromRole,
		"toRole":       req.Role,
	})
	if _, err := tx.ExecContext(
		ctx,
		`INSERT INTO audit_log (actor, actor_role, project_id, action, outcome, at, detail)
		 VALUES (?, 'owner', ?, ?, 'allowed', ?, ?)`,
		caller.UserID, projectID, action, nowStr, string(detailBytes),
	); err != nil {
		writeError(w, contract.CodeInvalidRequest, "Audit write failed", nil)
		return
	}

	if err := tx.Commit(); err != nil {
		writeError(w, contract.CodeInvalidRequest, "Commit failed", nil)
		return
	}

	statusCode := http.StatusCreated
	if existed {
		statusCode = http.StatusOK
	}
	writeJSON(w, statusCode, map[string]any{
		"projectId": projectID,
		"userId":    req.UserID,
		"role":      req.Role,
		"grantedBy": caller.UserID,
		"grantedAt": nowStr,
	})
}

func (s *Server) handleDeleteProjectMember(w http.ResponseWriter, r *http.Request, caller Caller, projectID, targetUserID string) {
	ctx := r.Context()
	role, isMember, err := s.memberRole(ctx, projectID, caller.UserID)
	if err != nil || !isMember || role != "owner" {
		actorRole := "non_member"
		if isMember {
			actorRole = role
		} else if caller.IsPlatformAdmin {
			actorRole = "platform_admin"
		}
		s.recordAudit(ctx, caller.UserID, actorRole, projectID, "", "member_removed", "", "denied", map[string]any{
			"reason":       "project_owner_required",
			"targetUserId": targetUserID,
		})
		writeError(w, contract.CodeForbidden, "Project owner required", nil)
		return
	}

	// Task 116: self-delete requires explicit confirmation parameter.
	if targetUserID == caller.UserID && strings.ToLower(strings.TrimSpace(r.URL.Query().Get("confirm"))) != "true" {
		writeError(w, contract.CodeInvalidRequest, "Self-removal requires confirm=true", map[string]any{"requiredParam": "confirm=true"})
		return
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		writeError(w, contract.CodeInvalidRequest, "Begin tx failed", nil)
		return
	}
	defer tx.Rollback()

	var existingRole string
	err = tx.QueryRowContext(
		ctx,
		`SELECT role FROM project_members WHERE project_id = ? AND user_id = ?`,
		projectID, targetUserID,
	).Scan(&existingRole)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, contract.CodeNotFound, "Member not found", nil)
		return
	}
	if err != nil {
		writeError(w, contract.CodeInvalidRequest, "Lookup failed", nil)
		return
	}

	if existingRole == "owner" {
		var ownerCount int
		if err := tx.QueryRowContext(
			ctx,
			`SELECT COUNT(*) FROM project_members WHERE project_id = ? AND role = 'owner'`,
			projectID,
		).Scan(&ownerCount); err != nil {
			writeError(w, contract.CodeInvalidRequest, "Owner count failed", nil)
			return
		}
		if ownerCount <= 1 {
			writeError(w, contract.CodeStateConflict, "Cannot remove the last project owner", nil)
			return
		}
	}

	if _, err := tx.ExecContext(
		ctx,
		`DELETE FROM project_members WHERE project_id = ? AND user_id = ?`,
		projectID, targetUserID,
	); err != nil {
		writeError(w, contract.CodeInvalidRequest, "Delete failed", nil)
		return
	}

	nowStr := time.Now().UTC().Format(time.RFC3339Nano)
	detailBytes, _ := json.Marshal(map[string]any{
		"actor":        caller.UserID,
		"targetUserId": targetUserID,
		"role":         existingRole,
		"fromRole":     existingRole,
		"toRole":       nil,
	})
	if _, err := tx.ExecContext(
		ctx,
		`INSERT INTO audit_log (actor, actor_role, project_id, action, outcome, at, detail)
		 VALUES (?, 'owner', ?, 'member_removed', 'allowed', ?, ?)`,
		caller.UserID, projectID, nowStr, string(detailBytes),
	); err != nil {
		writeError(w, contract.CodeInvalidRequest, "Audit write failed", nil)
		return
	}

	if err := tx.Commit(); err != nil {
		writeError(w, contract.CodeInvalidRequest, "Commit failed", nil)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"removed": true,
		"userId":  targetUserID,
	})
}

// ---------- Task 29 & 117: Scoped Audit Log Query ----------

func parsePagination(r *http.Request) (after int64, limit int, ok bool, errMsg string) {
	limit = 100
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v < 1 || v > 500 {
			return 0, 0, false, "limit must be an integer between 1 and 500"
		}
		limit = v
	}
	if raw := strings.TrimSpace(r.URL.Query().Get("after")); raw != "" {
		v, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || v < 0 {
			return 0, 0, false, "after must be a non-negative integer cursor"
		}
		after = v
	}
	return after, limit, true, ""
}

func (s *Server) handleQueryAudit(w http.ResponseWriter, r *http.Request, caller Caller) {
	ctx := r.Context()

	// Determine authorized scope:
	// - Platform admin or compliance reader: global or caller.AuthorizedProjects
	// - Project owner: strictly their owned project IDs
	// - Submitter / Reviewer (owns 0 projects): 403 forbidden
	var (
		isGlobalScope  bool
		allowedProjIDs []string
	)
	if caller.IsPlatformAdmin || caller.IsComplianceReader {
		if len(caller.AuthorizedProjects) == 0 {
			isGlobalScope = true
		} else {
			allowedProjIDs = append(allowedProjIDs, caller.AuthorizedProjects...)
		}
	} else {
		rows, err := s.db.QueryContext(
			ctx,
			`SELECT project_id FROM project_members WHERE user_id = ? AND role = 'owner' ORDER BY project_id ASC`,
			caller.UserID,
		)
		if err != nil {
			writeError(w, contract.CodeInvalidRequest, "Scope lookup failed", nil)
			return
		}
		for rows.Next() {
			var pid string
			if err := rows.Scan(&pid); err == nil {
				allowedProjIDs = append(allowedProjIDs, pid)
			}
		}
		rows.Close()
		if len(allowedProjIDs) == 0 {
			s.recordAudit(ctx, caller.UserID, "member", "", "", "audit_query", "", "denied", map[string]any{"reason": "audit_scope_forbidden"})
			writeError(w, contract.CodeForbidden, "Audit access requires project owner, compliance reader, or platform admin role", nil)
			return
		}
	}

	after, limit, ok, errMsg := parsePagination(r)
	if !ok {
		writeError(w, contract.CodeInvalidRequest, errMsg, nil)
		return
	}

	q := r.URL.Query()
	filterProject := strings.TrimSpace(q.Get("projectId"))
	filterTask := strings.TrimSpace(q.Get("taskId"))
	filterActor := strings.TrimSpace(q.Get("actor"))
	filterAction := strings.TrimSpace(q.Get("action"))
	filterOutcome := strings.TrimSpace(q.Get("outcome"))

	// Filters only narrow authorized scope; requesting a project outside scope is denied.
	if filterProject != "" && !isGlobalScope {
		found := false
		for _, pid := range allowedProjIDs {
			if pid == filterProject {
				found = true
				break
			}
		}
		if !found {
			s.recordAudit(ctx, caller.UserID, "owner", filterProject, "", "audit_query", "", "denied", map[string]any{"reason": "project_out_of_scope"})
			writeError(w, contract.CodeForbidden, "Requested project is outside authorized audit scope", nil)
			return
		}
	}

	var conds []string
	var args []any

	if after > 0 {
		conds = append(conds, "id > ?")
		args = append(args, after)
	}
	if !isGlobalScope {
		placeholders := make([]string, len(allowedProjIDs))
		for i, pid := range allowedProjIDs {
			placeholders[i] = "?"
			args = append(args, pid)
		}
		conds = append(conds, fmt.Sprintf("project_id IN (%s)", strings.Join(placeholders, ",")))
	}
	if filterProject != "" {
		conds = append(conds, "project_id = ?")
		args = append(args, filterProject)
	}
	if filterTask != "" {
		conds = append(conds, "task_id = ?")
		args = append(args, filterTask)
	}
	if filterActor != "" {
		conds = append(conds, "actor = ?")
		args = append(args, filterActor)
	}
	if filterAction != "" {
		conds = append(conds, "action = ?")
		args = append(args, filterAction)
	}
	if filterOutcome != "" {
		conds = append(conds, "outcome = ?")
		args = append(args, filterOutcome)
	}

	query := `SELECT id, actor, actor_role, project_id, task_id, action, command_id, outcome, at, detail FROM audit_log`
	if len(conds) > 0 {
		query += " WHERE " + strings.Join(conds, " AND ")
	}
	query += " ORDER BY id ASC LIMIT ?"
	args = append(args, limit+1)

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		writeError(w, contract.CodeInvalidRequest, "Audit query failed", nil)
		return
	}
	defer rows.Close()

	items := make([]map[string]any, 0)
	hasMore := false
	for rows.Next() {
		if len(items) == limit {
			hasMore = true
			break
		}
		var (
			id                        int64
			actor, actorRole, action  string
			outcome, at               string
			projectID, taskID, cmdID  sql.NullString
			detailRaw                 sql.NullString
		)
		if err := rows.Scan(&id, &actor, &actorRole, &projectID, &taskID, &action, &cmdID, &outcome, &at, &detailRaw); err != nil {
			writeError(w, contract.CodeInvalidRequest, "Audit scan failed", nil)
			return
		}
		var detailObj any = map[string]any{}
		if detailRaw.Valid && detailRaw.String != "" {
			var parsed any
			if err := json.Unmarshal([]byte(detailRaw.String), &parsed); err == nil {
				detailObj = parsed
			}
		}
		entry := map[string]any{
			"id":        id,
			"actor":     actor,
			"actorRole": actorRole,
			"action":    action,
			"outcome":   outcome,
			"at":        at,
			"detail":    detailObj,
		}
		if projectID.Valid {
			entry["projectId"] = projectID.String
		}
		if taskID.Valid {
			entry["taskId"] = taskID.String
		}
		if cmdID.Valid {
			entry["commandId"] = cmdID.String
		}
		items = append(items, entry)
	}

	var nextCursor *int64
	if len(items) > 0 && hasMore {
		lastID := items[len(items)-1]["id"].(int64)
		nextCursor = &lastID
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"items":      items,
		"hasMore":    hasMore,
		"nextCursor": nextCursor,
	})
}

// ---------- Task 30, 118, 119, 159: Diagnostics ----------

var secretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)bearer\s+[A-Za-z0-9\-._~+/]+=*`),
	regexp.MustCompile(`(?i)(token|secret|password|passwd|api[_-]?key|private[_-]?key)\s*[:=]\s*[^\s,;"]+`),
	regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----[\s\S]*?-----END [A-Z ]*PRIVATE KEY-----`),
	regexp.MustCompile(`\b(sk-[A-Za-z0-9]{8,}|ghp_[A-Za-z0-9]{8,}|AKIA[0-9A-Z]{16})\b`),
}

func redactAndTruncate(s string) (string, bool) {
	out := s
	for _, re := range secretPatterns {
		out = re.ReplaceAllString(out, "[REDACTED]")
	}
	truncated := false
	if len(out) > maxDiagnosticTextBytes {
		out = out[:maxDiagnosticTextBytes]
		truncated = true
	}
	return out, truncated
}

func parseRFC3339(s string) (time.Time, bool) {
	if s == "" {
		return time.Time{}, false
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t, true
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, true
	}
	return time.Time{}, false
}

func durationMS(start, end string) *int64 {
	t0, ok0 := parseRFC3339(start)
	t1, ok1 := parseRFC3339(end)
	if !ok0 || !ok1 {
		return nil
	}
	ms := t1.Sub(t0).Milliseconds()
	if ms < 0 {
		ms = 0
	}
	return &ms
}

func (s *Server) handleGetTaskDiagnostics(w http.ResponseWriter, r *http.Request, caller Caller, taskID string) {
	ctx := r.Context()

	var (
		projectID, status         string
		createdAt                 string
		queuedAt, startedAt       sql.NullString
		finishedAt, queuedDL      sql.NullString
		terminalReason            sql.NullString
	)
	err := s.db.QueryRowContext(
		ctx,
		`SELECT project_id, status, created_at, queued_at, started_at, finished_at, queued_deadline, terminal_reason
		 FROM tasks WHERE id = ?`,
		taskID,
	).Scan(&projectID, &status, &createdAt, &queuedAt, &startedAt, &finishedAt, &queuedDL, &terminalReason)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, contract.CodeNotFound, "Resource not found", nil)
		return
	}
	if err != nil {
		writeError(w, contract.CodeInvalidRequest, "Task lookup failed", nil)
		return
	}

	// Project member OR authorized SRE can read diagnostics.
	_, isMember, mErr := s.memberRole(ctx, projectID, caller.UserID)
	sreAllowed := caller.IsPlatformSRE && callerHasAuthorizedProject(caller, projectID)
	if mErr != nil || (!isMember && !sreAllowed) {
		s.recordAudit(ctx, caller.UserID, "non_member", projectID, taskID, "diagnostics_read", "", "denied", map[string]any{"reason": "forbidden"})
		writeError(w, contract.CodeForbidden, "Project membership or authorized SRE role required", nil)
		return
	}

	// Read events in cursor order to derive exact segment boundaries and allowlisted error summaries.
	rows, err := s.db.QueryContext(
		ctx,
		`SELECT type, at, payload FROM task_events WHERE task_id = ? ORDER BY cursor ASC`,
		taskID,
	)
	if err != nil {
		writeError(w, contract.CodeInvalidRequest, "Event lookup failed", nil)
		return
	}
	defer rows.Close()

	var (
		queueStart, queueEnd     string
		startSegStart, startEnd  string
		runStart, runEnd         string
		extStart, extEnd         string
		stopProofAt              string
		imagePullFailure         map[string]any
		errorSummary             string
		errorTruncated           bool
	)

	if queuedAt.Valid && queuedAt.String != "" {
		queueStart = queuedAt.String
	}

	for rows.Next() {
		var evType, evAt, payloadRaw string
		if err := rows.Scan(&evType, &evAt, &payloadRaw); err != nil {
			continue
		}
		var payload map[string]any
		_ = json.Unmarshal([]byte(payloadRaw), &payload)

		switch contract.EventType(evType) {
		case contract.EventTaskQueued:
			if queueStart == "" {
				queueStart = evAt
			}
		case contract.EventAttemptLaunching:
			if queueStart != "" && queueEnd == "" {
				queueEnd = evAt
			}
			if startSegStart == "" {
				startSegStart = evAt
			}
		case contract.EventAttemptBound:
			if startSegStart == "" {
				startSegStart = evAt
			}
			startEnd = evAt
		case contract.EventTaskStarted:
			if startSegStart != "" && startEnd == "" {
				startEnd = evAt
			}
			if runStart == "" {
				runStart = evAt
			}
		case contract.EventAttemptLaunchFailed, contract.EventTaskFailedStart:
			reasonStr, _ := payload["reason"].(string)
			errCode, _ := payload["errorCode"].(string)
			imageStr, _ := payload["image"].(string)
			containerStr, _ := payload["container"].(string)
			if strings.Contains(reasonStr, "ErrImagePull") ||
				strings.Contains(reasonStr, "InvalidImageName") ||
				errCode == "ErrImagePull" || errCode == "InvalidImageName" {
				redacted, trunc := redactAndTruncate(reasonStr)
				imagePullFailure = map[string]any{
					"image":     imageStr,
					"container": containerStr,
					"reason":    redacted,
					"truncated": trunc,
				}
				if startSegStart == "" {
					startSegStart = evAt
				}
				// Image pull failure leaves start duration nil (never completed startup).
				startEnd = ""
			} else if reasonStr != "" {
				errorSummary, errorTruncated = redactAndTruncate(reasonStr)
			}
		case contract.EventAttemptAborted, contract.EventAttemptCompleted, contract.EventAttemptFailed,
			contract.EventTaskCancelled, contract.EventTaskSucceeded, contract.EventTaskFailed,
			contract.EventTaskFailedVerification:
			if sp, ok := payload["stopProofAt"].(string); ok && sp != "" {
				stopProofAt = sp
			} else if evType == string(contract.EventAttemptAborted) || evType == string(contract.EventTaskCancelled) {
				stopProofAt = evAt
			}
			if runStart != "" && runEnd == "" {
				runEnd = evAt
			}
			if rMsg, ok := payload["error"].(string); ok && rMsg != "" {
				errorSummary, errorTruncated = redactAndTruncate(rMsg)
			} else if rMsg, ok := payload["reason"].(string); ok && rMsg != "" && errorSummary == "" {
				errorSummary, errorTruncated = redactAndTruncate(rMsg)
			}
		case contract.EventVerificationFinished, contract.EventArtifactReady:
			if extStart == "" {
				extStart = evAt
			}
			extEnd = evAt
		}
	}

	if startedAt.Valid && startedAt.String != "" && runStart == "" {
		runStart = startedAt.String
	}

	// Consistency rules (Task 119):
	termReason := terminalReason.String
	awaitingStopProof := false
	if status == string(contract.TaskStatusCancelRequested) {
		awaitingStopProof = true
		runEnd = "" // still awaiting stop proof
	}
	if termReason == "queue_timeout" && queuedDL.Valid && queuedDL.String != "" {
		queueEnd = queuedDL.String
		startSegStart, startEnd = "", ""
		runStart, runEnd = "", ""
		extStart, extEnd = "", ""
	}
	if strings.Contains(termReason, "timeout") && termReason != "queue_timeout" && stopProofAt != "" && runStart != "" {
		runEnd = stopProofAt
	}
	if finishedAt.Valid && finishedAt.String != "" && runStart != "" && runEnd == "" && !awaitingStopProof {
		runEnd = finishedAt.String
	}

	buildSeg := func(name, st, en string, extra map[string]any) map[string]any {
		seg := map[string]any{
			"name":       name,
			"startedAt":  nil,
			"endedAt":    nil,
			"durationMs": nil,
		}
		if st != "" {
			seg["startedAt"] = st
		}
		if en != "" {
			seg["endedAt"] = en
		}
		if st != "" && en != "" {
			seg["durationMs"] = durationMS(st, en)
		}
		for k, v := range extra {
			seg[k] = v
		}
		return seg
	}

	startExtra := map[string]any{}
	if imagePullFailure != nil {
		startExtra["imagePullFailure"] = imagePullFailure
		// Ensure durationMs remains null on image pull failure.
		startEnd = ""
	}
	runExtra := map[string]any{}
	if awaitingStopProof {
		runExtra["awaitingStopProof"] = true
	}

	resp := map[string]any{
		"taskId":            taskID,
		"status":            status,
		"terminalReason":    nil,
		"awaitingStopProof": awaitingStopProof,
		"segments": map[string]any{
			"queue":    buildSeg("queue", queueStart, queueEnd, nil),
			"start":    buildSeg("start", startSegStart, startEnd, startExtra),
			"run":      buildSeg("run", runStart, runEnd, runExtra),
			"external": buildSeg("external", extStart, extEnd, nil),
		},
	}
	if terminalReason.Valid && terminalReason.String != "" {
		redacted, _ := redactAndTruncate(terminalReason.String)
		resp["terminalReason"] = redacted
	}
	if errorSummary != "" {
		resp["errorSummary"] = errorSummary
		resp["errorTruncated"] = errorTruncated
	}

	writeJSON(w, http.StatusOK, resp)
}

// ---------- Task 157 & 158: Attempts & Events Pagination ----------

func (s *Server) handleListTaskAttempts(w http.ResponseWriter, r *http.Request, caller Caller, taskID string) {
	ctx := r.Context()

	var projectID string
	err := s.db.QueryRowContext(ctx, `SELECT project_id FROM tasks WHERE id = ?`, taskID).Scan(&projectID)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, contract.CodeNotFound, "Resource not found", nil)
		return
	}
	if err != nil {
		writeError(w, contract.CodeInvalidRequest, "Task lookup failed", nil)
		return
	}
	_, isMember, mErr := s.memberRole(ctx, projectID, caller.UserID)
	if mErr != nil || !isMember {
		s.recordAudit(ctx, caller.UserID, "non_member", projectID, taskID, "attempts_list", "", "denied", map[string]any{"reason": "forbidden"})
		writeError(w, contract.CodeForbidden, "Project membership required", nil)
		return
	}

	after, limit, ok, errMsg := parsePagination(r)
	if !ok {
		writeError(w, contract.CodeInvalidRequest, errMsg, nil)
		return
	}

	rows, err := s.db.QueryContext(
		ctx,
		`SELECT id, fence, status, pod_name, pod_uid, image_digest, created_at
		 FROM attempts
		 WHERE task_id = ? AND fence > ?
		 ORDER BY fence ASC
		 LIMIT ?`,
		taskID, after, limit+1,
	)
	if err != nil {
		writeError(w, contract.CodeInvalidRequest, "Attempts query failed", nil)
		return
	}
	defer rows.Close()

	items := make([]map[string]any, 0)
	hasMore := false
	for rows.Next() {
		if len(items) == limit {
			hasMore = true
			break
		}
		var (
			id, status, createdAt       string
			fence                       int64
			podName, podUID, imgDigest  sql.NullString
		)
		if err := rows.Scan(&id, &fence, &status, &podName, &podUID, &imgDigest, &createdAt); err != nil {
			writeError(w, contract.CodeInvalidRequest, "Scan failed", nil)
			return
		}
		item := map[string]any{
			"id":        id,
			"taskId":    taskID,
			"fence":     fence,
			"status":    status,
			"createdAt": createdAt,
		}
		if podName.Valid {
			item["podName"] = podName.String
		}
		if podUID.Valid {
			item["podUid"] = podUID.String
		}
		if imgDigest.Valid {
			item["imageDigest"] = imgDigest.String
		}
		items = append(items, item)
	}

	var nextCursor *int64
	if len(items) > 0 && hasMore {
		lastFence := items[len(items)-1]["fence"].(int64)
		nextCursor = &lastFence
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"items":      items,
		"hasMore":    hasMore,
		"nextCursor": nextCursor,
	})
}

func (s *Server) handleListTaskEvents(w http.ResponseWriter, r *http.Request, caller Caller, taskID string) {
	ctx := r.Context()

	var projectID string
	err := s.db.QueryRowContext(ctx, `SELECT project_id FROM tasks WHERE id = ?`, taskID).Scan(&projectID)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, contract.CodeNotFound, "Resource not found", nil)
		return
	}
	if err != nil {
		writeError(w, contract.CodeInvalidRequest, "Task lookup failed", nil)
		return
	}
	_, isMember, mErr := s.memberRole(ctx, projectID, caller.UserID)
	if mErr != nil || !isMember {
		s.recordAudit(ctx, caller.UserID, "non_member", projectID, taskID, "events_list", "", "denied", map[string]any{"reason": "forbidden"})
		writeError(w, contract.CodeForbidden, "Project membership required", nil)
		return
	}

	after, limit, ok, errMsg := parsePagination(r)
	if !ok {
		writeError(w, contract.CodeInvalidRequest, errMsg, nil)
		return
	}

	rows, err := s.db.QueryContext(
		ctx,
		`SELECT cursor, attempt_id, type, at, payload
		 FROM task_events
		 WHERE task_id = ? AND cursor > ?
		 ORDER BY cursor ASC
		 LIMIT ?`,
		taskID, after, limit+1,
	)
	if err != nil {
		writeError(w, contract.CodeInvalidRequest, "Events query failed", nil)
		return
	}
	defer rows.Close()

	items := make([]map[string]any, 0)
	hasMore := false
	for rows.Next() {
		if len(items) == limit {
			hasMore = true
			break
		}
		var (
			cursor             int64
			attemptID          sql.NullString
			evType, at, rawPay string
		)
		if err := rows.Scan(&cursor, &attemptID, &evType, &at, &rawPay); err != nil {
			writeError(w, contract.CodeInvalidRequest, "Scan failed", nil)
			return
		}
		var payload any = map[string]any{}
		_ = json.Unmarshal([]byte(rawPay), &payload)
		item := map[string]any{
			"v":       contract.EnvelopeVersion,
			"taskId":  taskID,
			"cursor":  cursor,
			"type":    evType,
			"at":      at,
			"payload": payload,
		}
		if attemptID.Valid {
			item["attemptId"] = attemptID.String
		}
		items = append(items, item)
	}

	var nextCursor *int64
	if len(items) > 0 && hasMore {
		lastCur := items[len(items)-1]["cursor"].(int64)
		nextCursor = &lastCur
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"items":      items,
		"hasMore":    hasMore,
		"nextCursor": nextCursor,
	})
}

// ---------- Task 31, 120, 121: Task Reviews ----------

func (s *Server) handlePostTaskReview(w http.ResponseWriter, r *http.Request, caller Caller, taskID string) {
	ctx := r.Context()

	var projectID, status string
	err := s.db.QueryRowContext(ctx, `SELECT project_id, status FROM tasks WHERE id = ?`, taskID).Scan(&projectID, &status)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, contract.CodeNotFound, "Resource not found", nil)
		return
	}
	if err != nil {
		writeError(w, contract.CodeInvalidRequest, "Task lookup failed", nil)
		return
	}

	role, isMember, mErr := s.memberRole(ctx, projectID, caller.UserID)
	if mErr != nil || !isMember || role != "reviewer" {
		actorRole := "non_member"
		if isMember {
			actorRole = role
		}
		s.recordAudit(ctx, caller.UserID, actorRole, projectID, taskID, "task_review", "", "denied", map[string]any{"reason": "reviewer_role_required"})
		writeError(w, contract.CodeForbidden, "Project reviewer role required", nil)
		return
	}

	if status != string(contract.TaskStatusSucceeded) {
		writeError(w, contract.CodeStateConflict, "Reviews are only allowed on succeeded tasks", map[string]any{"status": status})
		return
	}

	var req struct {
		Decision string `json:"decision"`
		Reason   string `json:"reason,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, contract.CodeInvalidRequest, "Invalid request body", nil)
		return
	}
	if req.Decision != "accepted" && req.Decision != "rejected" {
		writeError(w, contract.CodeInvalidRequest, "decision must be accepted or rejected", nil)
		return
	}
	req.Reason = strings.TrimSpace(req.Reason)
	if req.Decision == "rejected" && req.Reason == "" {
		writeError(w, contract.CodeInvalidRequest, "reason is required when decision is rejected", nil)
		return
	}

	reviewID := fmt.Sprintf("rev_%d", time.Now().UnixNano())
	nowStr := time.Now().UTC().Format(time.RFC3339Nano)

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		writeError(w, contract.CodeInvalidRequest, "Begin tx failed", nil)
		return
	}
	defer tx.Rollback()

	var reasonVal any
	if req.Reason != "" {
		reasonVal = req.Reason
	}
	if _, err := tx.ExecContext(
		ctx,
		`INSERT INTO task_reviews (id, task_id, reviewer_id, decision, reason, at) VALUES (?, ?, ?, ?, ?, ?)`,
		reviewID, taskID, caller.UserID, req.Decision, reasonVal, nowStr,
	); err != nil {
		// Unique constraint on single accepted review or duplicate reviewer decision -> 409 state_conflict.
		writeError(w, contract.CodeStateConflict, "Conflicting review already recorded for this task", nil)
		return
	}

	if _, err := events.Append(ctx, tx, contract.TaskEvent{
		V:      contract.EnvelopeVersion,
		TaskID: taskID,
		Type:   contract.EventReviewRecorded,
		At:     nowStr,
		Payload: map[string]any{
			"reviewId":   reviewID,
			"reviewerId": caller.UserID,
			"decision":   req.Decision,
			"reason":     req.Reason,
		},
	}); err != nil {
		writeError(w, contract.CodeInvalidRequest, "Event append failed", nil)
		return
	}

	detailBytes, _ := json.Marshal(map[string]any{
		"reviewId": reviewID,
		"decision": req.Decision,
		"reason":   req.Reason,
	})
	if _, err := tx.ExecContext(
		ctx,
		`INSERT INTO audit_log (actor, actor_role, project_id, task_id, action, outcome, at, detail)
		 VALUES (?, 'reviewer', ?, ?, 'task_review', 'allowed', ?, ?)`,
		caller.UserID, projectID, taskID, nowStr, string(detailBytes),
	); err != nil {
		writeError(w, contract.CodeInvalidRequest, "Audit write failed", nil)
		return
	}

	if err := tx.Commit(); err != nil {
		writeError(w, contract.CodeInvalidRequest, "Commit failed", nil)
		return
	}

	if s.broker != nil {
		s.broker.Notify(taskID)
	}

	writeJSON(w, http.StatusCreated, map[string]any{
		"id":         reviewID,
		"taskId":     taskID,
		"reviewerId": caller.UserID,
		"decision":   req.Decision,
		"reason":     req.Reason,
		"at":         nowStr,
	})
}

// ---------- Task 150: Platform Settings (Admin Read-Only) ----------

func (s *Server) handleGetPlatformSettings(w http.ResponseWriter, r *http.Request, caller Caller) {
	ctx := r.Context()
	if !caller.IsPlatformAdmin {
		s.recordAudit(ctx, caller.UserID, "non_admin", "", "", "platform_settings_read", "", "denied", map[string]any{"reason": "platform_admin_required"})
		writeError(w, contract.CodeForbidden, "Platform admin required", nil)
		return
	}

	summary := s.opts.PlatformSettings
	if summary.ClusterName == "" {
		summary.ClusterName = "omo-k8s-default"
	}
	if summary.IsolationTier == "" {
		summary.IsolationTier = "gvisor-hardened"
	}
	if summary.DefaultQueueTTLSec <= 0 {
		summary.DefaultQueueTTLSec = int(s.opts.DefaultQueueTTL.Seconds())
	}
	if summary.MaxActiveProjects <= 0 {
		summary.MaxActiveProjects = s.opts.MaxActiveProjects
	}
	if len(summary.AllowedResourceProfiles) == 0 {
		summary.AllowedResourceProfiles = []string{"small", "medium", "large"}
	}
	if summary.RetentionDays <= 0 {
		summary.RetentionDays = 30
	}
	if summary.PresignMaxTTLSec <= 0 {
		summary.PresignMaxTTLSec = 900
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"readOnly": true,
		"settings": summary,
	})
}
