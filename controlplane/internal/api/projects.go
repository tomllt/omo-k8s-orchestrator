package api

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/contract"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/events"
)

type callerCtxKey struct{}

// Caller represents the authenticated user identity injected by auth middleware
// (or isolated test harnesses in M1/M2 prior to Task 43).
type Caller struct {
	UserID             string
	IsPlatformAdmin    bool
	IsComplianceReader bool
	IsPlatformSRE      bool
	AuthorizedProjects []string
}

// WithCaller attaches a Caller to ctx.
func WithCaller(ctx context.Context, c Caller) context.Context {
	return context.WithValue(ctx, callerCtxKey{}, c)
}

// CallerFrom extracts the authenticated Caller from ctx.
func CallerFrom(ctx context.Context) (Caller, bool) {
	c, ok := ctx.Value(callerCtxKey{}).(Caller)
	if !ok || c.UserID == "" {
		return Caller{}, false
	}
	return c, true
}

// BaseCommitResolver resolves a user-supplied baseCommit (or empty default branch)
// to a full commit SHA for a given project & repo.
type BaseCommitResolver func(ctx context.Context, projectID, repoURL, ref string) (string, error)

// CredentialCipher protects the plaintext accepted by the write-only credential endpoint.
type CredentialCipher interface {
	Encrypt(plaintext []byte) (string, error)
	Decrypt(cipherRef string) ([]byte, error)
}

// ServerOptions configures the Wave 2 control-plane API server.
type ServerOptions struct {
	MaxActiveProjects  int
	DefaultQueueTTL    time.Duration
	BaseCommitResolver BaseCommitResolver
	// CredentialCipher is required to write project credentials.
	CredentialCipher CredentialCipher
	// CallbackAllowlist maps projectID -> (callbackURL -> callbackTargetID).
	CallbackAllowlist map[string]map[string]string
	// ObjectStore backs artifact upload verification and presigned download (Wave 4).
	ObjectStore ObjectStore
	// DispatchTask launches the attempt for a freshly queued task (wired to the dispatcher in controld).
	DispatchTask func(ctx context.Context, taskID string) error
	// PresignTTL configures the requested presigned URL TTL (clamped to <= 900s).
	PresignTTL time.Duration
	// ExpiredArtifacts marks artifact IDs whose retention has expired (410 artifact_expired).
	ExpiredArtifacts map[string]bool
	// CancelDispatcher delivers internal cancel signals to a running Worker attempt (Wave 4).
	CancelDispatcher func(ctx context.Context, taskID, attemptID, commandID string) error
	// PlatformSettings provides the read-only deployment summary for GET /api/v1/platform/settings (Wave 5).
	PlatformSettings PlatformSettingsSummary
	// RecoveryDrillPassRate optionally overrides the recovery drill pass rate reported in guardrail 6 (Wave 6).
	RecoveryDrillPassRate *float64
}

// Server serves the /api/v1 control-plane business routes.
type Server struct {
	db     *sql.DB
	broker *events.Broker
	opts   ServerOptions
}

// NewServer constructs an API Server backed by db and broker.
func NewServer(db *sql.DB, broker *events.Broker, opts ServerOptions) *Server {
	if opts.MaxActiveProjects <= 0 {
		opts.MaxActiveProjects = 2
	}
	if opts.DefaultQueueTTL <= 0 {
		opts.DefaultQueueTTL = 30 * time.Minute
	}
	if opts.BaseCommitResolver == nil {
		opts.BaseCommitResolver = func(_ context.Context, _, _, ref string) (string, error) {
			if ref == "" {
				return "0000000000000000000000000000000000000000", nil
			}
			return ref, nil
		}
	}
	return &Server{db: db, broker: broker, opts: opts}
}

// ServeHTTP dispatches /api/v1/projects and /api/v1/tasks routes.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	caller, ok := CallerFrom(r.Context())
	if !ok {
		writeError(w, contract.CodeUnauthenticated, "Authentication required", nil)
		return
	}

	path := strings.TrimSuffix(r.URL.Path, "/")
	if path == "/api/v1/projects" {
		switch r.Method {
		case http.MethodGet:
			s.handleListProjects(w, r, caller)
		case http.MethodPost:
			s.handleCreateProject(w, r, caller)
		default:
			writeError(w, contract.CodeMethodNotAllowed, "Method not allowed", nil)
		}
		return
	}

	if strings.HasPrefix(path, "/api/v1/projects/") {
		rest := strings.TrimPrefix(path, "/api/v1/projects/")
		parts := strings.Split(rest, "/")
		projectID := parts[0]
		if projectID == "" {
			writeError(w, contract.CodeNotFound, "Resource not found", nil)
			return
		}
		if len(parts) == 1 {
			switch r.Method {
			case http.MethodGet:
				s.handleGetProject(w, r, caller, projectID)
			case http.MethodPatch:
				s.handlePatchProject(w, r, caller, projectID)
			default:
				writeError(w, contract.CodeMethodNotAllowed, "Method not allowed", nil)
			}
			return
		}
		if len(parts) == 2 {
			switch parts[1] {
			case "credentials":
				if r.Method == http.MethodPut {
					s.handlePutCredentials(w, r, caller, projectID)
				} else {
					writeError(w, contract.CodeMethodNotAllowed, "Method not allowed", nil)
				}
				return
			case "templates":
				switch r.Method {
				case http.MethodGet:
					s.handleListTemplates(w, r, caller, projectID)
				case http.MethodPost:
					s.handleMapTemplate(w, r, caller, projectID)
				default:
					writeError(w, contract.CodeMethodNotAllowed, "Method not allowed", nil)
				}
				return
			case "members":
				switch r.Method {
				case http.MethodGet:
					s.handleListProjectMembers(w, r, caller, projectID)
				case http.MethodPost:
					s.handleUpsertProjectMember(w, r, caller, projectID)
				default:
					writeError(w, contract.CodeMethodNotAllowed, "Method not allowed", nil)
				}
				return
			case "tasks":
				switch r.Method {
				case http.MethodPost:
					s.handleSubmitTask(w, r, caller, projectID)
				case http.MethodGet:
					s.handleListTasks(w, r, caller, projectID)
				default:
					writeError(w, contract.CodeMethodNotAllowed, "Method not allowed", nil)
				}
				return
			}
		}
		if len(parts) == 3 && parts[1] == "members" && parts[2] != "" {
			if r.Method == http.MethodDelete {
				s.handleDeleteProjectMember(w, r, caller, projectID, parts[2])
			} else {
				writeError(w, contract.CodeMethodNotAllowed, "Method not allowed", nil)
			}
			return
		}
		writeError(w, contract.CodeNotFound, "Resource not found", nil)
		return
	}

	if path == "/api/v1/audit" {
		if r.Method == http.MethodGet {
			s.handleQueryAudit(w, r, caller)
		} else {
			writeError(w, contract.CodeMethodNotAllowed, "Method not allowed", nil)
		}
		return
	}

	if path == "/api/v1/platform/settings" {
		if r.Method == http.MethodGet {
			s.handleGetPlatformSettings(w, r, caller)
		} else {
			writeError(w, contract.CodeMethodNotAllowed, "Method not allowed", nil)
		}
		return
	}

	if path == "/api/v1/metrics/north-star" {
		if r.Method == http.MethodGet {
			s.handleGetNorthStarMetrics(w, r, caller)
		} else {
			writeError(w, contract.CodeMethodNotAllowed, "Method not allowed", nil)
		}
		return
	}

	if strings.HasPrefix(path, "/api/v1/tasks/") {
		rest := strings.TrimPrefix(path, "/api/v1/tasks/")
		parts := strings.Split(rest, "/")
		taskID := parts[0]
		if len(parts) == 1 && taskID != "" {
			switch r.Method {
			case http.MethodGet:
				s.handleGetTask(w, r, caller, taskID)
			case http.MethodPatch:
				s.handlePatchTaskClassification(w, r, caller, taskID)
			default:
				writeError(w, contract.CodeMethodNotAllowed, "Method not allowed", nil)
			}
			return
		}
		if len(parts) == 2 && taskID != "" && parts[1] == "artifacts" {
			if r.Method == http.MethodGet {
				s.handleListArtifacts(w, r, caller, taskID)
			} else {
				writeError(w, contract.CodeMethodNotAllowed, "Method not allowed", nil)
			}
			return
		}
		if len(parts) == 2 && taskID != "" && parts[1] == "commands" {
			if r.Method == http.MethodPost {
				s.handlePostCommand(w, r, caller, taskID)
			} else {
				writeError(w, contract.CodeMethodNotAllowed, "Method not allowed", nil)
			}
			return
		}
		if len(parts) == 3 && taskID != "" && parts[1] == "commands" && parts[2] != "" {
			if r.Method == http.MethodGet {
				s.handleGetCommand(w, r, caller, taskID, parts[2])
			} else {
				writeError(w, contract.CodeMethodNotAllowed, "Method not allowed", nil)
			}
			return
		}
		if len(parts) == 2 && taskID != "" && parts[1] == "diagnostics" {
			if r.Method == http.MethodGet {
				s.handleGetTaskDiagnostics(w, r, caller, taskID)
			} else {
				writeError(w, contract.CodeMethodNotAllowed, "Method not allowed", nil)
			}
			return
		}
		if len(parts) == 2 && taskID != "" && parts[1] == "attempts" {
			if r.Method == http.MethodGet {
				s.handleListTaskAttempts(w, r, caller, taskID)
			} else {
				writeError(w, contract.CodeMethodNotAllowed, "Method not allowed", nil)
			}
			return
		}
		if len(parts) == 2 && taskID != "" && parts[1] == "events" {
			if r.Method == http.MethodGet {
				s.handleListTaskEvents(w, r, caller, taskID)
			} else {
				writeError(w, contract.CodeMethodNotAllowed, "Method not allowed", nil)
			}
			return
		}
		if len(parts) == 2 && taskID != "" && parts[1] == "review" {
			if r.Method == http.MethodPost {
				s.handlePostTaskReview(w, r, caller, taskID)
			} else {
				writeError(w, contract.CodeMethodNotAllowed, "Method not allowed", nil)
			}
			return
		}
	}

	if strings.HasPrefix(path, "/api/v1/artifacts/") {
		rest := strings.TrimPrefix(path, "/api/v1/artifacts/")
		parts := strings.Split(rest, "/")
		if len(parts) == 2 && parts[0] != "" && parts[1] == "download" {
			if r.Method == http.MethodGet {
				s.handleDownloadArtifact(w, r, caller, parts[0])
			} else {
				writeError(w, contract.CodeMethodNotAllowed, "Method not allowed", nil)
			}
			return
		}
	}

	writeError(w, contract.CodeNotFound, "Resource not found", nil)
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeError(w http.ResponseWriter, code contract.ErrorCode, msg string, details map[string]any) {
	def, ok := contract.ErrorDefinitionFor(code)
	httpStatus := http.StatusInternalServerError
	if ok {
		httpStatus = def.HTTP
	}
	writeErrorStatus(w, httpStatus, code, msg, details)
}

func writeErrorStatus(w http.ResponseWriter, status int, code contract.ErrorCode, msg string, details map[string]any) {
	if details == nil {
		details = map[string]any{}
	}
	writeJSON(w, status, contract.ApiErrorBody{
		Error: contract.ApiError{
			Code:      code,
			Message:   msg,
			Details:   details,
			RequestID: fmt.Sprintf("req_%d", time.Now().UnixNano()),
		},
	})
}

func (s *Server) memberRole(ctx context.Context, projectID, userID string) (string, bool, error) {
	var role string
	err := s.db.QueryRowContext(
		ctx,
		`SELECT role FROM project_members WHERE project_id = ? AND user_id = ?`,
		projectID, userID,
	).Scan(&role)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return role, true, nil
}

// Task 8: GET /api/v1/projects
func (s *Server) handleListProjects(w http.ResponseWriter, r *http.Request, caller Caller) {
	ctx := r.Context()
	rows, err := s.db.QueryContext(
		ctx,
		`SELECT p.id, p.name, p.org, p.trust_domain, p.status, p.max_concurrency, p.version,
		        (SELECT COUNT(*) FROM tasks t WHERE t.project_id = p.id AND t.status IN ('starting','running','cancel_requested')) AS running_count
		 FROM projects p
		 INNER JOIN project_members m ON m.project_id = p.id
		 WHERE m.user_id = ?
		 ORDER BY p.created_at ASC, p.id ASC`,
		caller.UserID,
	)
	if err != nil {
		writeError(w, contract.CodeInvalidRequest, "Failed to list projects", nil)
		return
	}
	defer rows.Close()

	type item struct {
		ID             string `json:"id"`
		Name           string `json:"name"`
		Org            string `json:"org"`
		TrustDomain    string `json:"trustDomain"`
		Status         string `json:"status"`
		MaxConcurrency int    `json:"maxConcurrency"`
		Version        int64  `json:"version"`
		RunningCount   int    `json:"runningCount"`
	}
	list := make([]item, 0)
	for rows.Next() {
		var it item
		if err := rows.Scan(&it.ID, &it.Name, &it.Org, &it.TrustDomain, &it.Status, &it.MaxConcurrency, &it.Version, &it.RunningCount); err != nil {
			writeError(w, contract.CodeInvalidRequest, "Failed to scan project", nil)
			return
		}
		list = append(list, it)
	}
	writeJSON(w, http.StatusOK, map[string]any{"projects": list})
}

// Task 152: GET /api/v1/projects/{projectId}
func (s *Server) handleGetProject(w http.ResponseWriter, r *http.Request, caller Caller, projectID string) {
	ctx := r.Context()
	_, isMember, err := s.memberRole(ctx, projectID, caller.UserID)
	if err != nil {
		writeError(w, contract.CodeInvalidRequest, "Membership lookup failed", nil)
		return
	}
	if !isMember {
		s.recordAudit(ctx, caller.UserID, "non_member", projectID, "", "project_get", "", "denied", map[string]any{"reason": "forbidden"})
		writeError(w, contract.CodeForbidden, "Forbidden", nil)
		return
	}

	var (
		id, name, org, trustDomain, status string
		maxConc                            int
		version                            int64
	)
	err = s.db.QueryRowContext(
		ctx,
		`SELECT id, name, org, trust_domain, status, max_concurrency, version FROM projects WHERE id = ?`,
		projectID,
	).Scan(&id, &name, &org, &trustDomain, &status, &maxConc, &version)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, contract.CodeNotFound, "Resource not found", nil)
		return
	}
	if err != nil {
		writeError(w, contract.CodeInvalidRequest, "Project lookup failed", nil)
		return
	}

	var credCount int
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM project_credentials WHERE project_id = ?`, projectID).Scan(&credCount)

	writeJSON(w, http.StatusOK, map[string]any{
		"id":                    id,
		"name":                  name,
		"org":                   org,
		"trustDomain":           trustDomain,
		"status":                status,
		"maxConcurrency":        maxConc,
		"version":               version,
		"credentialsConfigured": credCount > 0,
	})
}

// Task 65 & 164: POST /api/v1/projects
func (s *Server) handleCreateProject(w http.ResponseWriter, r *http.Request, caller Caller) {
	if !caller.IsPlatformAdmin {
		s.recordAudit(r.Context(), caller.UserID, "non_admin", "", "", "project_create", "", "denied", map[string]any{"reason": "platform_admin_required"})
		writeError(w, contract.CodeForbidden, "Platform admin required", nil)
		return
	}
	var req struct {
		ID                 string `json:"id"`
		Name               string `json:"name"`
		Org                string `json:"org"`
		TrustDomain        string `json:"trustDomain"`
		MaxConcurrency     int    `json:"maxConcurrency"`
		InitialOwnerUserID string `json:"initialOwnerUserId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, contract.CodeInvalidRequest, "Invalid JSON body", nil)
		return
	}
	if req.ID == "" || req.Name == "" || req.Org == "" || req.TrustDomain == "" {
		writeError(w, contract.CodeInvalidRequest, "Missing required project fields", nil)
		return
	}
	if req.InitialOwnerUserID == "" {
		writeError(w, contract.CodeInvalidInitialOwner, "Invalid initial owner", nil)
		return
	}
	if req.MaxConcurrency <= 0 {
		req.MaxConcurrency = 2
	}

	ctx := r.Context()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		writeError(w, contract.CodeInvalidRequest, "Failed to start transaction", nil)
		return
	}
	defer tx.Rollback()

	// Verify initial owner exists in users table.
	var ownerExists int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE id = ? AND status = 'active'`, req.InitialOwnerUserID).Scan(&ownerExists); err != nil {
		writeError(w, contract.CodeInvalidRequest, "Owner check failed", nil)
		return
	}
	if ownerExists == 0 {
		writeError(w, contract.CodeInvalidInitialOwner, "Invalid initial owner", nil)
		return
	}

	// Enforce active project quota inside the transaction (Task 164).
	var activeCount int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM projects WHERE status = 'active'`).Scan(&activeCount); err != nil {
		writeError(w, contract.CodeInvalidRequest, "Quota check failed", nil)
		return
	}
	if activeCount >= s.opts.MaxActiveProjects {
		writeError(w, contract.CodeProjectLimitReached, "Active project limit reached", nil)
		return
	}

	nowStr := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := tx.ExecContext(
		ctx,
		`INSERT INTO projects (id, name, org, trust_domain, status, max_concurrency, version, created_at)
		 VALUES (?, ?, ?, ?, 'active', ?, 0, ?)`,
		req.ID, req.Name, req.Org, req.TrustDomain, req.MaxConcurrency, nowStr,
	); err != nil {
		writeError(w, contract.CodeInvalidRequest, "Project creation failed", nil)
		return
	}

	if _, err := tx.ExecContext(
		ctx,
		`INSERT INTO project_members (project_id, user_id, role, granted_by, granted_at)
		 VALUES (?, ?, 'owner', ?, ?)`,
		req.ID, req.InitialOwnerUserID, caller.UserID, nowStr,
	); err != nil {
		writeError(w, contract.CodeInvalidRequest, "Initial owner grant failed", nil)
		return
	}

	detail, _ := json.Marshal(map[string]any{"initialOwnerUserId": req.InitialOwnerUserID})
	if _, err := tx.ExecContext(
		ctx,
		`INSERT INTO audit_log (actor, actor_role, project_id, action, outcome, at, detail)
		 VALUES (?, 'platform_admin', ?, 'project_create', 'succeeded', ?, ?)`,
		caller.UserID, req.ID, nowStr, string(detail),
	); err != nil {
		writeError(w, contract.CodeInvalidRequest, "Audit insert failed", nil)
		return
	}

	if err := tx.Commit(); err != nil {
		writeError(w, contract.CodeInvalidRequest, "Commit failed", nil)
		return
	}

	writeJSON(w, http.StatusCreated, map[string]any{
		"id":             req.ID,
		"name":           req.Name,
		"status":         "active",
		"maxConcurrency": req.MaxConcurrency,
		"version":        0,
	})
}

// Task 66: PATCH /api/v1/projects/{projectId}
func (s *Server) handlePatchProject(w http.ResponseWriter, r *http.Request, caller Caller, projectID string) {
	ctx := r.Context()
	role, isMember, err := s.memberRole(ctx, projectID, caller.UserID)
	if err != nil || !isMember || role != "owner" {
		s.recordAudit(ctx, caller.UserID, "non_owner", projectID, "", "project_patch", "", "denied", map[string]any{"reason": "project_owner_required"})
		writeError(w, contract.CodeForbidden, "Project owner required", nil)
		return
	}

	ifMatch := strings.Trim(strings.TrimSpace(r.Header.Get("If-Match")), `"`)
	expectedVer, err := strconv.ParseInt(ifMatch, 10, 64)
	if err != nil {
		writeError(w, contract.CodeInvalidRequest, "Valid numeric If-Match header required", nil)
		return
	}

	var req struct {
		MaxConcurrency *int    `json:"maxConcurrency"`
		Status         *string `json:"status"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, contract.CodeInvalidRequest, "Invalid JSON body", nil)
		return
	}

	res, err := s.db.ExecContext(
		ctx,
		`UPDATE projects
		 SET max_concurrency = COALESCE(?, max_concurrency),
		     status = COALESCE(?, status),
		     version = version + 1
		 WHERE id = ? AND version = ?`,
		req.MaxConcurrency, req.Status, projectID, expectedVer,
	)
	if err != nil {
		writeError(w, contract.CodeInvalidRequest, "Update failed", nil)
		return
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		var curVer int64
		if err := s.db.QueryRowContext(ctx, `SELECT version FROM projects WHERE id = ?`, projectID).Scan(&curVer); err != nil {
			writeError(w, contract.CodeNotFound, "Resource not found", nil)
			return
		}
		writeError(w, contract.CodeVersionConflict, "Version changed", map[string]any{"currentVersion": curVer})
		return
	}

	s.recordAudit(ctx, caller.UserID, "owner", projectID, "", "project_patch", "", "allowed", map[string]any{"version": expectedVer + 1})
	writeJSON(w, http.StatusOK, map[string]any{
		"id":      projectID,
		"version": expectedVer + 1,
	})
}

// Task 67: PUT /api/v1/projects/{projectId}/credentials (write-only)
func (s *Server) handlePutCredentials(w http.ResponseWriter, r *http.Request, caller Caller, projectID string) {
	ctx := r.Context()
	role, isMember, err := s.memberRole(ctx, projectID, caller.UserID)
	if err != nil || !isMember || role != "owner" {
		s.recordAudit(ctx, caller.UserID, "non_owner", projectID, "", "credentials_put", "", "denied", map[string]any{"reason": "project_owner_required"})
		writeError(w, contract.CodeForbidden, "Project owner required", nil)
		return
	}

	var req struct {
		Name   string `json:"name"`
		Secret string `json:"cipherRef"` // Legacy request field; its value is plaintext.
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Name == "" || req.Secret == "" {
		writeError(w, contract.CodeInvalidRequest, "name and cipherRef required", nil)
		return
	}

	if s.opts.CredentialCipher == nil {
		writeErrorStatus(w, http.StatusServiceUnavailable, "credential_encryption_unavailable", "Credential encryption is not configured", nil)
		return
	}

	plaintext := []byte(req.Secret)
	sum := sha256.Sum256(plaintext)
	cipherRef, err := s.opts.CredentialCipher.Encrypt(plaintext)
	if err != nil {
		writeErrorStatus(w, http.StatusInternalServerError, "credential_encryption_failed", "Failed to encrypt credential", nil)
		return
	}
	fp := hex.EncodeToString(sum[:])
	nowStr := time.Now().UTC().Format(time.RFC3339Nano)

	if _, err := s.db.ExecContext(
		ctx,
		`INSERT INTO project_credentials (project_id, name, cipher_ref, fingerprint, updated_at)
		 VALUES (?, ?, ?, ?, ?)
		 ON CONFLICT (project_id, name) DO UPDATE SET cipher_ref = excluded.cipher_ref, fingerprint = excluded.fingerprint, updated_at = excluded.updated_at`,
		projectID, req.Name, cipherRef, fp, nowStr,
	); err != nil {
		writeError(w, contract.CodeInvalidRequest, "Failed to store credential", nil)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{"updatedAt": nowStr})
}

// Task 165: GET/POST /api/v1/projects/{projectId}/templates
func (s *Server) handleListTemplates(w http.ResponseWriter, r *http.Request, caller Caller, projectID string) {
	ctx := r.Context()
	_, isMember, err := s.memberRole(ctx, projectID, caller.UserID)
	if err != nil || !isMember {
		writeError(w, contract.CodeForbidden, "Forbidden", nil)
		return
	}
	rows, err := s.db.QueryContext(
		ctx,
		`SELECT category, template_id, template_version FROM project_template_map WHERE project_id = ? ORDER BY category ASC`,
		projectID,
	)
	if err != nil {
		writeError(w, contract.CodeInvalidRequest, "Failed to list templates", nil)
		return
	}
	defer rows.Close()

	type mapping struct {
		Category        string `json:"category"`
		TemplateID      string `json:"templateId"`
		TemplateVersion string `json:"templateVersion"`
	}
	var out []mapping
	for rows.Next() {
		var m mapping
		if err := rows.Scan(&m.Category, &m.TemplateID, &m.TemplateVersion); err != nil {
			writeError(w, contract.CodeInvalidRequest, "Scan failed", nil)
			return
		}
		out = append(out, m)
	}
	if out == nil {
		out = []mapping{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"mappings": out})
}

func (s *Server) handleMapTemplate(w http.ResponseWriter, r *http.Request, caller Caller, projectID string) {
	ctx := r.Context()
	role, isMember, err := s.memberRole(ctx, projectID, caller.UserID)
	if err != nil || !isMember || role != "owner" {
		s.recordAudit(ctx, caller.UserID, "non_owner", projectID, "", "template_map", "", "denied", map[string]any{"reason": "project_owner_required"})
		writeError(w, contract.CodeForbidden, "Project owner required", nil)
		return
	}
	var req struct {
		Category        string `json:"category"`
		TemplateID      string `json:"templateId"`
		TemplateVersion string `json:"templateVersion"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Category == "" || req.TemplateID == "" || req.TemplateVersion == "" {
		writeError(w, contract.CodeInvalidRequest, "category, templateId and templateVersion required", nil)
		return
	}

	var rawSpec string
	err = s.db.QueryRowContext(
		ctx,
		`SELECT spec FROM templates WHERE id = ? AND version = ?`,
		req.TemplateID, req.TemplateVersion,
	).Scan(&rawSpec)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, contract.CodeInvalidRequest, "Template not found", nil)
		return
	}
	if err != nil {
		writeError(w, contract.CodeInvalidRequest, "Template lookup failed", nil)
		return
	}

	spec, err := ParseTemplateSpec(rawSpec)
	if err != nil || spec.SchemaVersion != 3 || !spec.Validated {
		writeError(w, contract.CodeInvalidRequest, "Template is not a validated v3 spec", nil)
		return
	}

	if _, err := s.db.ExecContext(
		ctx,
		`INSERT INTO project_template_map (project_id, category, template_id, template_version)
		 VALUES (?, ?, ?, ?)
		 ON CONFLICT (project_id, category) DO UPDATE SET template_id = excluded.template_id, template_version = excluded.template_version`,
		projectID, req.Category, req.TemplateID, req.TemplateVersion,
	); err != nil {
		writeError(w, contract.CodeInvalidRequest, "Mapping failed", nil)
		return
	}
	s.recordAudit(ctx, caller.UserID, "owner", projectID, "", "template_map", "", "allowed", map[string]any{"category": req.Category, "templateId": req.TemplateID, "templateVersion": req.TemplateVersion})
	writeJSON(w, http.StatusOK, map[string]any{
		"category":        req.Category,
		"templateId":      req.TemplateID,
		"templateVersion": req.TemplateVersion,
	})
}
