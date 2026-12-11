package api

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/contract"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/events"
)

type submitTaskRequest struct {
	RepoURL            string            `json:"repoUrl"`
	BaseCommit         string            `json:"baseCommit,omitempty"`
	Category           string            `json:"category,omitempty"`
	Description        string            `json:"description"`
	ResourceProfile    string            `json:"resourceProfile,omitempty"`
	RunBudgetSec       *int              `json:"runBudgetSec,omitempty"`
	RequestedResources map[string]int    `json:"requestedResources,omitempty"`
	Env                map[string]string `json:"env,omitempty"`
	SecurityOverrides  map[string]any    `json:"securityOverrides,omitempty"`
	CallbackURL        string            `json:"callbackUrl,omitempty"`
	RetriesReviewID    *string           `json:"retriesReviewId,omitempty"`
}

type submitTaskResponse struct {
	ID                  string  `json:"id"`
	Status              string  `json:"status"`
	QueuedDeadline      *string `json:"queuedDeadline"`
	RetriesReviewID     *string `json:"retriesReviewId,omitempty"`
	RetriesReviewReason *string `json:"retriesReviewReason,omitempty"`
}

func newTaskID(now time.Time, entropy io.Reader) (string, error) {
	var suffix [4]byte
	if _, err := io.ReadFull(entropy, suffix[:]); err != nil {
		return "", err
	}
	return fmt.Sprintf("tsk_%d_%x", now.UnixNano(), suffix), nil
}

func (s *Server) recordRejectionAudit(ctx context.Context, actor, role, projectID, action, reason string) {
	detail, _ := json.Marshal(map[string]any{"reason": reason})
	_, _ = s.db.ExecContext(
		ctx,
		`INSERT INTO audit_log (actor, actor_role, project_id, action, outcome, at, detail)
		 VALUES (?, ?, ?, ?, 'rejected', ?, ?)`,
		actor, role, projectID, action, time.Now().UTC().Format(time.RFC3339Nano), string(detail),
	)
}

// replayOrConflict answers a submit whose idempotency key already owns a task
// row: the same stored fingerprint gets the replay body (200 + Idempotent-Replay),
// a different one gets 409 idempotency_conflict. It reports whether it wrote a
// response; a false return with a nil error means the key is free.
//
// It is the single replay path for both the pre-check and the unique-violation
// recovery so the two cannot drift (H5).
func (s *Server) replayOrConflict(ctx context.Context, w http.ResponseWriter, projectID, idemKey, fingerprint string) (bool, error) {
	var resp submitTaskResponse
	var existingFP string
	var executionInput []byte
	err := s.db.QueryRowContext(
		ctx,
		`SELECT id, COALESCE(submission_fingerprint, ''), status, queued_deadline, execution_input
		 FROM tasks WHERE project_id = ? AND idempotency_key = ?`,
		projectID, idemKey,
	).Scan(&resp.ID, &existingFP, &resp.Status, &resp.QueuedDeadline, &executionInput)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if existingFP == fingerprint {
		// Retry metadata is part of the original submission snapshot.
		if len(executionInput) > 0 {
			var input struct {
				RetriesReviewID     *string `json:"retriesReviewId"`
				RetriesReviewReason string  `json:"retriesReviewReason"`
			}
			if err := json.Unmarshal(executionInput, &input); err != nil {
				return false, err
			}
			if input.RetriesReviewID != nil && strings.TrimSpace(*input.RetriesReviewID) != "" {
				resp.RetriesReviewID = input.RetriesReviewID
				resp.RetriesReviewReason = &input.RetriesReviewReason
			}
		}
		w.Header().Set("Idempotent-Replay", "true")
		writeJSON(w, http.StatusOK, resp)
		return true, nil
	}
	writeError(w, contract.CodeIdempotencyConflict, "Idempotency key reused with different payload", nil)
	return true, nil
}

// isUniqueViolation reports whether err is a unique-constraint failure. Postgres
// exposes SQLSTATE 23505; SQLite exposes extended constraint result codes.
func isUniqueViolation(err error) bool {
	var state interface{ SQLState() string }
	if errors.As(err, &state) {
		return state.SQLState() == "23505"
	}
	var sqliteErr *sqlite.Error
	if errors.As(err, &sqliteErr) {
		switch sqliteErr.Code() {
		case sqlite3.SQLITE_CONSTRAINT_PRIMARYKEY, sqlite3.SQLITE_CONSTRAINT_UNIQUE:
			return true
		}
	}
	return false
}

// Task 9, 68, 166, 167, 69, 168, 20, 155, 156: POST /api/v1/projects/{projectId}/tasks
func (s *Server) handleSubmitTask(w http.ResponseWriter, r *http.Request, caller Caller, projectID string) {
	ctx := r.Context()

	// Task 167: missing Idempotency-Key -> 400 missing_idempotency_key.
	idemKey := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if idemKey == "" {
		writeError(w, contract.CodeMissingIdempotencyKey, "Idempotency key required", nil)
		return
	}

	role, isMember, err := s.memberRole(ctx, projectID, caller.UserID)
	if err != nil || !isMember || (role != "owner" && role != "submitter") {
		s.recordRejectionAudit(ctx, caller.UserID, "non_member", projectID, "task_submit", "forbidden")
		writeError(w, contract.CodeForbidden, "Project submitter or owner required", nil)
		return
	}

	// Task 69: check project status allowlist -> 403 + rejection audit + 0 tasks.
	var projStatus string
	err = s.db.QueryRowContext(ctx, `SELECT status FROM projects WHERE id = ?`, projectID).Scan(&projStatus)
	if errors.Is(err, sql.ErrNoRows) {
		s.recordRejectionAudit(ctx, caller.UserID, role, projectID, "task_submit", "project_not_allowed")
		writeError(w, contract.CodeProjectNotAllowed, "Project not allowed", nil)
		return
	}
	if err != nil {
		writeError(w, contract.CodeInvalidRequest, "Project lookup failed", nil)
		return
	}
	if projStatus != "active" {
		s.recordRejectionAudit(ctx, caller.UserID, role, projectID, "task_submit", "project_"+projStatus)
		if projStatus == "suspended" {
			writeError(w, contract.CodeProjectSuspended, "Project is suspended", nil)
		} else {
			writeError(w, contract.CodeProjectNotAllowed, "Project not allowed", nil)
		}
		return
	}

	var req submitTaskRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Description == "" || req.RepoURL == "" {
		writeError(w, contract.CodeInvalidRequest, "repoUrl and description are required", nil)
		return
	}

	// Check repo allowlist.
	var repoAllowed bool
	err = s.db.QueryRowContext(
		ctx,
		`SELECT allowed FROM project_repos WHERE project_id = ? AND repo_url = ?`,
		projectID, req.RepoURL,
	).Scan(&repoAllowed)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !repoAllowed) {
		s.recordRejectionAudit(ctx, caller.UserID, role, projectID, "task_submit", "repo_not_allowed")
		writeError(w, contract.CodeProjectNotAllowed, "Repository not allowed for project", nil)
		return
	}
	if err != nil {
		writeError(w, contract.CodeInvalidRequest, "Repo lookup failed", nil)
		return
	}

	// Compute canonical fingerprint from raw caller submission fields BEFORE resolving defaults (Task 68).
	fingerprint, err := CanonicalFingerprint(req)
	if err != nil {
		writeError(w, contract.CodeInvalidRequest, "Fingerprint computation failed", nil)
		return
	}

	// Check idempotency replay / conflict before validating mutable config (M0 §4).
	// This is the fast path; a concurrent submit can still land between this read and
	// the INSERT below, which the INSERT failure then recovers from (H5).
	handled, err := s.replayOrConflict(ctx, w, projectID, idemKey, fingerprint)
	if err != nil {
		slog.Error("idempotency lookup failed", "projectId", projectID, "err", err)
		writeError(w, contract.CodeInvalidRequest, "Idempotency lookup failed", nil)
		return
	}
	if handled {
		return
	}

	// Task 155 & 156: validate security parameters and callback allowlist.
	constraints := SubmissionConstraints{
		RunBudgetSec:       req.RunBudgetSec,
		RequestedResources: req.RequestedResources,
		Env:                req.Env,
		SecurityOverrides:  req.SecurityOverrides,
		CallbackURL:        req.CallbackURL,
	}
	callbackTargetID, errCode, errMsg := ValidateSecurityAndCallback(constraints, s.opts.CallbackAllowlist[projectID])
	if errCode != "" {
		writeError(w, errCode, errMsg, nil)
		return
	}

	// Task 120: validate retriesReviewId (must exist, be rejected, and belong to same project).
	var retriesReviewReason string
	if req.RetriesReviewID != nil && strings.TrimSpace(*req.RetriesReviewID) != "" {
		revID := strings.TrimSpace(*req.RetriesReviewID)
		var revProjID, revDecision string
		var revReason sql.NullString
		err := s.db.QueryRowContext(
			ctx,
			`SELECT t.project_id, r.decision, r.reason
			 FROM task_reviews r
			 INNER JOIN tasks t ON t.id = r.task_id
			 WHERE r.id = ?`,
			revID,
		).Scan(&revProjID, &revDecision, &revReason)
		if errors.Is(err, sql.ErrNoRows) || err != nil {
			writeError(w, contract.CodeInvalidRequest, "Referenced review not found", nil)
			return
		}
		if revProjID != projectID {
			writeError(w, contract.CodeInvalidRequest, "Referenced review belongs to another project", nil)
			return
		}
		if revDecision != "rejected" {
			writeError(w, contract.CodeInvalidRequest, "Only rejected reviews can be retried", nil)
			return
		}
		retriesReviewReason = revReason.String
	}

	// Task 168: resolve baseCommit.
	resolvedCommit, err := s.opts.BaseCommitResolver(ctx, projectID, req.RepoURL, req.BaseCommit)
	if err != nil {
		writeError(w, contract.CodeInvalidBaseCommit, "Invalid base commit", nil)
		return
	}

	// Resolve category -> template mapping if category is supplied.
	var (
		status     = contract.TaskStatusNeedsClassification
		tplID      *string
		tplVer     *string
		tplHash    *string
		qDeadline  *string
		qAt        *string
		firstEvent = contract.EventTaskClassificationNeeded
	)
	now := time.Now().UTC()
	nowStr := contract.FormatDeadline(now)

	if strings.TrimSpace(req.Category) != "" {
		var tid, tver, tspec, thash string
		err := s.db.QueryRowContext(
			ctx,
			`SELECT m.template_id, m.template_version, t.spec, t.content_hash
			 FROM project_template_map m
			 INNER JOIN templates t ON t.id = m.template_id AND t.version = m.template_version
			 WHERE m.project_id = ? AND m.category = ?`,
			projectID, req.Category,
		).Scan(&tid, &tver, &tspec, &thash)
		if err == nil {
			spec, parseErr := ParseTemplateSpec(tspec)
			if parseErr != nil {
				writeError(w, contract.CodeInvalidRequest, "Invalid template spec", nil)
				return
			}
			// Task 20: tighten-only check against template limits.
			if code, msg := ValidateTightenOnly(constraints, spec.Limits); code != "" {
				writeError(w, code, msg, nil)
				return
			}
			status = contract.TaskStatusQueued
			tplID = &tid
			tplVer = &tver
			tplHash = &thash
			dl := contract.FormatDeadline(now.Add(s.opts.DefaultQueueTTL))
			qDeadline = &dl
			qAt = &nowStr
			firstEvent = contract.EventTaskQueued
		} else if !errors.Is(err, sql.ErrNoRows) {
			writeError(w, contract.CodeInvalidRequest, "Template lookup failed", nil)
			return
		}
	}

	// Build durable execution_input snapshot (storing callbackTargetId, never raw callbackUrl).
	var cbTarget any
	if callbackTargetID != "" {
		cbTarget = callbackTargetID
	}
	var catVal any
	if req.Category != "" {
		catVal = req.Category
	}
	execInputMap := map[string]any{
		"repoUrl":             req.RepoURL,
		"baseCommit":          resolvedCommit,
		"description":         req.Description,
		"category":            catVal,
		"resourceProfile":     req.ResourceProfile,
		"runBudgetSec":        req.RunBudgetSec,
		"requestedResources":  req.RequestedResources,
		"callbackTargetId":    cbTarget,
		"retriesReviewId":     req.RetriesReviewID,
		"retriesReviewReason": retriesReviewReason,
	}
	execInputBytes, _ := json.Marshal(execInputMap)
	var reqResBytes any
	if req.RequestedResources != nil {
		b, _ := json.Marshal(req.RequestedResources)
		reqResBytes = string(b)
	}

	taskID, err := newTaskID(now, rand.Reader)
	if err != nil {
		writeError(w, contract.CodeInvalidRequest, "Task ID generation failed", nil)
		return
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		writeError(w, contract.CodeInvalidRequest, "Begin tx failed", nil)
		return
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(
		ctx,
		`INSERT INTO tasks (
			id, project_id, category, template_id, template_version, template_hash,
			status, base_commit, run_budget_sec, requested_resources, idempotency_key,
			version, created_at, queued_at, queued_deadline, execution_input,
			submission_fingerprint, submitted_by, retries_review_id
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?, ?, ?, ?, ?, ?)`,
		taskID, projectID, catVal, tplID, tplVer, tplHash,
		string(status), resolvedCommit, req.RunBudgetSec, reqResBytes, idemKey,
		nowStr, qAt, qDeadline, string(execInputBytes),
		fingerprint, caller.UserID, req.RetriesReviewID,
	); err != nil {
		// H5: a concurrent submit with the same key won the INSERT after our
		// pre-check read. Its row is committed (we never were), so re-read it and
		// answer exactly as the serial replay path would.
		if isUniqueViolation(err) {
			// Release the transaction's connection before re-reading.
			_ = tx.Rollback()
			if handled, rerr := s.replayOrConflict(ctx, w, projectID, idemKey, fingerprint); rerr == nil && handled {
				return
			}
		}
		writeError(w, contract.CodeInvalidRequest, "Task insert failed", nil)
		return
	}

	if _, err := events.Append(ctx, tx, contract.TaskEvent{
		V:      contract.EnvelopeVersion,
		TaskID: taskID,
		Type:   firstEvent,
		At:     nowStr,
		Payload: map[string]any{
			"transition": contract.TransitionPayload{
				From:        nil,
				To:          status,
				TaskVersion: 1,
			},
		},
	}); err != nil {
		writeError(w, contract.CodeInvalidRequest, "Initial event append failed", nil)
		return
	}

	if err := tx.Commit(); err != nil {
		writeError(w, contract.CodeInvalidRequest, "Commit failed", nil)
		return
	}
	if s.broker != nil {
		s.broker.Notify(taskID)
	}

	s.recordAudit(ctx, caller.UserID, role, projectID, taskID, "task_submit", "", "allowed", map[string]any{
		"status":          status,
		"retriesReviewId": req.RetriesReviewID,
	})
	// The task is persisted and queued, so the launch runs detached from the
	// request: a dispatch failure is logged, never returned to the submitter.
	if status == contract.TaskStatusQueued && s.opts.DispatchTask != nil {
		go func(id string) {
			if err := s.opts.DispatchTask(context.WithoutCancel(ctx), id); err != nil {
				slog.Error("task dispatch failed", "taskId", id, "err", err)
			}
		}(taskID)
	}
	respBody := submitTaskResponse{
		ID:             taskID,
		Status:         string(status),
		QueuedDeadline: qDeadline,
	}
	if req.RetriesReviewID != nil && strings.TrimSpace(*req.RetriesReviewID) != "" {
		respBody.RetriesReviewID = req.RetriesReviewID
		respBody.RetriesReviewReason = &retriesReviewReason
	}
	writeJSON(w, http.StatusAccepted, respBody)
}

// Task 71: GET /api/v1/projects/{projectId}/tasks
func (s *Server) handleListTasks(w http.ResponseWriter, r *http.Request, caller Caller, projectID string) {
	ctx := r.Context()
	_, isMember, err := s.memberRole(ctx, projectID, caller.UserID)
	if err != nil || !isMember {
		s.recordAudit(ctx, caller.UserID, "non_member", projectID, "", "tasks_list", "", "denied", map[string]any{"reason": "forbidden"})
		writeError(w, contract.CodeForbidden, "Forbidden", nil)
		return
	}

	page := 1
	if raw := r.URL.Query().Get("page"); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v < 1 {
			writeError(w, contract.CodeInvalidRequest, "page must be >= 1", nil)
			return
		}
		page = v
	}
	limit := 20
	if raw := r.URL.Query().Get("limit"); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v < 1 || v > 100 {
			writeError(w, contract.CodeInvalidRequest, "limit must be between 1 and 100", nil)
			return
		}
		limit = v
	}

	where := []string{"project_id = ?"}
	args := []any{projectID}
	if st := r.URL.Query().Get("status"); st != "" {
		where = append(where, "status = ?")
		args = append(args, st)
	}
	if cat := r.URL.Query().Get("category"); cat != "" {
		where = append(where, "category = ?")
		args = append(args, cat)
	}
	whereSQL := strings.Join(where, " AND ")

	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM tasks WHERE `+whereSQL, args...).Scan(&total); err != nil {
		writeError(w, contract.CodeInvalidRequest, "Count failed", nil)
		return
	}

	offset := (page - 1) * limit
	queryArgs := append(append([]any{}, args...), limit, offset)
	rows, err := s.db.QueryContext(
		ctx,
		`SELECT id, status, category, version, queued_deadline FROM tasks WHERE `+whereSQL+` ORDER BY created_at DESC, id DESC LIMIT ? OFFSET ?`,
		queryArgs...,
	)
	if err != nil {
		writeError(w, contract.CodeInvalidRequest, "Query failed", nil)
		return
	}
	defer rows.Close()

	type row struct {
		ID             string  `json:"id"`
		Status         string  `json:"status"`
		Category       *string `json:"category"`
		Version        int64   `json:"version"`
		QueuedDeadline *string `json:"queuedDeadline"`
	}
	items := make([]row, 0)
	for rows.Next() {
		var (
			it       row
			cat, qdl sql.NullString
		)
		if err := rows.Scan(&it.ID, &it.Status, &cat, &it.Version, &qdl); err != nil {
			writeError(w, contract.CodeInvalidRequest, "Scan failed", nil)
			return
		}
		if cat.Valid {
			v := cat.String
			it.Category = &v
		}
		if qdl.Valid {
			v := qdl.String
			it.QueuedDeadline = &v
		}
		items = append(items, it)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"tasks": items,
		"total": total,
		"page":  page,
		"limit": limit,
	})
}

// Task 70 & 169: GET /api/v1/tasks/{taskId}
func (s *Server) handleGetTask(w http.ResponseWriter, r *http.Request, caller Caller, taskID string) {
	ctx := r.Context()
	var (
		projectID, status                                     string
		version                                               int64
		queueReason, tplID, tplVer, qDeadline, qAt, createdAt sql.NullString
	)
	err := s.db.QueryRowContext(
		ctx,
		`SELECT project_id, status, version, queue_reason, template_id, template_version, queued_deadline, queued_at, created_at
		 FROM tasks WHERE id = ?`,
		taskID,
	).Scan(&projectID, &status, &version, &queueReason, &tplID, &tplVer, &qDeadline, &qAt, &createdAt)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, contract.CodeNotFound, "Resource not found", nil)
		return
	}
	if err != nil {
		writeError(w, contract.CodeInvalidRequest, "Task lookup failed", nil)
		return
	}

	_, isMember, err := s.memberRole(ctx, projectID, caller.UserID)
	if err != nil || !isMember {
		writeError(w, contract.CodeForbidden, "Forbidden", nil)
		return
	}

	// Read start_deadline and run_deadline from current attempt (if any).
	var startDL, runDL sql.NullString
	_ = s.db.QueryRowContext(
		ctx,
		`SELECT start_deadline, run_deadline FROM attempts WHERE task_id = ? ORDER BY fence DESC LIMIT 1`,
		taskID,
	).Scan(&startDL, &runDL)

	// Task 70: compute FIFO queuePosition on read when queued with a non-null queue_reason.
	var queuePos *int
	if status == string(contract.TaskStatusQueued) && queueReason.Valid && queueReason.String != "" {
		orderKey := createdAt.String
		if qAt.Valid && qAt.String != "" {
			orderKey = qAt.String
		}
		var ahead int
		if err := s.db.QueryRowContext(
			ctx,
			`SELECT COUNT(*) FROM tasks
			 WHERE project_id = ? AND status = 'queued' AND queue_reason = ?
			   AND (COALESCE(queued_at, created_at) < ? OR (COALESCE(queued_at, created_at) = ? AND id <= ?))`,
			projectID, queueReason.String, orderKey, orderKey, taskID,
		).Scan(&ahead); err == nil && ahead > 0 {
			pos := ahead
			queuePos = &pos
		}
	}

	nullStr := func(ns sql.NullString) *string {
		if !ns.Valid {
			return nil
		}
		v := ns.String
		return &v
	}

	var retriesRevID sql.NullString
	_ = s.db.QueryRowContext(ctx, `SELECT retries_review_id FROM tasks WHERE id = ?`, taskID).Scan(&retriesRevID)

	reviews := make([]map[string]any, 0)
	var rejectionReason *string
	if revRows, rErr := s.db.QueryContext(
		ctx,
		`SELECT id, reviewer_id, decision, reason, at FROM task_reviews WHERE task_id = ? ORDER BY at ASC`,
		taskID,
	); rErr == nil {
		defer revRows.Close()
		for revRows.Next() {
			var rid, ruid, dec, rat string
			var rreason sql.NullString
			if err := revRows.Scan(&rid, &ruid, &dec, &rreason, &rat); err == nil {
				revItem := map[string]any{
					"id":         rid,
					"reviewerId": ruid,
					"decision":   dec,
					"reason":     nullStr(rreason),
					"at":         rat,
				}
				reviews = append(reviews, revItem)
				if dec == "rejected" && rreason.Valid && rreason.String != "" {
					v := rreason.String
					rejectionReason = &v
				}
			}
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"id":              taskID,
		"projectId":       projectID,
		"status":          status,
		"version":         version,
		"queueReason":     nullStr(queueReason),
		"queuePosition":   queuePos,
		"templateId":      nullStr(tplID),
		"templateVersion": nullStr(tplVer),
		"queuedDeadline":  nullStr(qDeadline),
		"startDeadline":   nullStr(startDL),
		"runDeadline":     nullStr(runDL),
		"retriesReviewId": nullStr(retriesRevID),
		"reviews":         reviews,
		"rejectionReason": rejectionReason,
	})
}

// Task 72: PATCH /api/v1/tasks/{taskId} (versioned classification bind & re-validate)
func (s *Server) handlePatchTaskClassification(w http.ResponseWriter, r *http.Request, caller Caller, taskID string) {
	ctx := r.Context()
	ifMatch := strings.Trim(strings.TrimSpace(r.Header.Get("If-Match")), `"`)
	expectedVer, err := strconv.ParseInt(ifMatch, 10, 64)
	if err != nil {
		writeError(w, contract.CodeInvalidRequest, "Valid numeric If-Match header required", nil)
		return
	}

	var req struct {
		Category string `json:"category"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.Category) == "" {
		writeError(w, contract.CodeInvalidRequest, "category is required", nil)
		return
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		writeError(w, contract.CodeInvalidRequest, "Begin tx failed", nil)
		return
	}
	defer tx.Rollback()

	var (
		projectID, status string
		version           int64
		execInputRaw      sql.NullString
		runBudget         sql.NullInt64
		reqResRaw         sql.NullString
	)
	err = tx.QueryRowContext(
		ctx,
		`SELECT project_id, status, version, execution_input, run_budget_sec, requested_resources FROM tasks WHERE id = ?`,
		taskID,
	).Scan(&projectID, &status, &version, &execInputRaw, &runBudget, &reqResRaw)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, contract.CodeNotFound, "Resource not found", nil)
		return
	}
	if err != nil {
		writeError(w, contract.CodeInvalidRequest, "Task lookup failed", nil)
		return
	}

	var role string
	err = tx.QueryRowContext(ctx, `SELECT role FROM project_members WHERE project_id = ? AND user_id = ?`, projectID, caller.UserID).Scan(&role)
	isMember := err == nil
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	if err != nil || !isMember || (role != "owner" && role != "submitter") {
		_ = tx.Rollback()
		s.recordAudit(ctx, caller.UserID, "non_member", projectID, taskID, "task_classify", "", "denied", map[string]any{"reason": "forbidden"})
		writeError(w, contract.CodeForbidden, "Forbidden", nil)
		return
	}
	if version != expectedVer {
		writeError(w, contract.CodeVersionConflict, "Version changed", map[string]any{"currentVersion": version})
		return
	}
	if status != string(contract.TaskStatusNeedsClassification) {
		writeError(w, contract.CodeStateConflict, "Task is not awaiting classification", nil)
		return
	}

	var tid, tver, tspec, thash string
	err = tx.QueryRowContext(
		ctx,
		`SELECT m.template_id, m.template_version, t.spec, t.content_hash
		 FROM project_template_map m
		 INNER JOIN templates t ON t.id = m.template_id AND t.version = m.template_version
		 WHERE m.project_id = ? AND m.category = ?`,
		projectID, req.Category,
	).Scan(&tid, &tver, &tspec, &thash)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, contract.CodeInvalidRequest, "Unknown category mapping", nil)
		return
	}
	if err != nil {
		writeError(w, contract.CodeInvalidRequest, "Template lookup failed", nil)
		return
	}

	spec, err := ParseTemplateSpec(tspec)
	if err != nil {
		writeError(w, contract.CodeInvalidRequest, "Invalid template spec", nil)
		return
	}

	// Re-validate original requested constraints using Task 20's shared validator.
	var c SubmissionConstraints
	if runBudget.Valid {
		v := int(runBudget.Int64)
		c.RunBudgetSec = &v
	}
	if reqResRaw.Valid && reqResRaw.String != "" {
		_ = json.Unmarshal([]byte(reqResRaw.String), &c.RequestedResources)
	}
	if code, msg := ValidateTightenOnly(c, spec.Limits); code != "" {
		writeError(w, code, msg, nil)
		return
	}

	// Update execution_input.category without altering submission_fingerprint.
	execMap := map[string]any{}
	if execInputRaw.Valid && execInputRaw.String != "" {
		_ = json.Unmarshal([]byte(execInputRaw.String), &execMap)
	}
	execMap["category"] = req.Category
	newExecInput, _ := json.Marshal(execMap)

	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339Nano)
	qDeadline := contract.FormatDeadline(now.Add(s.opts.DefaultQueueTTL))
	newVer := version + 1

	res, err := tx.ExecContext(
		ctx,
		`UPDATE tasks
		 SET category = ?, template_id = ?, template_version = ?, template_hash = ?,
		     status = 'queued', queued_at = ?, queued_deadline = ?, execution_input = ?, version = ?
		 WHERE id = ? AND version = ? AND status = 'needs_classification'`,
		req.Category, tid, tver, thash, nowStr, qDeadline, string(newExecInput), newVer, taskID, version,
	)
	if err != nil {
		writeError(w, contract.CodeInvalidRequest, "Update failed", nil)
		return
	}
	if n, _ := res.RowsAffected(); n != 1 {
		writeError(w, contract.CodeVersionConflict, "Version changed", nil)
		return
	}

	fromStatus := contract.TaskStatusNeedsClassification
	if _, err := events.Append(ctx, tx, contract.TaskEvent{
		V:      contract.EnvelopeVersion,
		TaskID: taskID,
		Type:   contract.EventTaskQueued,
		At:     nowStr,
		Payload: map[string]any{
			"transition": contract.TransitionPayload{
				From:        &fromStatus,
				To:          contract.TaskStatusQueued,
				TaskVersion: newVer,
			},
			"templateId":      tid,
			"templateVersion": tver,
		},
	}); err != nil {
		writeError(w, contract.CodeInvalidRequest, "Event append failed", nil)
		return
	}

	if err := tx.Commit(); err != nil {
		writeError(w, contract.CodeInvalidRequest, "Commit failed", nil)
		return
	}
	if s.broker != nil {
		s.broker.Notify(taskID)
	}

	s.recordAudit(ctx, caller.UserID, role, projectID, taskID, "task_classify", "", "allowed", map[string]any{"category": req.Category, "templateId": tid})
	writeJSON(w, http.StatusOK, map[string]any{
		"id":              taskID,
		"status":          contract.TaskStatusQueued,
		"version":         newVer,
		"templateId":      tid,
		"templateVersion": tver,
		"queuedDeadline":  qDeadline,
	})
}
