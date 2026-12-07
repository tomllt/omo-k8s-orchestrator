package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/api"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/contract"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/events"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/testdb"
)

func newTestPlatform(t *testing.T) (*testdb.DB, *api.Server) {
	t.Helper()
	db := testdb.NewIsolated(t)
	migPath := filepath.Join("..", "..", "..", "db", "migrations", "sqlite", "0001_init.sql")
	if err := db.ApplyMigrationsFile(migPath); err != nil {
		t.Fatalf("apply migration: %v", err)
	}
	srv := api.NewServer(db.Handle, events.NewBroker(), api.ServerOptions{
		MaxActiveProjects: 2,
		CredentialCipher:  newTestCredentialCipher(t),
		BaseCommitResolver: func(_ context.Context, _ string, _ string, ref string) (string, error) {
			if ref == "bad-commit" {
				return "", api.ErrInvalidBaseCommit
			}
			if ref == "" {
				return "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", nil
			}
			return "resolved-" + ref, nil
		},
		CallbackAllowlist: map[string]map[string]string{
			"prj_a": {"https://hooks.example.test/done": "cb_target_1"},
		},
	})
	return db, srv
}

func seedUser(t *testing.T, db *testdb.DB, id, email string) {
	t.Helper()
	if _, err := db.Handle.Exec(
		`INSERT INTO users (id, email, password_hash) VALUES (?, ?, 'argon2id$stub')`,
		id, email,
	); err != nil {
		t.Fatalf("seed user %s: %v", id, err)
	}
}

func seedProjectWithMember(t *testing.T, db *testdb.DB, projID, status string, maxConc int, userID, role string) {
	t.Helper()
	if _, err := db.Handle.Exec(
		`INSERT INTO projects (id, name, org, trust_domain, status, max_concurrency) VALUES (?, ?, 'org', 'example.test', ?, ?)`,
		projID, projID, status, maxConc,
	); err != nil {
		t.Fatalf("seed project %s: %v", projID, err)
	}
	if _, err := db.Handle.Exec(
		`INSERT INTO project_repos (project_id, repo_url, default_branch, allowed) VALUES (?, 'https://git.example.test/repo.git', 'main', true)`,
		projID,
	); err != nil {
		t.Fatalf("seed repo %s: %v", projID, err)
	}
	if userID != "" {
		if _, err := db.Handle.Exec(
			`INSERT INTO project_members (project_id, user_id, role, granted_by) VALUES (?, ?, ?, ?)`,
			projID, userID, role, userID,
		); err != nil {
			t.Fatalf("seed member: %v", err)
		}
	}
}

func seedValidatedTemplate(t *testing.T, db *testdb.DB, projID, category, tplID, version, hash string, maxBudget int) {
	t.Helper()
	spec, _ := json.Marshal(map[string]any{
		"schemaVersion": 3,
		"validated":     true,
		"limits": map[string]any{
			"runBudgetSec":  maxBudget,
			"cpuMillicores": 2000,
			"memoryMiB":     2048,
		},
		"tools": []string{"read", "edit", "bash"},
	})
	if _, err := db.Handle.Exec(
		`INSERT OR REPLACE INTO templates (id, version, spec, content_hash) VALUES (?, ?, ?, ?)`,
		tplID, version, string(spec), hash,
	); err != nil {
		t.Fatalf("seed template: %v", err)
	}
	if projID != "" && category != "" {
		if _, err := db.Handle.Exec(
			`INSERT OR REPLACE INTO project_template_map (project_id, category, template_id, template_version) VALUES (?, ?, ?, ?)`,
			projID, category, tplID, version,
		); err != nil {
			t.Fatalf("seed template map: %v", err)
		}
	}
}

func doJSON(t *testing.T, srv http.Handler, method, path string, caller api.Caller, headers map[string]string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatalf("encode body: %v", err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	req = req.WithContext(api.WithCaller(req.Context(), caller))
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rr := httptest.NewRecorder()
	srv.ServeHTTP(rr, req)
	return rr
}

// Task 8: GET /api/v1/projects returns only caller-visible projects with running count & quota.
func TestProjectList(t *testing.T) {
	db, srv := newTestPlatform(t)
	seedUser(t, db, "u1", "u1@example.test")
	seedUser(t, db, "u2", "u2@example.test")
	seedProjectWithMember(t, db, "prj_vis", "active", 3, "u1", "owner")
	seedProjectWithMember(t, db, "prj_hid", "active", 2, "u2", "owner")

	rr := doJSON(t, srv, http.MethodGet, "/api/v1/projects", api.Caller{UserID: "u1"}, nil, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rr.Code, rr.Body.String())
	}
	var resp struct {
		Projects []struct {
			ID             string `json:"id"`
			MaxConcurrency int    `json:"maxConcurrency"`
			RunningCount   int    `json:"runningCount"`
		} `json:"projects"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(resp.Projects) != 1 || resp.Projects[0].ID != "prj_vis" || resp.Projects[0].MaxConcurrency != 3 {
		t.Fatalf("the project list must only contain projects the caller can see: got %+v", resp.Projects)
	}
}

// Task 152: GET /api/v1/projects/{projectId} is member-only; non-member gets 403 with zero leaked fields.
func TestProjectDetailMemberOnly(t *testing.T) {
	db, srv := newTestPlatform(t)
	seedUser(t, db, "u1", "u1@example.test")
	seedUser(t, db, "u2", "u2@example.test")
	seedProjectWithMember(t, db, "prj_sec", "active", 2, "u1", "owner")

	rr := doJSON(t, srv, http.MethodGet, "/api/v1/projects/prj_sec", api.Caller{UserID: "u2"}, nil, nil)
	if rr.Code != http.StatusForbidden {
		t.Fatalf("non-member must not read project detail: status=%d body=%s", rr.Code, rr.Body.String())
	}
	if strings.Contains(rr.Body.String(), "prj_sec") || strings.Contains(rr.Body.String(), "maxConcurrency") {
		t.Fatalf("403 response leaked project fields: %s", rr.Body.String())
	}

	rr2 := doJSON(t, srv, http.MethodGet, "/api/v1/projects/prj_sec", api.Caller{UserID: "u1"}, nil, nil)
	if rr2.Code != http.StatusOK {
		t.Fatalf("member read status = %d, want 200", rr2.Code)
	}
}

// Task 65: POST /api/v1/projects atomically creates project, owner, and audit; unknown owner -> 422 zero rows.
func TestProjectCreateAtomic(t *testing.T) {
	db, srv := newTestPlatform(t)
	seedUser(t, db, "admin1", "admin@example.test")
	seedUser(t, db, "owner1", "owner1@example.test")

	admin := api.Caller{UserID: "admin1", IsPlatformAdmin: true}

	// Unknown initialOwnerUserId -> 422 invalid_initial_owner and zero rows.
	rr := doJSON(t, srv, http.MethodPost, "/api/v1/projects", admin, nil, map[string]any{
		"id":                 "prj_bad",
		"name":               "Bad",
		"org":                "org",
		"trustDomain":        "example.test",
		"initialOwnerUserId": "u_unknown",
	})
	if rr.Code != http.StatusUnprocessableEntity || !strings.Contains(rr.Body.String(), string(contract.CodeInvalidInitialOwner)) {
		t.Fatalf("unknown initialOwnerUserId must return 422 invalid_initial_owner, got %d %s", rr.Code, rr.Body.String())
	}
	var pCount, mCount, aCount int
	_ = db.Handle.QueryRow(`SELECT COUNT(*) FROM projects`).Scan(&pCount)
	_ = db.Handle.QueryRow(`SELECT COUNT(*) FROM project_members`).Scan(&mCount)
	_ = db.Handle.QueryRow(`SELECT COUNT(*) FROM audit_log`).Scan(&aCount)
	if pCount != 0 || mCount != 0 || aCount != 0 {
		t.Fatalf("unknown initialOwnerUserId must write no rows: projects=%d members=%d audit=%d", pCount, mCount, aCount)
	}

	// Valid owner -> 201 + project + member + audit.
	rr2 := doJSON(t, srv, http.MethodPost, "/api/v1/projects", admin, nil, map[string]any{
		"id":                 "prj_ok",
		"name":               "OK",
		"org":                "org",
		"trustDomain":        "example.test",
		"initialOwnerUserId": "owner1",
	})
	if rr2.Code != http.StatusCreated {
		t.Fatalf("create valid project status = %d, want 201; body=%s", rr2.Code, rr2.Body.String())
	}
	_ = db.Handle.QueryRow(`SELECT COUNT(*) FROM projects`).Scan(&pCount)
	_ = db.Handle.QueryRow(`SELECT COUNT(*) FROM project_members`).Scan(&mCount)
	_ = db.Handle.QueryRow(`SELECT COUNT(*) FROM audit_log`).Scan(&aCount)
	if pCount != 1 || mCount != 1 || aCount != 1 {
		t.Fatalf("expected 1 project, 1 member, 1 audit; got %d/%d/%d", pCount, mCount, aCount)
	}
}

// Task 164: Creating a third active project is rejected with 422 project_limit_reached and zero rows.
func TestProjectLimit(t *testing.T) {
	db, srv := newTestPlatform(t)
	seedUser(t, db, "admin1", "admin@example.test")
	seedUser(t, db, "owner1", "owner1@example.test")
	admin := api.Caller{UserID: "admin1", IsPlatformAdmin: true}

	for _, id := range []string{"prj_1", "prj_2"} {
		rr := doJSON(t, srv, http.MethodPost, "/api/v1/projects", admin, nil, map[string]any{
			"id": id, "name": id, "org": "org", "trustDomain": "example.test", "initialOwnerUserId": "owner1",
		})
		if rr.Code != http.StatusCreated {
			t.Fatalf("create %s status = %d, want 201", id, rr.Code)
		}
	}

	rr3 := doJSON(t, srv, http.MethodPost, "/api/v1/projects", admin, nil, map[string]any{
		"id": "prj_3", "name": "prj_3", "org": "org", "trustDomain": "example.test", "initialOwnerUserId": "owner1",
	})
	if rr3.Code != http.StatusUnprocessableEntity || !strings.Contains(rr3.Body.String(), string(contract.CodeProjectLimitReached)) {
		t.Fatalf("creating a third active project must be rejected: got %d %s", rr3.Code, rr3.Body.String())
	}
}

// Task 66: PATCH /api/v1/projects/{projectId} enforces If-Match version guard.
func TestProjectPatchIfMatch(t *testing.T) {
	db, srv := newTestPlatform(t)
	seedUser(t, db, "u1", "u1@example.test")
	seedProjectWithMember(t, db, "prj_p", "active", 2, "u1", "owner")

	// Stale If-Match -> 409 version_conflict.
	rr := doJSON(t, srv, http.MethodPatch, "/api/v1/projects/prj_p", api.Caller{UserID: "u1"}, map[string]string{"If-Match": "99"}, map[string]any{
		"maxConcurrency": 4,
	})
	if rr.Code != http.StatusConflict || !strings.Contains(rr.Body.String(), string(contract.CodeVersionConflict)) {
		t.Fatalf("stale If-Match must return version_conflict: got %d %s", rr.Code, rr.Body.String())
	}

	// Matching If-Match -> 200 and version increments to 1.
	rr2 := doJSON(t, srv, http.MethodPatch, "/api/v1/projects/prj_p", api.Caller{UserID: "u1"}, map[string]string{"If-Match": "0"}, map[string]any{
		"maxConcurrency": 4,
	})
	if rr2.Code != http.StatusOK {
		t.Fatalf("matching If-Match status = %d, want 200; body=%s", rr2.Code, rr2.Body.String())
	}
	var ver int64
	_ = db.Handle.QueryRow(`SELECT version FROM projects WHERE id = 'prj_p'`).Scan(&ver)
	if ver != 1 {
		t.Fatalf("projects.version = %d, want 1", ver)
	}
}

// Task 67: Credentials are write-only (GET -> 405; PUT response only returns updatedAt, no secret).
func TestCredentialsWriteOnly(t *testing.T) {
	db, srv := newTestPlatform(t)
	seedUser(t, db, "u1", "u1@example.test")
	seedProjectWithMember(t, db, "prj_c", "active", 2, "u1", "owner")

	rrPut := doJSON(t, srv, http.MethodPut, "/api/v1/projects/prj_c/credentials", api.Caller{UserID: "u1"}, nil, map[string]any{
		"name":      "git_pat",
		"cipherRef": "kms://secret-cipher-xyz",
	})
	if rrPut.Code != http.StatusOK {
		t.Fatalf("PUT credentials status = %d, want 200; body=%s", rrPut.Code, rrPut.Body.String())
	}
	if strings.Contains(rrPut.Body.String(), "secret-cipher-xyz") || !strings.Contains(rrPut.Body.String(), "updatedAt") {
		t.Fatalf("PUT credentials response must only include updatedAt and no secret: %s", rrPut.Body.String())
	}

	rrGet := doJSON(t, srv, http.MethodGet, "/api/v1/projects/prj_c/credentials", api.Caller{UserID: "u1"}, nil, nil)
	if rrGet.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET credentials must return 405: got %d", rrGet.Code)
	}
}

// Task 165: GET/POST /api/v1/projects/{projectId}/templates rejects unvalidated templates and is idempotent.
func TestTemplateMapping(t *testing.T) {
	db, srv := newTestPlatform(t)
	seedUser(t, db, "u1", "u1@example.test")
	seedProjectWithMember(t, db, "prj_tm", "active", 2, "u1", "owner")

	// Unvalidated template -> 422.
	_, _ = db.Handle.Exec(`INSERT INTO templates (id, version, spec, content_hash) VALUES ('tpl_unval', 'v1', '{"schemaVersion":3}', 'h0')`)
	rrBad := doJSON(t, srv, http.MethodPost, "/api/v1/projects/prj_tm/templates", api.Caller{UserID: "u1"}, nil, map[string]any{
		"category": "bugfix", "templateId": "tpl_unval", "templateVersion": "v1",
	})
	if rrBad.Code != http.StatusUnprocessableEntity {
		t.Fatalf("an unvalidated template reference must be rejected: got %d %s", rrBad.Code, rrBad.Body.String())
	}

	// Validated template -> 200 (idempotent on replay).
	seedValidatedTemplate(t, db, "", "", "tpl_ok", "v1", "h1", 600)
	for i := 0; i < 2; i++ {
		rrOK := doJSON(t, srv, http.MethodPost, "/api/v1/projects/prj_tm/templates", api.Caller{UserID: "u1"}, nil, map[string]any{
			"category": "bugfix", "templateId": "tpl_ok", "templateVersion": "v1",
		})
		if rrOK.Code != http.StatusOK {
			t.Fatalf("POST validated template mapping #%d status = %d, want 200; body=%s", i+1, rrOK.Code, rrOK.Body.String())
		}
	}
	rrList := doJSON(t, srv, http.MethodGet, "/api/v1/projects/prj_tm/templates", api.Caller{UserID: "u1"}, nil, nil)
	if rrList.Code != http.StatusOK || !strings.Contains(rrList.Body.String(), "tpl_ok") {
		t.Fatalf("GET templates failed: %d %s", rrList.Code, rrList.Body.String())
	}
}

// Task 9: Atomic task submission persists execution_input, fingerprint, submitted_by, first event, 0 attempts -> 202.
func TestSubmitCreatesDurableSnapshot(t *testing.T) {
	db, srv := newTestPlatform(t)
	seedUser(t, db, "u1", "u1@example.test")
	seedProjectWithMember(t, db, "prj_a", "active", 2, "u1", "submitter")
	seedValidatedTemplate(t, db, "prj_a", "bugfix", "tpl1", "v1", "h1", 600)

	rr := doJSON(t, srv, http.MethodPost, "/api/v1/projects/prj_a/tasks", api.Caller{UserID: "u1"}, map[string]string{"Idempotency-Key": "k-9"}, map[string]any{
		"repoUrl":      "https://git.example.test/repo.git",
		"category":     "bugfix",
		"description":  "fix panic",
		"runBudgetSec": 300,
	})
	if rr.Code != http.StatusAccepted {
		t.Fatalf("submit status = %d, want 202; body=%s", rr.Code, rr.Body.String())
	}

	var execInput, fp, subBy, qDeadline string
	if err := db.Handle.QueryRow(`SELECT execution_input, submission_fingerprint, submitted_by, queued_deadline FROM tasks LIMIT 1`).Scan(&execInput, &fp, &subBy, &qDeadline); err != nil {
		t.Fatalf("accepted submission must persist execution_input and fingerprint: %v", err)
	}
	if execInput == "" || fp == "" || subBy != "u1" || qDeadline == "" {
		t.Fatalf("incomplete snapshot: input=%q fp=%q subBy=%q deadline=%q", execInput, fp, subBy, qDeadline)
	}
	var attCount, evCount int
	_ = db.Handle.QueryRow(`SELECT COUNT(*) FROM attempts`).Scan(&attCount)
	_ = db.Handle.QueryRow(`SELECT COUNT(*) FROM task_events`).Scan(&evCount)
	if attCount != 0 || evCount != 1 {
		t.Fatalf("expected 0 attempts and 1 event, got att=%d ev=%d", attCount, evCount)
	}
}

// Task 68, 166, 167: Idempotency replay (200 + header), conflict (409), missing key (400).
func TestIdempotentReplay(t *testing.T) {
	db, srv := newTestPlatform(t)
	seedUser(t, db, "u1", "u1@example.test")
	seedProjectWithMember(t, db, "prj_a", "active", 2, "u1", "submitter")
	seedValidatedTemplate(t, db, "prj_a", "bugfix", "tpl1", "v1", "h1", 600)

	body := map[string]any{"repoUrl": "https://git.example.test/repo.git", "category": "bugfix", "description": "same"}
	rr1 := doJSON(t, srv, http.MethodPost, "/api/v1/projects/prj_a/tasks", api.Caller{UserID: "u1"}, map[string]string{"Idempotency-Key": "k-68"}, body)
	if rr1.Code != http.StatusAccepted {
		t.Fatalf("first submit = %d, want 202", rr1.Code)
	}
	rr2 := doJSON(t, srv, http.MethodPost, "/api/v1/projects/prj_a/tasks", api.Caller{UserID: "u1"}, map[string]string{"Idempotency-Key": "k-68"}, body)
	if rr2.Code != http.StatusOK || rr2.Header().Get("Idempotent-Replay") != "true" {
		t.Fatalf("a replayed key with the same fingerprint must return 200: got %d hdr=%q", rr2.Code, rr2.Header().Get("Idempotent-Replay"))
	}
	var first, replay map[string]any
	if err := json.Unmarshal(rr1.Body.Bytes(), &first); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(rr2.Body.Bytes(), &replay); err != nil {
		t.Fatal(err)
	}
	if first["queuedDeadline"] == nil || !reflect.DeepEqual(first, replay) {
		t.Fatalf("replay body = %v, want %v", replay, first)
	}
}

func TestIdempotencyConflict(t *testing.T) {
	db, srv := newTestPlatform(t)
	seedUser(t, db, "u1", "u1@example.test")
	seedProjectWithMember(t, db, "prj_a", "active", 2, "u1", "submitter")
	seedValidatedTemplate(t, db, "prj_a", "bugfix", "tpl1", "v1", "h1", 600)

	_ = doJSON(t, srv, http.MethodPost, "/api/v1/projects/prj_a/tasks", api.Caller{UserID: "u1"}, map[string]string{"Idempotency-Key": "k-166"}, map[string]any{
		"repoUrl": "https://git.example.test/repo.git", "category": "bugfix", "description": "v1",
	})
	rr := doJSON(t, srv, http.MethodPost, "/api/v1/projects/prj_a/tasks", api.Caller{UserID: "u1"}, map[string]string{"Idempotency-Key": "k-166"}, map[string]any{
		"repoUrl": "https://git.example.test/repo.git", "category": "bugfix", "description": "v2-different",
	})
	if rr.Code != http.StatusConflict || !strings.Contains(rr.Body.String(), string(contract.CodeIdempotencyConflict)) {
		t.Fatalf("a replayed key with a different fingerprint must return idempotency_conflict: got %d %s", rr.Code, rr.Body.String())
	}
}

func TestMissingIdempotencyKey(t *testing.T) {
	db, srv := newTestPlatform(t)
	seedUser(t, db, "u1", "u1@example.test")
	seedProjectWithMember(t, db, "prj_a", "active", 2, "u1", "submitter")
	rr := doJSON(t, srv, http.MethodPost, "/api/v1/projects/prj_a/tasks", api.Caller{UserID: "u1"}, nil, map[string]any{
		"repoUrl": "https://git.example.test/repo.git", "description": "no key",
	})
	if rr.Code != http.StatusBadRequest || !strings.Contains(rr.Body.String(), string(contract.CodeMissingIdempotencyKey)) {
		t.Fatalf("a submission without an idempotency key must return missing_idempotency_key: got %d %s", rr.Code, rr.Body.String())
	}
}

// Task 69 & 168: Disallowed/suspended project -> 403 + rejection audit + 0 tasks; invalid baseCommit -> 422.
func TestProjectNotAllowed403(t *testing.T) {
	db, srv := newTestPlatform(t)
	seedUser(t, db, "u1", "u1@example.test")
	seedProjectWithMember(t, db, "prj_sus", "suspended", 2, "u1", "submitter")

	rr := doJSON(t, srv, http.MethodPost, "/api/v1/projects/prj_sus/tasks", api.Caller{UserID: "u1"}, map[string]string{"Idempotency-Key": "k-69"}, map[string]any{
		"repoUrl": "https://git.example.test/repo.git", "description": "blocked",
	})
	if rr.Code != http.StatusForbidden {
		t.Fatalf("a disallowed project must write a rejection audit and no task: got %d %s", rr.Code, rr.Body.String())
	}
	var tCount, aCount int
	_ = db.Handle.QueryRow(`SELECT COUNT(*) FROM tasks`).Scan(&tCount)
	_ = db.Handle.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE outcome = 'rejected'`).Scan(&aCount)
	if tCount != 0 || aCount != 1 {
		t.Fatalf("expected 0 tasks and 1 rejection audit, got tasks=%d audit=%d", tCount, aCount)
	}
}

func TestBaseCommitResolve(t *testing.T) {
	db, srv := newTestPlatform(t)
	seedUser(t, db, "u1", "u1@example.test")
	seedProjectWithMember(t, db, "prj_a", "active", 2, "u1", "submitter")
	seedValidatedTemplate(t, db, "prj_a", "bugfix", "tpl1", "v1", "h1", 600)

	rrBad := doJSON(t, srv, http.MethodPost, "/api/v1/projects/prj_a/tasks", api.Caller{UserID: "u1"}, map[string]string{"Idempotency-Key": "k-bad"}, map[string]any{
		"repoUrl": "https://git.example.test/repo.git", "category": "bugfix", "baseCommit": "bad-commit", "description": "x",
	})
	if rrBad.Code != http.StatusUnprocessableEntity || !strings.Contains(rrBad.Body.String(), string(contract.CodeInvalidBaseCommit)) {
		t.Fatalf("an unresolvable baseCommit must be rejected: got %d %s", rrBad.Code, rrBad.Body.String())
	}

	rrOK := doJSON(t, srv, http.MethodPost, "/api/v1/projects/prj_a/tasks", api.Caller{UserID: "u1"}, map[string]string{"Idempotency-Key": "k-good"}, map[string]any{
		"repoUrl": "https://git.example.test/repo.git", "category": "bugfix", "baseCommit": "abc123", "description": "x",
	})
	if rrOK.Code != http.StatusAccepted {
		t.Fatalf("valid baseCommit status = %d, want 202", rrOK.Code)
	}
	var bc string
	_ = db.Handle.QueryRow(`SELECT base_commit FROM tasks LIMIT 1`).Scan(&bc)
	if bc != "resolved-abc123" {
		t.Fatalf("stored base_commit = %q, want resolved-abc123", bc)
	}
}

// Task 20, 155, 156: Tighten-only limits, security override rejection, callback allowlist.
func TestTightenOnly(t *testing.T) {
	db, srv := newTestPlatform(t)
	seedUser(t, db, "u1", "u1@example.test")
	seedProjectWithMember(t, db, "prj_a", "active", 2, "u1", "submitter")
	seedValidatedTemplate(t, db, "prj_a", "bugfix", "tpl1", "v1", "h1", 600)

	rr := doJSON(t, srv, http.MethodPost, "/api/v1/projects/prj_a/tasks", api.Caller{UserID: "u1"}, map[string]string{"Idempotency-Key": "k-20"}, map[string]any{
		"repoUrl": "https://git.example.test/repo.git", "category": "bugfix", "description": "wide", "runBudgetSec": 900,
	})
	if rr.Code != http.StatusUnprocessableEntity || !strings.Contains(rr.Body.String(), string(contract.CodeExceedsTemplateLimit)) {
		t.Fatalf("a widened budget must return exceeds_template_limit: got %d %s", rr.Code, rr.Body.String())
	}
}

func TestSecurityOverride(t *testing.T) {
	db, srv := newTestPlatform(t)
	seedUser(t, db, "u1", "u1@example.test")
	seedProjectWithMember(t, db, "prj_a", "active", 2, "u1", "submitter")

	rr := doJSON(t, srv, http.MethodPost, "/api/v1/projects/prj_a/tasks", api.Caller{UserID: "u1"}, map[string]string{"Idempotency-Key": "k-155"}, map[string]any{
		"repoUrl":     "https://git.example.test/repo.git",
		"description": "hack",
		"env":         map[string]string{"WORKER_API_TOKEN": "stolen"},
	})
	if rr.Code != http.StatusUnprocessableEntity || !strings.Contains(rr.Body.String(), string(contract.CodeInvalidSecurityOverride)) {
		t.Fatalf("overriding a security parameter must return invalid_security_override: got %d %s", rr.Code, rr.Body.String())
	}
}

func TestCallbackAllowlist(t *testing.T) {
	db, srv := newTestPlatform(t)
	seedUser(t, db, "u1", "u1@example.test")
	seedProjectWithMember(t, db, "prj_a", "active", 2, "u1", "submitter")
	seedValidatedTemplate(t, db, "prj_a", "bugfix", "tpl1", "v1", "h1", 600)

	rrBad := doJSON(t, srv, http.MethodPost, "/api/v1/projects/prj_a/tasks", api.Caller{UserID: "u1"}, map[string]string{"Idempotency-Key": "k-156-bad"}, map[string]any{
		"repoUrl": "https://git.example.test/repo.git", "category": "bugfix", "description": "cb", "callbackUrl": "https://evil.example/hook",
	})
	if rrBad.Code != http.StatusUnprocessableEntity {
		t.Fatalf("a callback url outside the project allowlist must be rejected: got %d %s", rrBad.Code, rrBad.Body.String())
	}

	rrOK := doJSON(t, srv, http.MethodPost, "/api/v1/projects/prj_a/tasks", api.Caller{UserID: "u1"}, map[string]string{"Idempotency-Key": "k-156-ok"}, map[string]any{
		"repoUrl": "https://git.example.test/repo.git", "category": "bugfix", "description": "cb", "callbackUrl": "https://hooks.example.test/done",
	})
	if rrOK.Code != http.StatusAccepted {
		t.Fatalf("allowed callback status = %d, want 202; body=%s", rrOK.Code, rrOK.Body.String())
	}
	var execInput string
	_ = db.Handle.QueryRow(`SELECT execution_input FROM tasks LIMIT 1`).Scan(&execInput)
	if !strings.Contains(execInput, "cb_target_1") || strings.Contains(execInput, "https://hooks.example.test/done") {
		t.Fatalf("execution_input must store callbackTargetId, not raw url: %s", execInput)
	}
}

// Task 70, 71, 169: FIFO queue position, task list filters/pagination, task detail null deadlines.
func TestQueuePositionFIFO(t *testing.T) {
	db, srv := newTestPlatform(t)
	seedUser(t, db, "u1", "u1@example.test")
	seedProjectWithMember(t, db, "prj_a", "active", 1, "u1", "owner")

	_, _ = db.Handle.Exec(`INSERT INTO tasks (id, project_id, status, queue_reason, template_id, template_version, template_hash, queued_at) VALUES
		('t1', 'prj_a', 'queued', 'project_concurrency', 'tpl1', 'v1', 'h1', '2026-12-07T01:00:01Z'),
		('t2', 'prj_a', 'queued', 'project_concurrency', 'tpl1', 'v1', 'h1', '2026-12-07T01:00:02Z'),
		('t3', 'prj_a', 'starting', NULL, 'tpl1', 'v1', 'h1', '2026-12-07T01:00:00Z')`)

	rr2 := doJSON(t, srv, http.MethodGet, "/api/v1/tasks/t2", api.Caller{UserID: "u1"}, nil, nil)
	var d2 struct {
		QueuePosition *int `json:"queuePosition"`
	}
	_ = json.Unmarshal(rr2.Body.Bytes(), &d2)
	if d2.QueuePosition == nil || *d2.QueuePosition != 2 {
		t.Fatalf("t2 queuePosition = %v, want 2", d2.QueuePosition)
	}

	rr3 := doJSON(t, srv, http.MethodGet, "/api/v1/tasks/t3", api.Caller{UserID: "u1"}, nil, nil)
	var d3 struct {
		QueuePosition *int `json:"queuePosition"`
	}
	_ = json.Unmarshal(rr3.Body.Bytes(), &d3)
	if d3.QueuePosition != nil {
		t.Fatalf("queuePosition must be null once unblocked: got %d", *d3.QueuePosition)
	}
}

func TestTaskListFilters(t *testing.T) {
	db, srv := newTestPlatform(t)
	seedUser(t, db, "u1", "u1@example.test")
	seedProjectWithMember(t, db, "prj_a", "active", 2, "u1", "owner")

	rrBad := doJSON(t, srv, http.MethodGet, "/api/v1/projects/prj_a/tasks?page=0", api.Caller{UserID: "u1"}, nil, nil)
	if rrBad.Code != http.StatusUnprocessableEntity {
		t.Fatalf("an out-of-range page must be rejected: got %d", rrBad.Code)
	}

	rrOK := doJSON(t, srv, http.MethodGet, "/api/v1/projects/prj_a/tasks?page=1&limit=10", api.Caller{UserID: "u1"}, nil, nil)
	if rrOK.Code != http.StatusOK {
		t.Fatalf("valid list status = %d, want 200", rrOK.Code)
	}
}

func TestTaskDetail(t *testing.T) {
	db, srv := newTestPlatform(t)
	seedUser(t, db, "u1", "u1@example.test")
	seedProjectWithMember(t, db, "prj_a", "active", 2, "u1", "owner")
	_, _ = db.Handle.Exec(`INSERT INTO tasks (id, project_id, status, template_id, template_version, template_hash, queued_deadline) VALUES ('t_det', 'prj_a', 'queued', 'tpl1', 'v1', 'h1', '2026-12-07T02:00:00Z')`)

	rr := doJSON(t, srv, http.MethodGet, "/api/v1/tasks/t_det", api.Caller{UserID: "u1"}, nil, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("detail status = %d, want 200; body=%s", rr.Code, rr.Body.String())
	}
	var raw map[string]any
	_ = json.Unmarshal(rr.Body.Bytes(), &raw)
	if _, ok := raw["startDeadline"]; !ok || raw["startDeadline"] != nil {
		t.Fatalf("an unset deadline must serialize as null rather than zero: got %v", raw["startDeadline"])
	}
	if _, ok := raw["runDeadline"]; !ok || raw["runDeadline"] != nil {
		t.Fatalf("runDeadline must serialize as null: got %v", raw["runDeadline"])
	}
}

// Task 72: Versioned classification PATCH re-validates against template limits.
func TestClassificationPatch(t *testing.T) {
	db, srv := newTestPlatform(t)
	seedUser(t, db, "u1", "u1@example.test")
	seedProjectWithMember(t, db, "prj_a", "active", 2, "u1", "submitter")
	seedValidatedTemplate(t, db, "prj_a", "tight", "tpl_tight", "v1", "h_tight", 100)
	seedValidatedTemplate(t, db, "prj_a", "normal", "tpl_norm", "v1", "h_norm", 600)

	// Submit without category -> needs_classification with requested runBudgetSec=300.
	rrSub := doJSON(t, srv, http.MethodPost, "/api/v1/projects/prj_a/tasks", api.Caller{UserID: "u1"}, map[string]string{"Idempotency-Key": "k-72"}, map[string]any{
		"repoUrl": "https://git.example.test/repo.git", "description": "needs cat", "runBudgetSec": 300,
	})
	if rrSub.Code != http.StatusAccepted {
		t.Fatalf("submit = %d, want 202; body=%s", rrSub.Code, rrSub.Body.String())
	}
	var created struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(rrSub.Body.Bytes(), &created)

	// Patch with category "tight" (max 100 < requested 300) -> 422 exceeds_template_limit, stays needs_classification.
	rrBad := doJSON(t, srv, http.MethodPatch, "/api/v1/tasks/"+created.ID, api.Caller{UserID: "u1"}, map[string]string{"If-Match": "0"}, map[string]any{
		"category": "tight",
	})
	if rrBad.Code != http.StatusUnprocessableEntity || !strings.Contains(rrBad.Body.String(), string(contract.CodeExceedsTemplateLimit)) {
		t.Fatalf("over-limit classification must stay needs_classification: got %d %s", rrBad.Code, rrBad.Body.String())
	}
	var st string
	_ = db.Handle.QueryRow(`SELECT status FROM tasks WHERE id = ?`, created.ID).Scan(&st)
	if st != string(contract.TaskStatusNeedsClassification) {
		t.Fatalf("status after failed patch = %s, want needs_classification", st)
	}

	// Patch with category "normal" (max 600 >= 300) -> 200, queued, template pinned.
	rrOK := doJSON(t, srv, http.MethodPatch, "/api/v1/tasks/"+created.ID, api.Caller{UserID: "u1"}, map[string]string{"If-Match": "0"}, map[string]any{
		"category": "normal",
	})
	if rrOK.Code != http.StatusOK {
		t.Fatalf("valid classification patch = %d, want 200; body=%s", rrOK.Code, rrOK.Body.String())
	}
	_ = db.Handle.QueryRow(`SELECT status FROM tasks WHERE id = ?`, created.ID).Scan(&st)
	if st != string(contract.TaskStatusQueued) {
		t.Fatalf("status after valid patch = %s, want queued", st)
	}
}
