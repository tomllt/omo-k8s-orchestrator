package api_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/api"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/contract"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/events"
)

// Task 22: only validated v3 template specs (varSchema, tools, limits) can be bound; binding writes 3-tuple.
func TestTemplateV3Validation(t *testing.T) {
	badSpec := []byte(`{"schemaVersion":3,"limits":{"runBudgetSec":300}}`)
	if err := api.ValidateTemplateV3Spec(badSpec); !errors.Is(err, api.ErrInvalidTemplateV3) {
		t.Fatalf("an invalid v3 spec must not be bindable, got err=%v", err)
	}
	goodSpec := []byte(`{"schemaVersion":3,"varSchema":{"type":"object"},"tools":["read_file","bash"],"limits":{"runBudgetSec":300}}`)
	if err := api.ValidateTemplateV3Spec(goodSpec); err != nil {
		t.Fatalf("valid v3 spec rejected: %v", err)
	}

	db, srv := newTestPlatform(t)
	seedUser(t, db, "u22", "u22@example.test")
	seedProjectWithMember(t, db, "prj_22", "active", 2, "u22", "submitter")
	seedValidatedTemplate(t, db, "prj_22", "bugfix", "tpl_v3", "3.0.0", "hash_v3", 600)

	rr := doJSON(t, srv, http.MethodPost, "/api/v1/projects/prj_22/tasks", api.Caller{UserID: "u22"}, map[string]string{"Idempotency-Key": "k-22"}, map[string]any{
		"repoUrl": "https://git.example.test/repo.git", "category": "bugfix", "description": "bind v3",
	})
	if rr.Code != http.StatusAccepted {
		t.Fatalf("submit failed: %d %s", rr.Code, rr.Body.String())
	}
	var tid, tver, thash string
	_ = db.Handle.QueryRow(`SELECT template_id, template_version, template_hash FROM tasks LIMIT 1`).Scan(&tid, &tver, &thash)
	if tid != "tpl_v3" || tver != "3.0.0" || thash != "hash_v3" {
		t.Fatalf("pinned triple mismatch: %q %q %q", tid, tver, thash)
	}
}

// Task 100: updating project template mapping does not drift an already in-flight task's pinned template.
func TestPinnedTemplateDoesNotDrift(t *testing.T) {
	db, srv := newTestPlatform(t)
	seedUser(t, db, "u100", "u100@example.test")
	seedProjectWithMember(t, db, "prj_100", "active", 2, "u100", "owner")
	seedValidatedTemplate(t, db, "prj_100", "bugfix", "tpl_100", "1.0.0", "hash_v1", 600)

	rr1 := doJSON(t, srv, http.MethodPost, "/api/v1/projects/prj_100/tasks", api.Caller{UserID: "u100"}, map[string]string{"Idempotency-Key": "k-100-1"}, map[string]any{
		"repoUrl": "https://git.example.test/repo.git", "category": "bugfix", "description": "in-flight",
	})
	if rr1.Code != http.StatusAccepted {
		t.Fatalf("submit 1 failed: %d %s", rr1.Code, rr1.Body.String())
	}
	var t1 struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(rr1.Body.Bytes(), &t1)

	// Publish v2 template and remap project category.
	seedValidatedTemplate(t, db, "", "", "tpl_100", "2.0.0", "hash_v2", 600)
	rrMap := doJSON(t, srv, http.MethodPost, "/api/v1/projects/prj_100/templates", api.Caller{UserID: "u100"}, nil, map[string]any{
		"category": "bugfix", "templateId": "tpl_100", "templateVersion": "2.0.0",
	})
	if rrMap.Code != http.StatusOK {
		t.Fatalf("remap failed: %d %s", rrMap.Code, rrMap.Body.String())
	}

	// Submit new task -> gets v2.
	rr2 := doJSON(t, srv, http.MethodPost, "/api/v1/projects/prj_100/tasks", api.Caller{UserID: "u100"}, map[string]string{"Idempotency-Key": "k-100-2"}, map[string]any{
		"repoUrl": "https://git.example.test/repo.git", "category": "bugfix", "description": "new-task",
	})
	if rr2.Code != http.StatusAccepted {
		t.Fatalf("submit 2 failed: %d %s", rr2.Code, rr2.Body.String())
	}
	var t2 struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(rr2.Body.Bytes(), &t2)

	var v1, h1, v2, h2 string
	_ = db.Handle.QueryRow(`SELECT template_version, template_hash FROM tasks WHERE id = ?`, t1.ID).Scan(&v1, &h1)
	_ = db.Handle.QueryRow(`SELECT template_version, template_hash FROM tasks WHERE id = ?`, t2.ID).Scan(&v2, &h2)
	if v1 != "1.0.0" || h1 != "hash_v1" {
		t.Fatalf("an in-flight task must keep its pinned template version: got %s/%s", v1, h1)
	}
	if v2 != "2.0.0" || h2 != "hash_v2" {
		t.Fatalf("new task should use v2: got %s/%s", v2, h2)
	}
}

// Task 25: GET /api/v1/tasks/{taskId}/artifacts returns only that task's index and never private URIs/links.
func TestArtifactIndexIsTaskScoped(t *testing.T) {
	db, srv := newTestPlatform(t)
	seedUser(t, db, "u25", "u25@example.test")
	seedProjectWithMember(t, db, "prj_25", "active", 2, "u25", "viewer")
	_, _ = db.Handle.Exec(`INSERT INTO tasks (id, project_id, status, template_id, template_version, template_hash) VALUES ('tsk_25a', 'prj_25', 'succeeded', 't', '1', 'h')`)
	_, _ = db.Handle.Exec(`INSERT INTO tasks (id, project_id, status, template_id, template_version, template_hash) VALUES ('tsk_25b', 'prj_25', 'succeeded', 't', '1', 'h')`)
	_, _ = db.Handle.Exec(`INSERT INTO artifacts (id, task_id, attempt_id, kind, uri, sha256, bytes) VALUES ('art_a', 'tsk_25a', 'att_a', 'patch', 's3://priv/a', 'sha_a', 12)`)
	_, _ = db.Handle.Exec(`INSERT INTO artifacts (id, task_id, attempt_id, kind, uri, sha256, bytes) VALUES ('art_b', 'tsk_25b', 'att_b', 'patch', 's3://priv/b', 'sha_b', 34)`)

	rr := doJSON(t, srv, http.MethodGet, "/api/v1/tasks/tsk_25a/artifacts", api.Caller{UserID: "u25"}, nil, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("list artifacts got %d: %s", rr.Code, rr.Body.String())
	}
	body := rr.Body.String()
	if strings.Contains(body, "art_b") {
		t.Fatalf("task A index must not contain an artifact from task B in the same project: %s", body)
	}
	if strings.Contains(body, "s3://") || strings.Contains(body, "https://") {
		t.Fatalf("artifact list must not expose private URI or signed link: %s", body)
	}
	if !strings.Contains(body, "art_a") || !strings.Contains(body, "sha_a") {
		t.Fatalf("expected art_a metadata in %s", body)
	}
}

// Task 105: verified upload creates exactly 1 index row and 1 artifact_ready event with matching SHA-256.
func TestArtifactRegisterAfterVerifiedUpload(t *testing.T) {
	db, _ := newTestPlatform(t)
	_, _ = db.Handle.Exec(`INSERT INTO projects (id, name, org, trust_domain) VALUES ('prj_105', 'P105', 'org', 'example.test')`)
	_, _ = db.Handle.Exec(`INSERT INTO tasks (id, project_id, status, template_id, template_version, template_hash) VALUES ('tsk_105', 'prj_105', 'running', 't', '1', 'h')`)
	_, _ = db.Handle.Exec(`INSERT INTO attempts (id, task_id, fence, status) VALUES ('att_105', 'tsk_105', 1, 'active')`)

	content := []byte("diff --git a/a.txt b/a.txt\n+hello\n")
	sum := sha256.Sum256(content)
	wantSHA := hex.EncodeToString(sum[:])

	objStore := api.NewMemoryObjectStore()
	meta, err := api.RegisterVerifiedArtifact(context.Background(), db.Handle, events.NewBroker(), objStore, api.ArtifactUploadInput{
		ArtifactID:     "art_105",
		TaskID:         "tsk_105",
		AttemptID:      "att_105",
		Kind:           "patch",
		Content:        content,
		ExpectedSHA256: wantSHA,
		ExpectedBytes:  int64(len(content)),
	})
	if err != nil {
		t.Fatalf("register artifact: %v", err)
	}
	if meta.SHA256 != wantSHA {
		t.Fatalf("sha mismatch: %s vs %s", meta.SHA256, wantSHA)
	}
	var idxCount, evCount int
	_ = db.Handle.QueryRow(`SELECT COUNT(*) FROM artifacts WHERE task_id = 'tsk_105'`).Scan(&idxCount)
	_ = db.Handle.QueryRow(`SELECT COUNT(*) FROM task_events WHERE task_id = 'tsk_105' AND type = 'artifact_ready'`).Scan(&evCount)
	if idxCount != 1 || evCount != 1 {
		t.Fatalf("a verified upload must leave exactly one index row and one artifact_ready event: idx=%d ev=%d", idxCount, evCount)
	}
}

// Task 182: digest mismatch blocks registration and emits no artifact_ready event.
func TestArtifactDigestMismatchBlocksRegistration(t *testing.T) {
	db, _ := newTestPlatform(t)
	_, _ = db.Handle.Exec(`INSERT INTO projects (id, name, org, trust_domain) VALUES ('prj_182', 'P182', 'org', 'example.test')`)
	_, _ = db.Handle.Exec(`INSERT INTO tasks (id, project_id, status, template_id, template_version, template_hash) VALUES ('tsk_182', 'prj_182', 'running', 't', '1', 'h')`)
	_, _ = db.Handle.Exec(`INSERT INTO attempts (id, task_id, fence, status) VALUES ('att_182', 'tsk_182', 1, 'active')`)

	objStore := api.NewMemoryObjectStore()
	_, err := api.RegisterVerifiedArtifact(context.Background(), db.Handle, events.NewBroker(), objStore, api.ArtifactUploadInput{
		ArtifactID:     "art_182",
		TaskID:         "tsk_182",
		AttemptID:      "att_182",
		Kind:           "patch",
		Content:        []byte("real content"),
		ExpectedSHA256: "0000000000000000000000000000000000000000000000000000000000000000",
		ExpectedBytes:  12,
	})
	if !errors.Is(err, api.ErrArtifactDigestCheck) {
		t.Fatalf("expected ErrArtifactDigestCheck, got %v", err)
	}
	var idxCount, evCount int
	_ = db.Handle.QueryRow(`SELECT COUNT(*) FROM artifacts WHERE task_id = 'tsk_182'`).Scan(&idxCount)
	_ = db.Handle.QueryRow(`SELECT COUNT(*) FROM task_events WHERE task_id = 'tsk_182'`).Scan(&evCount)
	if idxCount != 0 || evCount != 0 {
		t.Fatalf("a digest mismatch must leave no registration row and no artifact_ready event: idx=%d ev=%d", idxCount, evCount)
	}
}

type artifactPutSpy struct {
	api.ObjectStore
	putCalls int
}

func (s *artifactPutSpy) PutObject(context.Context, string, []byte, string) (api.ObjectMeta, error) {
	s.putCalls++
	return api.ObjectMeta{}, errors.New("unexpected artifact store call")
}

func TestArtifactRegistrationRejectsInvalidKeySegments(t *testing.T) {
	for _, tc := range []struct {
		name, taskID, attemptID, kind string
	}{
		{"task-dot-segment", "task/..", "att_1", "patch"},
		{"task-slash", "task/other", "att_1", "patch"},
		{"attempt-slash", "tsk_1", "att/sub", "patch"},
		{"kind-slash", "tsk_1", "att_1", "patch/sub"},
		{"empty-task", "", "att_1", "patch"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &artifactPutSpy{}
			_, err := api.RegisterVerifiedArtifact(context.Background(), nil, nil, store, api.ArtifactUploadInput{
				TaskID: tc.taskID, AttemptID: tc.attemptID, Kind: tc.kind,
			})
			var invalid interface{ ErrorCode() contract.ErrorCode }
			if !errors.As(err, &invalid) || invalid.ErrorCode() != contract.CodeInvalidRequest {
				t.Errorf("want invalid_request, got %v", err)
			}
			if store.putCalls != 0 {
				t.Errorf("want zero PutObject calls, got %d", store.putCalls)
			}
		})
	}
}

// Task 183: duplicate (taskId, attemptId, kind) registration returns ErrArtifactDuplicate without second event.
func TestArtifactDuplicateRegistrationConflicts(t *testing.T) {
	db, _ := newTestPlatform(t)
	_, _ = db.Handle.Exec(`INSERT INTO projects (id, name, org, trust_domain) VALUES ('prj_183', 'P183', 'org', 'example.test')`)
	_, _ = db.Handle.Exec(`INSERT INTO tasks (id, project_id, status, template_id, template_version, template_hash) VALUES ('tsk_183', 'prj_183', 'running', 't', '1', 'h')`)
	_, _ = db.Handle.Exec(`INSERT INTO attempts (id, task_id, fence, status) VALUES ('att_183', 'tsk_183', 1, 'active')`)

	content := []byte("patch-v1")
	sum := sha256.Sum256(content)
	sha := hex.EncodeToString(sum[:])
	objStore := api.NewMemoryObjectStore()

	in := api.ArtifactUploadInput{
		ArtifactID: "art_183_1", TaskID: "tsk_183", AttemptID: "att_183", Kind: "patch",
		Content: content, ExpectedSHA256: sha, ExpectedBytes: int64(len(content)),
	}
	if _, err := api.RegisterVerifiedArtifact(context.Background(), db.Handle, events.NewBroker(), objStore, in); err != nil {
		t.Fatalf("first register: %v", err)
	}
	in.ArtifactID = "art_183_2"
	if _, err := api.RegisterVerifiedArtifact(context.Background(), db.Handle, events.NewBroker(), objStore, in); !errors.Is(err, api.ErrArtifactDuplicate) {
		t.Fatalf("a second registration for the same task attempt and kind must conflict, got %v", err)
	}
	var evCount int
	_ = db.Handle.QueryRow(`SELECT COUNT(*) FROM task_events WHERE task_id = 'tsk_183' AND type = 'artifact_ready'`).Scan(&evCount)
	if evCount != 1 {
		t.Fatalf("expected 1 artifact_ready event, got %d", evCount)
	}
}

func TestArtifactRegistrationDoesNotClassifyOtherInsertErrorsAsDuplicate(t *testing.T) {
	db, _ := newTestPlatform(t)
	if _, err := db.Handle.Exec(`
		CREATE TRIGGER reject_artifact_insert BEFORE INSERT ON artifacts
		BEGIN
			SELECT RAISE(ABORT, 'artifact storage must use a unique location');
		END`); err != nil {
		t.Fatal(err)
	}
	_, err := api.RegisterVerifiedArtifact(context.Background(), db.Handle, nil, api.NewMemoryObjectStore(), api.ArtifactUploadInput{
		TaskID: "tsk_m8", AttemptID: "att_m8", Kind: "patch", Content: []byte("patch"),
	})
	var driverErr interface{ Code() int }
	if errors.Is(err, api.ErrArtifactDuplicate) || !errors.As(err, &driverErr) {
		t.Fatalf("want original non-unique database error, got %v", err)
	}
}

// Task 106: report v1 schema requires summary, filesChanged, checks, risks, nextSteps.
func TestReportSchemaV1(t *testing.T) {
	missingChecks := []byte(`{"summary":"done","filesChanged":["a.go"],"risks":[],"nextSteps":[]}`)
	if err := api.ValidateReportV1(missingChecks); !errors.Is(err, api.ErrInvalidReportV1) {
		t.Fatalf("a report missing checks must be rejected, got %v", err)
	}
	valid := []byte(`{"summary":"fixed bug","filesChanged":["a.go"],"checks":[{"name":"go test","ok":true}],"risks":[],"nextSteps":["merge"]}`)
	if err := api.ValidateReportV1(valid); err != nil {
		t.Fatalf("valid v1 report rejected: %v", err)
	}
}

// Task 107: GET /api/v1/artifacts/{id}/download issues scoped expiring presigned URL; non-member 403, unknown 404, expired 410.
func TestArtifactDownloadIssuesScopedExpiringLink(t *testing.T) {
	db, _ := newTestPlatform(t)
	objStore := api.NewMemoryObjectStore()
	srv := api.NewServer(db.Handle, events.NewBroker(), api.ServerOptions{
		ObjectStore:      objStore,
		PresignTTL:       300 * time.Second,
		ExpiredArtifacts: map[string]bool{"art_exp": true},
	})
	seedUser(t, db, "u107_mem", "mem@example.test")
	seedUser(t, db, "u107_out", "out@example.test")
	seedProjectWithMember(t, db, "prj_107", "active", 2, "u107_mem", "viewer")
	_, _ = db.Handle.Exec(`INSERT INTO tasks (id, project_id, status, template_id, template_version, template_hash) VALUES ('tsk_107', 'prj_107', 'succeeded', 't', '1', 'h')`)
	_, _ = db.Handle.Exec(`INSERT INTO attempts (id, task_id, fence, status) VALUES ('att_107', 'tsk_107', 1, 'completed')`)

	content := []byte("patch-bytes-107")
	sum := sha256.Sum256(content)
	sha := hex.EncodeToString(sum[:])
	_, _ = api.RegisterVerifiedArtifact(context.Background(), db.Handle, nil, objStore, api.ArtifactUploadInput{
		ArtifactID: "art_107", TaskID: "tsk_107", AttemptID: "att_107", Kind: "patch",
		Content: content, ExpectedSHA256: sha, ExpectedBytes: int64(len(content)),
	})
	_, _ = db.Handle.Exec(`INSERT INTO artifacts (id, task_id, attempt_id, kind, uri, sha256, bytes) VALUES ('art_exp', 'tsk_107', 'att_107', 'report', 'tsk_107/att_107/report', 'sha', 5)`)

	// Non-member -> 403 without URL.
	rrOut := doJSON(t, srv, http.MethodGet, "/api/v1/artifacts/art_107/download", api.Caller{UserID: "u107_out"}, nil, nil)
	if rrOut.Code != http.StatusForbidden || strings.Contains(rrOut.Body.String(), "https://") {
		t.Fatalf("non-member got %d body=%s", rrOut.Code, rrOut.Body.String())
	}
	// Unknown ID -> 404.
	rrMissing := doJSON(t, srv, http.MethodGet, "/api/v1/artifacts/art_unknown/download", api.Caller{UserID: "u107_mem"}, nil, nil)
	if rrMissing.Code != http.StatusNotFound {
		t.Fatalf("unknown ID got %d, want 404", rrMissing.Code)
	}
	// Expired -> 410.
	rrExp := doJSON(t, srv, http.MethodGet, "/api/v1/artifacts/art_exp/download", api.Caller{UserID: "u107_mem"}, nil, nil)
	if rrExp.Code != http.StatusGone {
		t.Fatalf("expired artifact got %d, want 410", rrExp.Code)
	}
	// Authorized member -> 200 with expiring private URL, no artifact bytes.
	rrOK := doJSON(t, srv, http.MethodGet, "/api/v1/artifacts/art_107/download", api.Caller{UserID: "u107_mem"}, nil, nil)
	if rrOK.Code != http.StatusOK {
		t.Fatalf("authorized download got %d: %s", rrOK.Code, rrOK.Body.String())
	}
	var out struct {
		URL       string `json:"url"`
		ExpiresAt string `json:"expiresAt"`
	}
	_ = json.Unmarshal(rrOK.Body.Bytes(), &out)
	if !strings.HasPrefix(out.URL, "https://") || out.ExpiresAt == "" || strings.Contains(rrOK.Body.String(), "patch-bytes-107") {
		t.Fatalf("authorized response must contain an expiring private URL rather than artifact bytes: %s", rrOK.Body.String())
	}
}

// Task 184: HEAD size/digest mismatch withholds link, zero signer calls, returns 404 not_found, audits once.
func TestArtifactDownloadRefusesMismatchedObject(t *testing.T) {
	db, _ := newTestPlatform(t)
	objStore := api.NewMemoryObjectStore()
	srv := api.NewServer(db.Handle, events.NewBroker(), api.ServerOptions{ObjectStore: objStore})
	seedUser(t, db, "u184", "u184@example.test")
	seedProjectWithMember(t, db, "prj_184", "active", 2, "u184", "viewer")
	_, _ = db.Handle.Exec(`INSERT INTO tasks (id, project_id, status, template_id, template_version, template_hash) VALUES ('tsk_184', 'prj_184', 'succeeded', 't', '1', 'h')`)
	_, _ = db.Handle.Exec(`INSERT INTO attempts (id, task_id, fence, status) VALUES ('att_184', 'tsk_184', 1, 'completed')`)

	content := []byte("original")
	sum := sha256.Sum256(content)
	sha := hex.EncodeToString(sum[:])
	_, _ = api.RegisterVerifiedArtifact(context.Background(), db.Handle, nil, objStore, api.ArtifactUploadInput{
		ArtifactID: "art_184", TaskID: "tsk_184", AttemptID: "att_184", Kind: "patch",
		Content: content, ExpectedSHA256: sha, ExpectedBytes: int64(len(content)),
	})

	// Corrupt stored SHA-256 in object storage.
	objStore.CorruptMetadata("tsk_184/att_184/patch", -1, "tampered_sha256")

	rr := doJSON(t, srv, http.MethodGet, "/api/v1/artifacts/art_184/download", api.Caller{UserID: "u184"}, nil, nil)
	if rr.Code != http.StatusNotFound {
		t.Fatalf("a stored size or digest mismatch must return 404 not_found, got %d: %s", rr.Code, rr.Body.String())
	}
	if objStore.SignCalls != 0 {
		t.Fatalf("signer must not be called on mismatch; SignCalls=%d", objStore.SignCalls)
	}
	var auditCount int
	var detail string
	_ = db.Handle.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE task_id = 'tsk_184' AND action = 'artifact_integrity_mismatch'`).Scan(&auditCount)
	_ = db.Handle.QueryRow(`SELECT detail FROM audit_log WHERE task_id = 'tsk_184' AND action = 'artifact_integrity_mismatch' LIMIT 1`).Scan(&detail)
	if auditCount != 1 || !strings.Contains(detail, "sha256") {
		t.Fatalf("expected 1 mismatch audit citing sha256, count=%d detail=%s", auditCount, detail)
	}
}

// Task 185: presigned TTL is clamped to min(configured, 900s).
func TestArtifactDownloadCapsTtlAt900Seconds(t *testing.T) {
	db, _ := newTestPlatform(t)
	objStore := api.NewMemoryObjectStore()
	srv := api.NewServer(db.Handle, events.NewBroker(), api.ServerOptions{
		ObjectStore: objStore,
		PresignTTL:  3600 * time.Second, // exceeds 900s cap
	})
	seedUser(t, db, "u185", "u185@example.test")
	seedProjectWithMember(t, db, "prj_185", "active", 2, "u185", "viewer")
	_, _ = db.Handle.Exec(`INSERT INTO tasks (id, project_id, status, template_id, template_version, template_hash) VALUES ('tsk_185', 'prj_185', 'succeeded', 't', '1', 'h')`)
	_, _ = db.Handle.Exec(`INSERT INTO attempts (id, task_id, fence, status) VALUES ('att_185', 'tsk_185', 1, 'completed')`)

	content := []byte("ttl-test")
	sum := sha256.Sum256(content)
	sha := hex.EncodeToString(sum[:])
	_, _ = api.RegisterVerifiedArtifact(context.Background(), db.Handle, nil, objStore, api.ArtifactUploadInput{
		ArtifactID: "art_185", TaskID: "tsk_185", AttemptID: "att_185", Kind: "patch",
		Content: content, ExpectedSHA256: sha, ExpectedBytes: int64(len(content)),
	})

	before := time.Now().UTC()
	rr := doJSON(t, srv, http.MethodGet, "/api/v1/artifacts/art_185/download", api.Caller{UserID: "u185"}, nil, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("download got %d: %s", rr.Code, rr.Body.String())
	}
	var out struct {
		URL       string `json:"url"`
		ExpiresAt string `json:"expiresAt"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &out)
	exp, err := time.Parse(time.RFC3339, out.ExpiresAt)
	if err != nil {
		t.Fatalf("parse expiresAt: %v", err)
	}
	if exp.Sub(before) > 901*time.Second || !strings.Contains(out.URL, "X-Amz-Expires=900") {
		t.Fatalf("the issued expiry must be clamped to at most 900 seconds: delta=%v url=%s", exp.Sub(before), out.URL)
	}
}

// Task 26: delivery never pushes/merges and fires terminal webhook once with committed summary.
func TestDeliveryDoesNotMergeOrPush(t *testing.T) {
	db, _ := newTestPlatform(t)
	_, _ = db.Handle.Exec(`INSERT INTO projects (id, name, org, trust_domain) VALUES ('prj_26', 'P26', 'org', 'example.test')`)
	_, _ = db.Handle.Exec(`INSERT INTO tasks (id, project_id, status, last_event_cursor, template_id, template_version, template_hash) VALUES ('tsk_26', 'prj_26', 'succeeded', 7, 't', '1', 'h')`)
	_, _ = db.Handle.Exec(`INSERT INTO artifacts (id, task_id, attempt_id, kind, uri, sha256, bytes) VALUES ('art_26', 'tsk_26', 'att_26', 'patch', 'tsk_26/att_26/patch', 'sha26', 99)`)

	payload, err := api.BuildCommittedCallbackPayload(context.Background(), db.Handle, "tsk_26")
	if err != nil {
		t.Fatalf("build payload: %v", err)
	}
	if payload.PushedBranch || payload.AutoMerged {
		t.Fatal("delivery must not push or merge")
	}
	if payload.TaskID != "tsk_26" || payload.Status != "succeeded" || payload.EventCursor != 7 || len(payload.Artifacts) != 1 {
		t.Fatalf("unexpected delivery payload: %+v", payload)
	}
}

// Task 108: non-allowlisted callback host is never called; allowlisted host receives HMAC signature + timestamp with bounded retry.
func TestCallbackAllowlistAndSigning(t *testing.T) {
	var hits atomic.Int32
	var gotSig, gotTS string
	var gotBody []byte

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := hits.Add(1)
		gotSig = r.Header.Get("X-Omo-Signature")
		gotTS = r.Header.Get("X-Omo-Timestamp")
		gotBody, _ = io.ReadAll(r.Body)
		if n == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	payload := api.CommittedCallbackPayload{TaskID: "tsk_108", Status: "succeeded", EventCursor: 3}

	// Non-allowlisted URL -> rejected with zero calls.
	if _, err := api.DeliverCallback(context.Background(), srv.Client(), map[string]string{"https://other.example/hook": "cb1"}, "sec", srv.URL, payload, 2); !errors.Is(err, api.ErrCallbackNotAllowed) {
		t.Fatalf("a non-allowlisted callback host must not be called, got err=%v", err)
	}
	if hits.Load() != 0 {
		t.Fatalf("non-allowlisted host was called %d times", hits.Load())
	}

	// Allowlisted URL -> retries once on 503, succeeds on 2nd attempt with valid HMAC signature.
	attempts, err := api.DeliverCallback(context.Background(), srv.Client(), map[string]string{srv.URL: "cb1"}, "sec-108", srv.URL, payload, 3)
	if err != nil || attempts != 2 {
		t.Fatalf("expected success on attempt 2, got attempts=%d err=%v", attempts, err)
	}
	mac := hmac.New(sha256.New, []byte("sec-108"))
	mac.Write([]byte(gotTS + "."))
	mac.Write(gotBody)
	wantSig := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	if gotSig != wantSig {
		t.Fatalf("HMAC signature mismatch: got %s want %s", gotSig, wantSig)
	}
}

// Task 109: callback payload is built solely from committed DB terminal state; replay produces identical payload.
func TestCallbackPayloadFromCommittedState(t *testing.T) {
	db, _ := newTestPlatform(t)
	_, _ = db.Handle.Exec(`INSERT INTO projects (id, name, org, trust_domain) VALUES ('prj_109', 'P109', 'org', 'example.test')`)
	_, _ = db.Handle.Exec(`INSERT INTO tasks (id, project_id, status, terminal_reason, last_event_cursor, template_id, template_version, template_hash) VALUES ('tsk_109', 'prj_109', 'failed', 'aborted', 12, 't', '1', 'h')`)

	p1, err := api.BuildCommittedCallbackPayload(context.Background(), db.Handle, "tsk_109")
	if err != nil {
		t.Fatalf("build payload 1: %v", err)
	}
	p2, err := api.BuildCommittedCallbackPayload(context.Background(), db.Handle, "tsk_109")
	if err != nil {
		t.Fatalf("build payload 2: %v", err)
	}
	b1, _ := json.Marshal(p1)
	b2, _ := json.Marshal(p2)
	if string(b1) != string(b2) || p1.Status != "failed" || p1.TerminalReason != "aborted" || p1.EventCursor != 12 {
		t.Fatalf("the callback payload must come from the committed terminal row: p1=%s p2=%s", b1, b2)
	}
}
