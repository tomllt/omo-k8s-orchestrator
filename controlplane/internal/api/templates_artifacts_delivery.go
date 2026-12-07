package api

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/contract"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/events"
)

// MaxPresignTTL is the hard cap on presigned artifact download URLs (Task 185: 900 seconds).
const MaxPresignTTL = 900 * time.Second

var (
	ErrInvalidTemplateV3   = errors.New("api: invalid v3 template spec")
	ErrInvalidReportV1     = errors.New("api: invalid v1 report schema")
	ErrArtifactDigestCheck = errors.New("api: artifact digest or byte size mismatch")
	ErrArtifactDuplicate   = errors.New("api: artifact already registered for (taskId, attemptId, kind)")
	ErrCallbackNotAllowed  = errors.New("api: callback host not in allowlist")
	artifactKeySegment     = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
)

type invalidArtifactInput string

func (e invalidArtifactInput) Error() string                 { return string(e) }
func (e invalidArtifactInput) ErrorCode() contract.ErrorCode { return contract.CodeInvalidRequest }

// ValidateTemplateV3Spec enforces v3 template structure (Task 22):
// schemaVersion==3/"v3", varSchema, tools (or toolAllowlist), limits, and validated flag.
func ValidateTemplateV3Spec(raw []byte) error {
	var spec map[string]any
	if err := json.Unmarshal(raw, &spec); err != nil {
		return fmt.Errorf("%w: malformed JSON", ErrInvalidTemplateV3)
	}
	v := spec["schemaVersion"]
	if v != float64(3) && v != "v3" {
		return fmt.Errorf("%w: schemaVersion must be 3 or v3", ErrInvalidTemplateV3)
	}
	if _, ok := spec["varSchema"].(map[string]any); !ok {
		return fmt.Errorf("%w: varSchema object is required", ErrInvalidTemplateV3)
	}
	tools, okTools := spec["tools"].([]any)
	allow, okAllow := spec["toolAllowlist"].([]any)
	if (!okTools || len(tools) == 0) && (!okAllow || len(allow) == 0) {
		return fmt.Errorf("%w: non-empty tools list is required", ErrInvalidTemplateV3)
	}
	if _, ok := spec["limits"].(map[string]any); !ok {
		return fmt.Errorf("%w: limits object is required", ErrInvalidTemplateV3)
	}
	return nil
}

// ValidateReportV1 validates structured report v1 schema (Task 106):
// requires summary (string), filesChanged ([]string), checks ([]any), risks ([]any), nextSteps ([]any).
func ValidateReportV1(raw []byte) error {
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return fmt.Errorf("%w: invalid JSON", ErrInvalidReportV1)
	}
	summary, ok := m["summary"].(string)
	if !ok || strings.TrimSpace(summary) == "" {
		return fmt.Errorf("%w: summary must be a non-empty string", ErrInvalidReportV1)
	}
	for _, arrField := range []string{"filesChanged", "checks", "risks", "nextSteps"} {
		v, exists := m[arrField]
		if !exists {
			return fmt.Errorf("%w: missing required field %s", ErrInvalidReportV1, arrField)
		}
		if _, isArr := v.([]any); !isArr {
			return fmt.Errorf("%w: field %s must be an array", ErrInvalidReportV1, arrField)
		}
	}
	return nil
}

// ObjectMeta holds HEAD metadata returned by private object storage (Tasks 105, 184).
type ObjectMeta struct {
	Key    string
	Bytes  int64
	SHA256 string
}

// ObjectStore abstracts private artifact object storage with checksum metadata and presigned URLs.
type ObjectStore interface {
	PutObject(ctx context.Context, key string, data []byte, expectedSHA256 string) (ObjectMeta, error)
	HeadObject(ctx context.Context, key string) (ObjectMeta, bool, error)
	PresignGet(ctx context.Context, key string, ttl time.Duration) (url string, expiresAt time.Time, err error)
}

// MemoryObjectStore is an in-process private object store for tests and M2 verification.
type MemoryObjectStore struct {
	mu        sync.Mutex
	objects   map[string]ObjectMeta
	SignCalls int
}

// NewMemoryObjectStore constructs a MemoryObjectStore.
func NewMemoryObjectStore() *MemoryObjectStore {
	return &MemoryObjectStore{objects: make(map[string]ObjectMeta)}
}

func (m *MemoryObjectStore) PutObject(_ context.Context, key string, data []byte, expectedSHA256 string) (ObjectMeta, error) {
	sum := sha256.Sum256(data)
	actual := hex.EncodeToString(sum[:])
	meta := ObjectMeta{
		Key:    key,
		Bytes:  int64(len(data)),
		SHA256: actual,
	}
	if expectedSHA256 != "" && expectedSHA256 != actual {
		// Store actual computed checksum so HEAD verification detects mismatch if queried.
		meta.SHA256 = actual
	}
	m.mu.Lock()
	m.objects[key] = meta
	m.mu.Unlock()
	return meta, nil
}

func (m *MemoryObjectStore) HeadObject(_ context.Context, key string) (ObjectMeta, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	meta, ok := m.objects[key]
	return meta, ok, nil
}

// CorruptMetadata simulates storage-side object tampering or size/digest drift for Task 184 tests.
func (m *MemoryObjectStore) CorruptMetadata(key string, newBytes int64, newSHA256 string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if meta, ok := m.objects[key]; ok {
		if newBytes >= 0 {
			meta.Bytes = newBytes
		}
		if newSHA256 != "" {
			meta.SHA256 = newSHA256
		}
		m.objects[key] = meta
	}
}

func (m *MemoryObjectStore) PresignGet(_ context.Context, key string, ttl time.Duration) (string, time.Time, error) {
	if ttl <= 0 {
		ttl = 5 * time.Minute
	}
	if ttl > MaxPresignTTL {
		ttl = MaxPresignTTL
	}
	m.mu.Lock()
	m.SignCalls++
	m.mu.Unlock()
	exp := time.Now().UTC().Add(ttl)
	signed := fmt.Sprintf("https://storage.private.local/%s?X-Amz-Expires=%d&sig=signed", key, int(ttl.Seconds()))
	return signed, exp, nil
}

// ArtifactUploadInput describes a verified artifact upload and registration (Tasks 105, 106, 182, 183).
type ArtifactUploadInput struct {
	ArtifactID     string
	TaskID         string
	AttemptID      string
	Kind           string // "patch" or "report"
	Content        []byte
	ExpectedSHA256 string
	ExpectedBytes  int64
}

// RegisterVerifiedArtifact uploads to private object storage at `taskId/attemptId/{kind}`,
// HEAD-verifies size & SHA-256, validates report v1 schema if kind=="report", rejects duplicates
// with ErrArtifactDuplicate (409), and atomically writes the artifacts index + artifact_ready event.
func RegisterVerifiedArtifact(ctx context.Context, db *sql.DB, broker *events.Broker, store ObjectStore, in ArtifactUploadInput) (ObjectMeta, error) {
	for _, segment := range []struct{ field, value string }{
		{"taskId", in.TaskID},
		{"attemptId", in.AttemptID},
		{"kind", in.Kind},
	} {
		if !artifactKeySegment.MatchString(segment.value) {
			return ObjectMeta{}, invalidArtifactInput("api: invalid artifact " + segment.field + " key segment")
		}
	}
	if in.Kind != "patch" && in.Kind != "report" {
		return ObjectMeta{}, invalidArtifactInput(fmt.Sprintf("api: invalid artifact kind %q", in.Kind))
	}
	if in.Kind == "report" {
		if err := ValidateReportV1(in.Content); err != nil {
			return ObjectMeta{}, err
		}
	}

	key := fmt.Sprintf("%s/%s/%s", in.TaskID, in.AttemptID, in.Kind)
	if _, err := store.PutObject(ctx, key, in.Content, in.ExpectedSHA256); err != nil {
		return ObjectMeta{}, err
	}

	// Read back via HEAD and verify both byte length and SHA-256 (Tasks 105, 182).
	meta, ok, err := store.HeadObject(ctx, key)
	if err != nil || !ok {
		return ObjectMeta{}, fmt.Errorf("%w: head object missing", ErrArtifactDigestCheck)
	}
	if (in.ExpectedBytes > 0 && meta.Bytes != in.ExpectedBytes) || (in.ExpectedSHA256 != "" && meta.SHA256 != in.ExpectedSHA256) {
		return ObjectMeta{}, fmt.Errorf("%w: got bytes=%d sha=%s want bytes=%d sha=%s",
			ErrArtifactDigestCheck, meta.Bytes, meta.SHA256, in.ExpectedBytes, in.ExpectedSHA256)
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return ObjectMeta{}, err
	}
	defer tx.Rollback()

	artID := in.ArtifactID
	if artID == "" {
		artID = fmt.Sprintf("art_%s_%s_%s", in.TaskID, in.AttemptID, in.Kind)
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO artifacts (id, task_id, attempt_id, kind, uri, sha256, bytes)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		artID, in.TaskID, in.AttemptID, in.Kind, key, meta.SHA256, meta.Bytes,
	); err != nil {
		if isUniqueViolation(err) {
			return ObjectMeta{}, ErrArtifactDuplicate
		}
		return ObjectMeta{}, err
	}

	attCopy := in.AttemptID
	if _, err := events.Append(ctx, tx, contract.TaskEvent{
		TaskID:    in.TaskID,
		AttemptID: &attCopy,
		Type:      contract.EventArtifactReady,
		Payload: map[string]any{
			"artifactId": artID,
			"kind":       in.Kind,
			"sha256":     meta.SHA256,
			"bytes":      meta.Bytes,
		},
	}); err != nil {
		return ObjectMeta{}, err
	}

	if err := tx.Commit(); err != nil {
		return ObjectMeta{}, err
	}
	if broker != nil {
		broker.Notify(in.TaskID)
	}
	return meta, nil
}

// handleListArtifacts serves GET /api/v1/tasks/{taskId}/artifacts (Task 25).
// Returns only task-scoped {id, kind, bytes, sha256} — never private object URIs or presigned links.
func (s *Server) handleListArtifacts(w http.ResponseWriter, r *http.Request, caller Caller, taskID string) {
	var projectID string
	if err := s.db.QueryRowContext(r.Context(), `SELECT project_id FROM tasks WHERE id = ?`, taskID).Scan(&projectID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, contract.CodeNotFound, "Task not found", nil)
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	if !caller.IsPlatformAdmin {
		_, isMember, err := s.memberRole(r.Context(), projectID, caller.UserID)
		if err != nil || !isMember {
			s.recordAudit(r.Context(), caller.UserID, "non_member", projectID, taskID, "artifacts_list", "", "denied", map[string]any{"reason": "forbidden"})
			writeError(w, contract.CodeForbidden, "Project membership required", nil)
			return
		}
	}

	rows, err := s.db.QueryContext(r.Context(), `
		SELECT id, kind, bytes, sha256
		FROM artifacts
		WHERE task_id = ?
		ORDER BY created_at ASC, id ASC`, taskID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	defer rows.Close()

	items := make([]map[string]any, 0)
	for rows.Next() {
		var id, kind, sha string
		var size int64
		if err := rows.Scan(&id, &kind, &size, &sha); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		items = append(items, map[string]any{
			"id":     id,
			"kind":   kind,
			"bytes":  size,
			"sha256": sha,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// handleDownloadArtifact serves GET /api/v1/artifacts/{artifactId}/download (Tasks 107, 184, 185).
func (s *Server) handleDownloadArtifact(w http.ResponseWriter, r *http.Request, caller Caller, artifactID string) {
	var taskID, projectID, uri, idxSHA string
	var idxBytes int64
	err := s.db.QueryRowContext(r.Context(), `
		SELECT a.task_id, t.project_id, a.uri, a.sha256, a.bytes
		FROM artifacts a JOIN tasks t ON t.id = a.task_id
		WHERE a.id = ?`, artifactID).Scan(&taskID, &projectID, &uri, &idxSHA, &idxBytes)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, contract.CodeNotFound, "Artifact not found", nil)
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}

	if !caller.IsPlatformAdmin {
		_, isMember, err := s.memberRole(r.Context(), projectID, caller.UserID)
		if err != nil || !isMember {
			s.recordAudit(r.Context(), caller.UserID, "non_member", projectID, taskID, "artifact_download", "", "denied", map[string]any{"reason": "forbidden"})
			writeError(w, contract.CodeForbidden, "Project membership required", nil)
			return
		}
	}

	if s.opts.ExpiredArtifacts != nil && s.opts.ExpiredArtifacts[artifactID] {
		writeError(w, contract.CodeArtifactExpired, "Artifact retention expired", nil)
		return
	}

	if s.opts.ObjectStore == nil {
		writeError(w, contract.CodeNotFound, "Object storage unavailable", nil)
		return
	}

	// Task 184: HEAD object before signing; mismatch -> zero signer calls, 404 not_found, 1 audit row.
	meta, exists, err := s.opts.ObjectStore.HeadObject(r.Context(), uri)
	if err != nil || !exists || meta.Bytes != idxBytes || meta.SHA256 != idxSHA {
		mismatched := []string{}
		if !exists {
			mismatched = append(mismatched, "missing")
		} else {
			if meta.Bytes != idxBytes {
				mismatched = append(mismatched, "bytes")
			}
			if meta.SHA256 != idxSHA {
				mismatched = append(mismatched, "sha256")
			}
		}
		detail, _ := json.Marshal(map[string]any{
			"artifactId":       artifactID,
			"mismatchedFields": mismatched,
		})
		_, _ = s.db.ExecContext(r.Context(), `
			INSERT INTO audit_log (actor, actor_role, project_id, task_id, action, outcome, at, detail)
			VALUES (?, 'member', ?, ?, 'artifact_integrity_mismatch', 'rejected', ?, ?)`,
			caller.UserID, projectID, taskID, time.Now().UTC().Format(time.RFC3339Nano), string(detail),
		)
		writeError(w, contract.CodeNotFound, "Artifact not deliverable", nil)
		return
	}

	// Task 185: clamp TTL to min(configured, 900s).
	ttl := s.opts.PresignTTL
	if ttl <= 0 {
		ttl = 5 * time.Minute
	}
	if ttl > MaxPresignTTL {
		ttl = MaxPresignTTL
	}

	signedURL, expiresAt, err := s.opts.ObjectStore.PresignGet(r.Context(), uri, ttl)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"artifactId": artifactID,
		"url":        signedURL,
		"expiresAt":  expiresAt.UTC().Format(time.RFC3339),
	})
}

// CommittedCallbackPayload is constructed strictly from committed DB terminal state + event cursor (Tasks 26, 109).
type CommittedCallbackPayload struct {
	TaskID         string           `json:"taskId"`
	Status         string           `json:"status"`
	TerminalReason string           `json:"terminalReason,omitempty"`
	EventCursor    int64            `json:"eventCursor"`
	Artifacts      []map[string]any `json:"artifacts"`
	PushedBranch   bool             `json:"pushedBranch"`
	AutoMerged     bool             `json:"autoMerged"`
}

// BuildCommittedCallbackPayload reads ONLY committed DB rows for a terminal task (Task 109).
func BuildCommittedCallbackPayload(ctx context.Context, db *sql.DB, taskID string) (CommittedCallbackPayload, error) {
	var status string
	var termReason sql.NullString
	var cursor int64
	if err := db.QueryRowContext(ctx, `
		SELECT status, terminal_reason, last_event_cursor
		FROM tasks WHERE id = ?`, taskID).Scan(&status, &termReason, &cursor); err != nil {
		return CommittedCallbackPayload{}, err
	}
	if status != string(contract.TaskStatusSucceeded) &&
		status != string(contract.TaskStatusFailed) &&
		status != string(contract.TaskStatusFailedStart) &&
		status != string(contract.TaskStatusFailedVerification) &&
		status != string(contract.TaskStatusCancelled) &&
		status != string(contract.TaskStatusRejected) {
		return CommittedCallbackPayload{}, fmt.Errorf("api: task %s is not terminal (%s)", taskID, status)
	}

	rows, err := db.QueryContext(ctx, `SELECT id, kind, bytes, sha256 FROM artifacts WHERE task_id = ? ORDER BY kind ASC, id ASC`, taskID)
	if err != nil {
		return CommittedCallbackPayload{}, err
	}
	defer rows.Close()

	arts := make([]map[string]any, 0)
	for rows.Next() {
		var id, kind, sha string
		var size int64
		if err := rows.Scan(&id, &kind, &size, &sha); err != nil {
			return CommittedCallbackPayload{}, err
		}
		arts = append(arts, map[string]any{"id": id, "kind": kind, "bytes": size, "sha256": sha})
	}

	return CommittedCallbackPayload{
		TaskID:         taskID,
		Status:         status,
		TerminalReason: termReason.String,
		EventCursor:    cursor,
		Artifacts:      arts,
		PushedBranch:   false,
		AutoMerged:     false,
	}, nil
}

// DeliverCallback enforces project allowlist, signs payload with HMAC-SHA256 + timestamp,
// and performs bounded retry on 5xx without blocking terminal transactions (Tasks 26, 108).
func DeliverCallback(ctx context.Context, client *http.Client, allowedURLs map[string]string, secret, callbackURL string, payload CommittedCallbackPayload, maxAttempts int) (int, error) {
	if _, allowed := allowedURLs[callbackURL]; !allowed {
		return 0, ErrCallbackNotAllowed
	}
	if _, err := url.ParseRequestURI(callbackURL); err != nil {
		return 0, ErrCallbackNotAllowed
	}
	if client == nil {
		client = &http.Client{Timeout: 3 * time.Second}
	}
	if maxAttempts <= 0 {
		maxAttempts = 3
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return 0, err
	}

	var lastErr error
	attempts := 0
	for attempts < maxAttempts {
		attempts++
		ts := strconv.FormatInt(time.Now().UTC().Unix(), 10)
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write([]byte(ts + "."))
		mac.Write(body)
		sig := "sha256=" + hex.EncodeToString(mac.Sum(nil))

		req, err := http.NewRequestWithContext(ctx, http.MethodPost, callbackURL, bytes.NewReader(body))
		if err != nil {
			return attempts, err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Omo-Timestamp", ts)
		req.Header.Set("X-Omo-Signature", sig)

		resp, err := client.Do(req)
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode >= 200 && resp.StatusCode < 300 {
				return attempts, nil
			}
			lastErr = fmt.Errorf("callback status %d", resp.StatusCode)
		} else {
			lastErr = err
		}
		if attempts < maxAttempts {
			time.Sleep(10 * time.Millisecond * time.Duration(attempts))
		}
	}
	return attempts, lastErr
}
