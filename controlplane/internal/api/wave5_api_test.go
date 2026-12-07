package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/contract"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/credstore"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/events"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/testdb"
)

func setupWave5TestEnv(t *testing.T) (*testdb.DB, *Server) {
	t.Helper()
	database := testdb.NewIsolated(t)
	migPath := filepath.Join("..", "..", "..", "db", "migrations", "sqlite", "0001_init.sql")
	if err := database.ApplyMigrationsFile(migPath); err != nil {
		t.Fatalf("apply migration: %v", err)
	}
	ctx := context.Background()

	// Seed users
	users := []struct{ id, email string }{
		{"u_admin", "admin@example.com"},
		{"u_owner_a", "ownera@example.com"},
		{"u_owner_a2", "ownera2@example.com"},
		{"u_sub_a", "suba@example.com"},
		{"u_rev_a", "reva@example.com"},
		{"u_owner_b", "ownerb@example.com"},
		{"u_rev_b", "revb@example.com"},
		{"u_outsider", "outsider@example.com"},
		{"u_compliance", "compliance@example.com"},
		{"u_sre", "sre@example.com"},
	}
	for _, u := range users {
		if _, err := database.Handle.ExecContext(
			ctx,
			`INSERT INTO users (id, email, password_hash, status) VALUES (?, ?, 'hash', 'active')`,
			u.id, u.email,
		); err != nil {
			t.Fatalf("seed user %s: %v", u.id, err)
		}
	}

	// Seed two projects: proj_a and proj_b
	for _, pid := range []string{"proj_a", "proj_b"} {
		if _, err := database.Handle.ExecContext(
			ctx,
			`INSERT INTO projects (id, name, org, trust_domain, status, max_concurrency) VALUES (?, ?, 'org1', 'td1', 'active', 2)`,
			pid, "Project "+pid,
		); err != nil {
			t.Fatalf("seed project %s: %v", pid, err)
		}
		if _, err := database.Handle.ExecContext(
			ctx,
			`INSERT INTO project_repos (project_id, repo_url, default_branch, allowed) VALUES (?, ?, 'main', true)`,
			pid, "https://git.example.com/"+pid+".git",
		); err != nil {
			t.Fatalf("seed repo %s: %v", pid, err)
		}
	}

	// Seed memberships
	members := []struct{ proj, user, role string }{
		{"proj_a", "u_owner_a", "owner"},
		{"proj_a", "u_sub_a", "submitter"},
		{"proj_a", "u_rev_a", "reviewer"},
		{"proj_b", "u_owner_b", "owner"},
		{"proj_b", "u_rev_b", "reviewer"},
	}
	for _, m := range members {
		if _, err := database.Handle.ExecContext(
			ctx,
			`INSERT INTO project_members (project_id, user_id, role, granted_by) VALUES (?, ?, ?, 'u_admin')`,
			m.proj, m.user, m.role,
		); err != nil {
			t.Fatalf("seed member %v: %v", m, err)
		}
	}

	// Seed template & mapping for proj_a and proj_b
	tplSpec := `{"schemaVersion":3,"validated":true,"limits":{"maxRunBudgetSec":1800,"maxCpuMillicores":4000,"maxMemoryMb":8192}}`
	if _, err := database.Handle.ExecContext(
		ctx,
		`INSERT INTO templates (id, version, spec, content_hash) VALUES ('tpl_std', 'v1', ?, 'sha256:abc')`,
		tplSpec,
	); err != nil {
		t.Fatalf("seed template: %v", err)
	}
	for _, pid := range []string{"proj_a", "proj_b"} {
		if _, err := database.Handle.ExecContext(
			ctx,
			`INSERT INTO project_template_map (project_id, category, template_id, template_version) VALUES (?, 'bugfix', 'tpl_std', 'v1')`,
			pid,
		); err != nil {
			t.Fatalf("seed template map %s: %v", pid, err)
		}
	}

	cipher, err := credstore.New(credstore.Config{Key: base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x42}, 32))})
	if err != nil {
		t.Fatal(err)
	}
	srv := NewServer(database.Handle, events.NewBroker(), ServerOptions{
		CredentialCipher:  cipher,
		MaxActiveProjects: 5,
		DefaultQueueTTL:   30 * time.Minute,
		PlatformSettings: PlatformSettingsSummary{
			ClusterName:             "omo-prod-east",
			IsolationTier:           "gvisor-hardened",
			DefaultQueueTTLSec:      1800,
			MaxActiveProjects:       5,
			AllowedResourceProfiles: []string{"small", "medium"},
			RetentionDays:           30,
			PresignMaxTTLSec:        900,
		},
	})
	return database, srv
}

func doWave5Req(t *testing.T, srv *Server, caller Caller, method, path string, body any, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatalf("encode body: %v", err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	req = req.WithContext(WithCaller(req.Context(), caller))
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	return rec
}

func decodeMap(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatalf("decode response (%d): %v body=%s", rec.Code, err, rec.Body.String())
	}
	return m
}

// Task 28: TestMemberRoleMatrix
func TestMemberRoleMatrix(t *testing.T) {
	database, srv := setupWave5TestEnv(t)

	// Submitter and reviewer can list members of their project, but cannot grant/remove.
	for _, c := range []Caller{{UserID: "u_sub_a"}, {UserID: "u_rev_a"}} {
		rec := doWave5Req(t, srv, c, http.MethodGet, "/api/v1/projects/proj_a/members", nil, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("member %s list members want 200, got %d", c.UserID, rec.Code)
		}
		recPost := doWave5Req(t, srv, c, http.MethodPost, "/api/v1/projects/proj_a/members", map[string]any{
			"userId": "u_outsider", "role": "submitter",
		}, nil)
		if recPost.Code != http.StatusForbidden {
			t.Fatalf("member %s grant want 403, got %d", c.UserID, recPost.Code)
		}
	}

	// Platform admin WITHOUT project owner role cannot grant or list members.
	admin := Caller{UserID: "u_admin", IsPlatformAdmin: true}
	recAdminPost := doWave5Req(t, srv, admin, http.MethodPost, "/api/v1/projects/proj_a/members", map[string]any{
		"userId": "u_outsider", "role": "submitter",
	}, nil)
	if recAdminPost.Code != http.StatusForbidden {
		t.Fatalf("platform admin without owner grant want 403, got %d", recAdminPost.Code)
	}
	recAdminGet := doWave5Req(t, srv, admin, http.MethodGet, "/api/v1/projects/proj_a/members", nil, nil)
	if recAdminGet.Code != http.StatusForbidden {
		t.Fatalf("platform admin without membership list want 403, got %d", recAdminGet.Code)
	}

	// Verify denial audit written for platform admin.
	var deniedCount int
	_ = database.Handle.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE actor = 'u_admin' AND project_id = 'proj_a' AND outcome = 'denied'`).Scan(&deniedCount)
	if deniedCount < 2 {
		t.Fatalf("expected >= 2 denial audit rows for u_admin, got %d", deniedCount)
	}

	// Project owner CAN grant and remove members.
	ownerA := Caller{UserID: "u_owner_a"}
	recGrant := doWave5Req(t, srv, ownerA, http.MethodPost, "/api/v1/projects/proj_a/members", map[string]any{
		"userId": "u_outsider", "role": "reviewer",
	}, nil)
	if recGrant.Code != http.StatusCreated {
		t.Fatalf("owner grant want 201, got %d body=%s", recGrant.Code, recGrant.Body.String())
	}
	recDel := doWave5Req(t, srv, ownerA, http.MethodDelete, "/api/v1/projects/proj_a/members/u_outsider", nil, nil)
	if recDel.Code != http.StatusOK {
		t.Fatalf("owner remove want 200, got %d body=%s", recDel.Code, recDel.Body.String())
	}
}

// Task 116: TestLastOwnerProtected
func TestLastOwnerProtected(t *testing.T) {
	database, srv := setupWave5TestEnv(t)
	ownerA := Caller{UserID: "u_owner_a"}

	// Self-delete without confirm=true -> 422 invalid_request.
	recNoConfirm := doWave5Req(t, srv, ownerA, http.MethodDelete, "/api/v1/projects/proj_a/members/u_owner_a", nil, nil)
	if recNoConfirm.Code != http.StatusUnprocessableEntity {
		t.Fatalf("self-delete without confirm want 422, got %d", recNoConfirm.Code)
	}

	// Self-delete with confirm=true while sole owner -> 409 state_conflict.
	recLastOwner := doWave5Req(t, srv, ownerA, http.MethodDelete, "/api/v1/projects/proj_a/members/u_owner_a?confirm=true", nil, nil)
	if recLastOwner.Code != http.StatusConflict {
		t.Fatalf("remove last owner want 409, got %d body=%s", recLastOwner.Code, recLastOwner.Body.String())
	}

	// Demoting last owner -> 409 state_conflict.
	recDemote := doWave5Req(t, srv, ownerA, http.MethodPost, "/api/v1/projects/proj_a/members", map[string]any{
		"userId": "u_owner_a", "role": "submitter",
	}, nil)
	if recDemote.Code != http.StatusConflict {
		t.Fatalf("demote last owner want 409, got %d", recDemote.Code)
	}

	// Add second owner, update role, then self-remove first owner with confirm=true.
	recAdd2 := doWave5Req(t, srv, ownerA, http.MethodPost, "/api/v1/projects/proj_a/members", map[string]any{
		"userId": "u_owner_a2", "role": "submitter",
	}, nil)
	if recAdd2.Code != http.StatusCreated {
		t.Fatalf("add u_owner_a2 want 201, got %d", recAdd2.Code)
	}
	recPromote := doWave5Req(t, srv, ownerA, http.MethodPost, "/api/v1/projects/proj_a/members", map[string]any{
		"userId": "u_owner_a2", "role": "owner",
	}, nil)
	if recPromote.Code != http.StatusOK {
		t.Fatalf("promote u_owner_a2 want 200, got %d", recPromote.Code)
	}
	recSelfDel := doWave5Req(t, srv, ownerA, http.MethodDelete, "/api/v1/projects/proj_a/members/u_owner_a?confirm=true", nil, nil)
	if recSelfDel.Code != http.StatusOK {
		t.Fatalf("self-delete with 2nd owner & confirm=true want 200, got %d body=%s", recSelfDel.Code, recSelfDel.Body.String())
	}

	// Verify audit rows include actor, targetUserId, fromRole, toRole.
	var detail string
	err := database.Handle.QueryRow(
		`SELECT detail FROM audit_log WHERE project_id = 'proj_a' AND action = 'member_role_updated' ORDER BY id DESC LIMIT 1`,
	).Scan(&detail)
	if err != nil {
		t.Fatalf("audit member_role_updated missing: %v", err)
	}
	if !strings.Contains(detail, `"fromRole":"submitter"`) || !strings.Contains(detail, `"toRole":"owner"`) || !strings.Contains(detail, `"targetUserId":"u_owner_a2"`) {
		t.Fatalf("unexpected audit detail: %s", detail)
	}
}

// Task 115: TestCrossProjectDenialMatrix
func TestCrossProjectDenialMatrix(t *testing.T) {
	database, srv := setupWave5TestEnv(t)
	ctx := context.Background()

	// Seed a succeeded task, attempt, event, command, and artifact in proj_a.
	_, err := database.Handle.ExecContext(ctx, `
		INSERT INTO tasks (id, project_id, category, template_id, template_version, template_hash, status, version, created_at)
		VALUES ('tsk_a1', 'proj_a', 'bugfix', 'tpl_std', 'v1', 'sha256:abc', 'succeeded', 1, '2026-12-06T00:00:00Z')
	`)
	if err != nil {
		t.Fatalf("seed task: %v", err)
	}
	_, _ = database.Handle.ExecContext(ctx, `
		INSERT INTO attempts (id, task_id, fence, status) VALUES ('att_a1', 'tsk_a1', 1, 'completed')
	`)
	_, _ = database.Handle.ExecContext(ctx, `
		INSERT INTO task_events (task_id, cursor, type, at, payload) VALUES ('tsk_a1', 1, 'task_queued', '2026-12-06T00:00:01Z', '{}')
	`)
	_, _ = database.Handle.ExecContext(ctx, `
		INSERT INTO commands (id, task_id, type, state) VALUES ('cmd_a1', 'tsk_a1', 'cancel', 'recorded')
	`)
	_, _ = database.Handle.ExecContext(ctx, `
		INSERT INTO artifacts (id, task_id, attempt_id, kind, uri, sha256, bytes) VALUES ('art_a1', 'tsk_a1', 'att_a1', 'patch', 's3://b/k', 'abc', 10)
	`)

	// Cross-project caller (owner of proj_b, NOT a member of proj_a).
	crossCaller := Caller{UserID: "u_owner_b"}

	// GET /api/v1/projects filters visibility to only proj_b.
	recList := doWave5Req(t, srv, crossCaller, http.MethodGet, "/api/v1/projects", nil, nil)
	if recList.Code != http.StatusOK {
		t.Fatalf("list projects want 200, got %d", recList.Code)
	}
	if strings.Contains(recList.Body.String(), "proj_a") || !strings.Contains(recList.Body.String(), "proj_b") {
		t.Fatalf("GET /projects leaked proj_a or hid proj_b: %s", recList.Body.String())
	}

	// Cross-project denial matrix across registered routes.
	routes := []struct {
		method  string
		path    string
		body    any
		headers map[string]string
	}{
		{http.MethodGet, "/api/v1/projects/proj_a", nil, nil},
		{http.MethodPatch, "/api/v1/projects/proj_a", map[string]any{"maxConcurrency": 1}, map[string]string{"If-Match": "0"}},
		{http.MethodPut, "/api/v1/projects/proj_a/credentials", map[string]any{"name": "k", "value": "v"}, nil},
		{http.MethodGet, "/api/v1/projects/proj_a/templates", nil, nil},
		{http.MethodPost, "/api/v1/projects/proj_a/templates", map[string]any{"category": "bugfix", "templateId": "tpl_std", "templateVersion": "v1"}, nil},
		{http.MethodGet, "/api/v1/projects/proj_a/members", nil, nil},
		{http.MethodPost, "/api/v1/projects/proj_a/members", map[string]any{"userId": "u_outsider", "role": "reviewer"}, nil},
		{http.MethodDelete, "/api/v1/projects/proj_a/members/u_sub_a", nil, nil},
		{http.MethodGet, "/api/v1/projects/proj_a/tasks", nil, nil},
		{http.MethodPost, "/api/v1/projects/proj_a/tasks", map[string]any{"repoUrl": "https://git.example.com/proj_a.git", "description": "x"}, map[string]string{"Idempotency-Key": "k_cross"}},
		{http.MethodGet, "/api/v1/tasks/tsk_a1", nil, nil},
		{http.MethodPatch, "/api/v1/tasks/tsk_a1", map[string]any{"category": "bugfix"}, map[string]string{"If-Match": "1"}},
		{http.MethodGet, "/api/v1/tasks/tsk_a1/attempts", nil, nil},
		{http.MethodGet, "/api/v1/tasks/tsk_a1/events", nil, nil},
		{http.MethodGet, "/api/v1/tasks/tsk_a1/diagnostics", nil, nil},
		{http.MethodGet, "/api/v1/tasks/tsk_a1/artifacts", nil, nil},
		{http.MethodGet, "/api/v1/artifacts/art_a1/download", nil, nil},
		{http.MethodPost, "/api/v1/tasks/tsk_a1/commands", map[string]any{"type": "cancel"}, map[string]string{"Idempotency-Key": "k_cmd"}},
		{http.MethodGet, "/api/v1/tasks/tsk_a1/commands/cmd_a1", nil, nil},
		{http.MethodPost, "/api/v1/tasks/tsk_a1/review", map[string]any{"decision": "accepted"}, nil},
		{http.MethodGet, "/api/v1/audit?projectId=proj_a", nil, nil},
		{http.MethodGet, "/api/v1/platform/settings", nil, nil},
	}

	for _, tc := range routes {
		rec := doWave5Req(t, srv, crossCaller, tc.method, tc.path, tc.body, tc.headers)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("%s %s cross-project want 403, got %d body=%s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), "s3://b/k") || strings.Contains(rec.Body.String(), "tpl_std") {
			t.Fatalf("%s %s leaked resource details on 403: %s", tc.method, tc.path, rec.Body.String())
		}
	}

	// Authorized non-member exceptions:
	// 1. Compliance reader on GET /api/v1/audit
	comp := Caller{UserID: "u_compliance", IsComplianceReader: true}
	if rec := doWave5Req(t, srv, comp, http.MethodGet, "/api/v1/audit", nil, nil); rec.Code != http.StatusOK {
		t.Fatalf("compliance reader audit want 200, got %d", rec.Code)
	}
	// 2. Authorized SRE on GET /api/v1/tasks/{taskId}/diagnostics
	sre := Caller{UserID: "u_sre", IsPlatformSRE: true}
	if rec := doWave5Req(t, srv, sre, http.MethodGet, "/api/v1/tasks/tsk_a1/diagnostics", nil, nil); rec.Code != http.StatusOK {
		t.Fatalf("authorized SRE diagnostics want 200, got %d", rec.Code)
	}
}

// Task 29: TestAuditQueryStaysInAuthorizedScope
func TestAuditQueryStaysInAuthorizedScope(t *testing.T) {
	database, srv := setupWave5TestEnv(t)
	ctx := context.Background()

	// Seed audit rows in proj_a and proj_b.
	_, _ = database.Handle.ExecContext(ctx, `
		INSERT INTO audit_log (actor, actor_role, project_id, action, outcome, at, detail) VALUES
		('u_owner_a', 'owner', 'proj_a', 'project_patch', 'allowed', '2026-12-06T01:00:00Z', '{}'),
		('u_owner_b', 'owner', 'proj_b', 'project_patch', 'allowed', '2026-12-06T01:01:00Z', '{}'),
		('u_owner_a', 'owner', 'proj_a', 'credentials_put', 'allowed', '2026-12-06T01:02:00Z', '{}')
	`)

	// Submitter and reviewer get 403 on /api/v1/audit.
	for _, c := range []Caller{{UserID: "u_sub_a"}, {UserID: "u_rev_a"}} {
		if rec := doWave5Req(t, srv, c, http.MethodGet, "/api/v1/audit", nil, nil); rec.Code != http.StatusForbidden {
			t.Fatalf("%s audit want 403, got %d", c.UserID, rec.Code)
		}
	}

	// Owner of proj_a only sees proj_a rows.
	ownerA := Caller{UserID: "u_owner_a"}
	recA := doWave5Req(t, srv, ownerA, http.MethodGet, "/api/v1/audit", nil, nil)
	if recA.Code != http.StatusOK {
		t.Fatalf("ownerA audit want 200, got %d", recA.Code)
	}
	if strings.Contains(recA.Body.String(), "proj_b") {
		t.Fatalf("ownerA audit leaked proj_b: %s", recA.Body.String())
	}

	// Owner of proj_a trying to filter projectId=proj_b gets 403.
	if rec := doWave5Req(t, srv, ownerA, http.MethodGet, "/api/v1/audit?projectId=proj_b", nil, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("ownerA filtering proj_b want 403, got %d", rec.Code)
	}

	// Compliance reader scoped to authorized projects sees both when unrestricted, and respects cursor pagination.
	comp := Caller{UserID: "u_compliance", IsComplianceReader: true}
	recPage1 := doWave5Req(t, srv, comp, http.MethodGet, "/api/v1/audit?limit=1", nil, nil)
	if recPage1.Code != http.StatusOK {
		t.Fatalf("compliance page1 want 200, got %d", recPage1.Code)
	}
	body1 := decodeMap(t, recPage1)
	if body1["hasMore"] != true || body1["nextCursor"] == nil {
		t.Fatalf("expected hasMore=true and nextCursor, got %v", body1)
	}
}

// Task 117: TestAuditCoverageMatrix
func TestAuditCoverageMatrix(t *testing.T) {
	database, srv := setupWave5TestEnv(t)

	ownerA := Caller{UserID: "u_owner_a"}
	subA := Caller{UserID: "u_sub_a"}
	admin := Caller{UserID: "u_admin", IsPlatformAdmin: true}
	outsider := Caller{UserID: "u_outsider"}

	// Execute mutating routes (both allowed and denied) and assert audit rows exist.
	// 1. Project create (allowed by admin, denied by outsider)
	if rec := doWave5Req(t, srv, admin, http.MethodPost, "/api/v1/projects", map[string]any{
		"id": "proj_c", "name": "Proj C", "org": "org1", "trustDomain": "td1", "initialOwnerUserId": "u_owner_a",
	}, nil); rec.Code != http.StatusCreated {
		t.Fatalf("create project want 201, got %d body=%s", rec.Code, rec.Body.String())
	}
	_ = doWave5Req(t, srv, outsider, http.MethodPost, "/api/v1/projects", map[string]any{"name": "X"}, nil)

	// 2. Project patch (allowed by owner, denied by submitter)
	if rec := doWave5Req(t, srv, ownerA, http.MethodPatch, "/api/v1/projects/proj_a", map[string]any{"maxConcurrency": 3}, map[string]string{"If-Match": "0"}); rec.Code != http.StatusOK {
		t.Fatalf("patch project want 200, got %d body=%s", rec.Code, rec.Body.String())
	}
	_ = doWave5Req(t, srv, subA, http.MethodPatch, "/api/v1/projects/proj_a", map[string]any{"maxConcurrency": 1}, map[string]string{"If-Match": "1"})

	// 3. Credentials put (allowed by owner, denied by submitter)
	if rec := doWave5Req(t, srv, ownerA, http.MethodPut, "/api/v1/projects/proj_a/credentials", map[string]any{"name": "git_pat", "cipherRef": "kms://key/secret123"}, nil); rec.Code != http.StatusOK {
		t.Fatalf("put creds want 200, got %d", rec.Code)
	}
	_ = doWave5Req(t, srv, subA, http.MethodPut, "/api/v1/projects/proj_a/credentials", map[string]any{"name": "git_pat", "cipherRef": "kms://key/x"}, nil)

	// 4. Template map (allowed by owner, denied by submitter)
	if rec := doWave5Req(t, srv, ownerA, http.MethodPost, "/api/v1/projects/proj_a/templates", map[string]any{"category": "feat", "templateId": "tpl_std", "templateVersion": "v1"}, nil); rec.Code != http.StatusOK {
		t.Fatalf("map template want 200, got %d", rec.Code)
	}
	_ = doWave5Req(t, srv, subA, http.MethodPost, "/api/v1/projects/proj_a/templates", map[string]any{"category": "feat", "templateId": "tpl_std", "templateVersion": "v1"}, nil)

	// 5. Task submit (allowed by submitter, denied by outsider)
	recSub := doWave5Req(t, srv, subA, http.MethodPost, "/api/v1/projects/proj_a/tasks", map[string]any{
		"repoUrl": "https://git.example.com/proj_a.git", "category": "bugfix", "description": "fix",
	}, map[string]string{"Idempotency-Key": "k_audit_1"})
	if recSub.Code != http.StatusAccepted {
		t.Fatalf("submit task want 202, got %d body=%s", recSub.Code, recSub.Body.String())
	}
	_ = doWave5Req(t, srv, outsider, http.MethodPost, "/api/v1/projects/proj_a/tasks", map[string]any{
		"repoUrl": "https://git.example.com/proj_a.git", "description": "fix",
	}, map[string]string{"Idempotency-Key": "k_audit_2"})

	// Check audit_log via GET /api/v1/audit as platform admin.
	recAudit := doWave5Req(t, srv, admin, http.MethodGet, "/api/v1/audit?limit=500", nil, nil)
	if recAudit.Code != http.StatusOK {
		t.Fatalf("admin audit query want 200, got %d", recAudit.Code)
	}
	body := recAudit.Body.String()
	for _, action := range []string{"project_create", "project_patch", "credentials_put", "template_map", "task_submit"} {
		if !strings.Contains(body, `"`+action+`"`) {
			t.Fatalf("missing audit action %s in %s", action, body)
		}
	}
	var deniedTotal int
	_ = database.Handle.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE outcome IN ('denied', 'rejected')`).Scan(&deniedTotal)
	if deniedTotal < 5 {
		t.Fatalf("expected >= 5 denied/rejected audit rows, got %d", deniedTotal)
	}
}

// Task 30: TestDiagnosticsFourSegments
func TestDiagnosticsFourSegments(t *testing.T) {
	database, srv := setupWave5TestEnv(t)
	ctx := context.Background()

	// Task still queued (only queue started, start/run/external unstarted -> null durationMs, never 0).
	_, _ = database.Handle.ExecContext(ctx, `
		INSERT INTO tasks (id, project_id, category, template_id, template_version, template_hash, status, version, created_at, queued_at)
		VALUES ('tsk_diag_q', 'proj_a', 'bugfix', 'tpl_std', 'v1', 'sha256:abc', 'queued', 1, '2026-12-06T00:00:00Z', '2026-12-06T00:00:00Z')
	`)

	rec := doWave5Req(t, srv, Caller{UserID: "u_sub_a"}, http.MethodGet, "/api/v1/tasks/tsk_diag_q/diagnostics", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("diagnostics want 200, got %d", rec.Code)
	}
	m := decodeMap(t, rec)
	segs := m["segments"].(map[string]any)
	for _, k := range []string{"queue", "start", "run", "external"} {
		seg := segs[k].(map[string]any)
		if seg["durationMs"] != nil {
			t.Fatalf("segment %s expected null durationMs when unstarted/open, got %v", k, seg["durationMs"])
		}
	}

	// Authorized SRE can also read diagnostics without project membership.
	recSRE := doWave5Req(t, srv, Caller{UserID: "u_sre", IsPlatformSRE: true}, http.MethodGet, "/api/v1/tasks/tsk_diag_q/diagnostics", nil, nil)
	if recSRE.Code != http.StatusOK {
		t.Fatalf("SRE diagnostics want 200, got %d", recSRE.Code)
	}
}

// Task 118: TestDiagnosticsNoSecrets
func TestDiagnosticsNoSecrets(t *testing.T) {
	database, srv := setupWave5TestEnv(t)
	ctx := context.Background()

	_, _ = database.Handle.ExecContext(ctx, `
		INSERT INTO tasks (id, project_id, category, template_id, template_version, template_hash, status, version, created_at)
		VALUES ('tsk_sec', 'proj_a', 'bugfix', 'tpl_std', 'v1', 'sha256:abc', 'failed', 1, '2026-12-06T00:00:00Z')
	`)
	hugeErr := "Bearer supersecrettoken12345 api_key=sk-1234567890abcdef " + strings.Repeat("A", 5000)
	payloadBytes, _ := json.Marshal(map[string]any{
		"error":   hugeErr,
		"env":     map[string]string{"DB_PASSWORD": "leaked_password"},
		"rawArgs": "--token=secret",
	})
	_, _ = database.Handle.ExecContext(ctx, `
		INSERT INTO task_events (task_id, cursor, type, at, payload) VALUES ('tsk_sec', 1, 'task_failed', '2026-12-06T00:01:00Z', ?)
	`, string(payloadBytes))

	rec := doWave5Req(t, srv, Caller{UserID: "u_sub_a"}, http.MethodGet, "/api/v1/tasks/tsk_sec/diagnostics", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("diagnostics want 200, got %d", rec.Code)
	}
	raw := rec.Body.String()
	for _, forbidden := range []string{"supersecrettoken12345", "sk-1234567890abcdef", "leaked_password", "--token=secret"} {
		if strings.Contains(raw, forbidden) {
			t.Fatalf("diagnostics leaked secret %q", forbidden)
		}
	}
	m := decodeMap(t, rec)
	if m["errorTruncated"] != true {
		t.Fatalf("expected errorTruncated=true for >4KB error")
	}
	if len(m["errorSummary"].(string)) > maxDiagnosticTextBytes {
		t.Fatalf("errorSummary exceeded 4KB limit: %d", len(m["errorSummary"].(string)))
	}
}

// Task 119: TestDiagnosticsMatchTerminalReason
func TestDiagnosticsMatchTerminalReason(t *testing.T) {
	database, srv := setupWave5TestEnv(t)
	ctx := context.Background()

	// 1. cancel_requested -> awaitingStopProof=true, run segment open.
	_, _ = database.Handle.ExecContext(ctx, `
		INSERT INTO tasks (id, project_id, category, template_id, template_version, template_hash, status, version, created_at, queued_at, started_at)
		VALUES ('tsk_cr', 'proj_a', 'bugfix', 'tpl_std', 'v1', 'sha256:abc', 'cancel_requested', 2, '2026-12-06T00:00:00Z', '2026-12-06T00:00:00Z', '2026-12-06T00:00:10Z')
	`)
	recCR := doWave5Req(t, srv, Caller{UserID: "u_sub_a"}, http.MethodGet, "/api/v1/tasks/tsk_cr/diagnostics", nil, nil)
	mCR := decodeMap(t, recCR)
	if mCR["awaitingStopProof"] != true {
		t.Fatalf("cancel_requested expected awaitingStopProof=true, got %v", mCR)
	}

	// 2. queue_timeout -> queue segment ends at queued_deadline; start/run/external null.
	_, _ = database.Handle.ExecContext(ctx, `
		INSERT INTO tasks (id, project_id, category, template_id, template_version, template_hash, status, version, created_at, queued_at, queued_deadline, terminal_reason)
		VALUES ('tsk_qt', 'proj_a', 'bugfix', 'tpl_std', 'v1', 'sha256:abc', 'expired', 2, '2026-12-06T00:00:00Z', '2026-12-06T00:00:00Z', '2026-12-06T00:05:00Z', 'queue_timeout')
	`)
	recQT := doWave5Req(t, srv, Caller{UserID: "u_sub_a"}, http.MethodGet, "/api/v1/tasks/tsk_qt/diagnostics", nil, nil)
	mQT := decodeMap(t, recQT)
	qSeg := mQT["segments"].(map[string]any)["queue"].(map[string]any)
	if qSeg["endedAt"] != "2026-12-06T00:05:00Z" || int64(qSeg["durationMs"].(float64)) != 300000 {
		t.Fatalf("queue_timeout queue segment mismatch: %v", qSeg)
	}

	// 3. run_timeout cleanup -> run segment ends at stop-proof time.
	_, _ = database.Handle.ExecContext(ctx, `
		INSERT INTO tasks (id, project_id, category, template_id, template_version, template_hash, status, version, created_at, queued_at, started_at, terminal_reason)
		VALUES ('tsk_rt', 'proj_a', 'bugfix', 'tpl_std', 'v1', 'sha256:abc', 'failed', 2, '2026-12-06T00:00:00Z', '2026-12-06T00:00:00Z', '2026-12-06T00:01:00Z', 'run_timeout')
	`)
	_, _ = database.Handle.ExecContext(ctx, `
		INSERT INTO task_events (task_id, cursor, type, at, payload)
		VALUES ('tsk_rt', 1, 'attempt_aborted', '2026-12-06T00:02:00Z', '{"stopProofAt":"2026-12-06T00:02:05Z"}')
	`)
	recRT := doWave5Req(t, srv, Caller{UserID: "u_sub_a"}, http.MethodGet, "/api/v1/tasks/tsk_rt/diagnostics", nil, nil)
	mRT := decodeMap(t, recRT)
	rSeg := mRT["segments"].(map[string]any)["run"].(map[string]any)
	if rSeg["endedAt"] != "2026-12-06T00:02:05Z" || int64(rSeg["durationMs"].(float64)) != 65000 {
		t.Fatalf("timeout cleanup run segment mismatch: %v", rSeg)
	}
}

// Task 159: TestImagePullFailureIsStartupSegment
func TestImagePullFailureIsStartupSegment(t *testing.T) {
	database, srv := setupWave5TestEnv(t)
	ctx := context.Background()

	_, _ = database.Handle.ExecContext(ctx, `
		INSERT INTO tasks (id, project_id, category, template_id, template_version, template_hash, status, version, created_at, queued_at)
		VALUES ('tsk_img', 'proj_a', 'bugfix', 'tpl_std', 'v1', 'sha256:abc', 'failed_start', 2, '2026-12-06T00:00:00Z', '2026-12-06T00:00:00Z')
	`)
	_, _ = database.Handle.ExecContext(ctx, `
		INSERT INTO task_events (task_id, cursor, type, at, payload) VALUES
		('tsk_img', 1, 'attempt_launching', '2026-12-06T00:00:05Z', '{}'),
		('tsk_img', 2, 'attempt_launch_failed', '2026-12-06T00:00:15Z', '{"errorCode":"ErrImagePull","image":"registry.local/worker:bad","container":"worker","reason":"ErrImagePull: pull access denied Bearer tok_secret_999"}')
	`)

	rec := doWave5Req(t, srv, Caller{UserID: "u_sub_a"}, http.MethodGet, "/api/v1/tasks/tsk_img/diagnostics", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("image pull diagnostics want 200, got %d", rec.Code)
	}
	m := decodeMap(t, rec)
	startSeg := m["segments"].(map[string]any)["start"].(map[string]any)
	if startSeg["durationMs"] != nil {
		t.Fatalf("expected null start durationMs on image pull failure, got %v", startSeg["durationMs"])
	}
	ipf, ok := startSeg["imagePullFailure"].(map[string]any)
	if !ok {
		t.Fatalf("expected imagePullFailure in start segment, got %v", startSeg)
	}
	if ipf["image"] != "registry.local/worker:bad" || ipf["container"] != "worker" {
		t.Fatalf("unexpected imagePullFailure metadata: %v", ipf)
	}
	if strings.Contains(ipf["reason"].(string), "tok_secret_999") {
		t.Fatalf("imagePullFailure reason was not redacted: %v", ipf["reason"])
	}
}

// Task 157: TestAttemptsPagination
func TestAttemptsPagination(t *testing.T) {
	database, srv := setupWave5TestEnv(t)
	ctx := context.Background()

	_, _ = database.Handle.ExecContext(ctx, `
		INSERT INTO tasks (id, project_id, category, template_id, template_version, template_hash, status, version)
		VALUES ('tsk_att_pg', 'proj_a', 'bugfix', 'tpl_std', 'v1', 'sha256:abc', 'running', 1)
	`)
	for i := 1; i <= 5; i++ {
		_, _ = database.Handle.ExecContext(ctx, `
			INSERT INTO attempts (id, task_id, fence, status) VALUES (?, 'tsk_att_pg', ?, 'failed')
		`, fmt.Sprintf("att_%d", i), i)
	}

	subA := Caller{UserID: "u_sub_a"}
	// Out-of-range limits -> 422 invalid_request.
	for _, q := range []string{"limit=0", "limit=501", "limit=-1", "limit=abc"} {
		rec := doWave5Req(t, srv, subA, http.MethodGet, "/api/v1/tasks/tsk_att_pg/attempts?"+q, nil, nil)
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("attempts %s want 422, got %d", q, rec.Code)
		}
	}

	// Exclusive after cursor pagination.
	var seen []int64
	after := int64(0)
	for {
		rec := doWave5Req(t, srv, subA, http.MethodGet, fmt.Sprintf("/api/v1/tasks/tsk_att_pg/attempts?after=%d&limit=2", after), nil, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("attempts page want 200, got %d", rec.Code)
		}
		m := decodeMap(t, rec)
		items := m["items"].([]any)
		for _, it := range items {
			seen = append(seen, int64(it.(map[string]any)["fence"].(float64)))
		}
		if m["hasMore"] != true {
			break
		}
		after = int64(m["nextCursor"].(float64))
	}
	if len(seen) != 5 || seen[0] != 1 || seen[4] != 5 {
		t.Fatalf("expected fences 1..5 without skips/dupes, got %v", seen)
	}
}

// Task 158: TestEventsPagination
func TestEventsPagination(t *testing.T) {
	database, srv := setupWave5TestEnv(t)
	ctx := context.Background()

	_, _ = database.Handle.ExecContext(ctx, `
		INSERT INTO tasks (id, project_id, category, template_id, template_version, template_hash, status, version)
		VALUES ('tsk_ev_pg', 'proj_a', 'bugfix', 'tpl_std', 'v1', 'sha256:abc', 'running', 1)
	`)
	for i := 1; i <= 7; i++ {
		_, _ = database.Handle.ExecContext(ctx, `
			INSERT INTO task_events (task_id, cursor, type, at, payload) VALUES ('tsk_ev_pg', ?, 'progress_note', '2026-12-06T00:00:00Z', '{}')
		`, i)
	}

	subA := Caller{UserID: "u_sub_a"}
	var cursors []int64
	after := int64(0)
	for {
		rec := doWave5Req(t, srv, subA, http.MethodGet, fmt.Sprintf("/api/v1/tasks/tsk_ev_pg/events?after=%d&limit=3", after), nil, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("events page want 200, got %d", rec.Code)
		}
		m := decodeMap(t, rec)
		for _, it := range m["items"].([]any) {
			cursors = append(cursors, int64(it.(map[string]any)["cursor"].(float64)))
		}
		if m["hasMore"] != true {
			break
		}
		after = int64(m["nextCursor"].(float64))
	}
	if len(cursors) != 7 {
		t.Fatalf("expected 7 events, got %v", cursors)
	}
	for i := 0; i < 7; i++ {
		if cursors[i] != int64(i+1) {
			t.Fatalf("cursor mismatch at %d: %v", i, cursors)
		}
	}
}

// Task 31: TestReviewOnlyOnSucceeded
func TestReviewOnlyOnSucceeded(t *testing.T) {
	database, srv := setupWave5TestEnv(t)
	ctx := context.Background()

	_, _ = database.Handle.ExecContext(ctx, `
		INSERT INTO tasks (id, project_id, category, template_id, template_version, template_hash, status, version) VALUES
		('tsk_run', 'proj_a', 'bugfix', 'tpl_std', 'v1', 'sha256:abc', 'running', 1),
		('tsk_ok', 'proj_a', 'bugfix', 'tpl_std', 'v1', 'sha256:abc', 'succeeded', 1)
	`)

	revA := Caller{UserID: "u_rev_a"}
	subA := Caller{UserID: "u_sub_a"}

	// Non-reviewer -> 403.
	if rec := doWave5Req(t, srv, subA, http.MethodPost, "/api/v1/tasks/tsk_ok/review", map[string]any{"decision": "accepted"}, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("submitter review want 403, got %d", rec.Code)
	}
	// Non-succeeded task -> 409.
	if rec := doWave5Req(t, srv, revA, http.MethodPost, "/api/v1/tasks/tsk_run/review", map[string]any{"decision": "accepted"}, nil); rec.Code != http.StatusConflict {
		t.Fatalf("review on running task want 409, got %d", rec.Code)
	}
	// Rejected without reason -> 422.
	if rec := doWave5Req(t, srv, revA, http.MethodPost, "/api/v1/tasks/tsk_ok/review", map[string]any{"decision": "rejected"}, nil); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("rejected without reason want 422, got %d", rec.Code)
	}
	// Accepted -> 201 + review_recorded event + audit.
	recAcc := doWave5Req(t, srv, revA, http.MethodPost, "/api/v1/tasks/tsk_ok/review", map[string]any{"decision": "accepted"}, nil)
	if recAcc.Code != http.StatusCreated {
		t.Fatalf("accepted review want 201, got %d body=%s", recAcc.Code, recAcc.Body.String())
	}
	// Second accepted review -> 409 state_conflict (single-unique accepted per task).
	if recDup := doWave5Req(t, srv, revA, http.MethodPost, "/api/v1/tasks/tsk_ok/review", map[string]any{"decision": "accepted"}, nil); recDup.Code != http.StatusConflict {
		t.Fatalf("duplicate accepted review want 409, got %d", recDup.Code)
	}

	var evCount, audCount int
	_ = database.Handle.QueryRow(`SELECT COUNT(*) FROM task_events WHERE task_id = 'tsk_ok' AND type = ?`, string(contract.EventReviewRecorded)).Scan(&evCount)
	_ = database.Handle.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE task_id = 'tsk_ok' AND action = 'task_review' AND outcome = 'allowed'`).Scan(&audCount)
	if evCount != 1 || audCount != 1 {
		t.Fatalf("expected 1 review_recorded event and 1 audit row, got ev=%d aud=%d", evCount, audCount)
	}
}

// Task 120: TestRejectedReviewSpawnsLinkedTask
func TestRejectedReviewSpawnsLinkedTask(t *testing.T) {
	database, srv := setupWave5TestEnv(t)
	ctx := context.Background()

	_, _ = database.Handle.ExecContext(ctx, `
		INSERT INTO tasks (id, project_id, category, template_id, template_version, template_hash, status, version) VALUES
		('tsk_orig', 'proj_a', 'bugfix', 'tpl_std', 'v1', 'sha256:abc', 'succeeded', 1),
		('tsk_acc', 'proj_a', 'bugfix', 'tpl_std', 'v1', 'sha256:abc', 'succeeded', 1),
		('tsk_b_orig', 'proj_b', 'bugfix', 'tpl_std', 'v1', 'sha256:abc', 'succeeded', 1)
	`)

	revA := Caller{UserID: "u_rev_a"}
	revB := Caller{UserID: "u_rev_b"}
	subA := Caller{UserID: "u_sub_a"}

	recRejA := doWave5Req(t, srv, revA, http.MethodPost, "/api/v1/tasks/tsk_orig/review", map[string]any{
		"decision": "rejected", "reason": "Missing unit test for edge case",
	}, nil)
	rejAID := decodeMap(t, recRejA)["id"].(string)

	recAccA := doWave5Req(t, srv, revA, http.MethodPost, "/api/v1/tasks/tsk_acc/review", map[string]any{
		"decision": "accepted",
	}, nil)
	accAID := decodeMap(t, recAccA)["id"].(string)

	recRejB := doWave5Req(t, srv, revB, http.MethodPost, "/api/v1/tasks/tsk_b_orig/review", map[string]any{
		"decision": "rejected", "reason": "Other project rejection",
	}, nil)
	rejBID := decodeMap(t, recRejB)["id"].(string)

	// Cross-project review -> 422.
	if rec := doWave5Req(t, srv, subA, http.MethodPost, "/api/v1/projects/proj_a/tasks", map[string]any{
		"repoUrl": "https://git.example.com/proj_a.git", "category": "bugfix", "description": "retry",
		"retriesReviewId": rejBID,
	}, map[string]string{"Idempotency-Key": "k_retry_cross"}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("cross-project retriesReviewId want 422, got %d", rec.Code)
	}

	// Accepted review -> 422.
	if rec := doWave5Req(t, srv, subA, http.MethodPost, "/api/v1/projects/proj_a/tasks", map[string]any{
		"repoUrl": "https://git.example.com/proj_a.git", "category": "bugfix", "description": "retry",
		"retriesReviewId": accAID,
	}, map[string]string{"Idempotency-Key": "k_retry_acc"}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("accepted retriesReviewId want 422, got %d", rec.Code)
	}

	// Valid same-project rejected review -> 202 with linked retries_review_id & original immutable.
	recNew := doWave5Req(t, srv, subA, http.MethodPost, "/api/v1/projects/proj_a/tasks", map[string]any{
		"repoUrl": "https://git.example.com/proj_a.git", "category": "bugfix", "description": "retry with edge case test",
		"retriesReviewId": rejAID,
	}, map[string]string{"Idempotency-Key": "k_retry_ok"})
	if recNew.Code != http.StatusAccepted {
		t.Fatalf("valid retry submit want 202, got %d body=%s", recNew.Code, recNew.Body.String())
	}
	mNew := decodeMap(t, recNew)
	if mNew["retriesReviewId"] != rejAID || mNew["retriesReviewReason"] != "Missing unit test for edge case" {
		t.Fatalf("unexpected linked task response: %v", mNew)
	}

	var origStatus string
	_ = database.Handle.QueryRow(`SELECT status FROM tasks WHERE id = 'tsk_orig'`).Scan(&origStatus)
	if origStatus != "succeeded" {
		t.Fatalf("original task mutated: %s", origStatus)
	}
}

// Task 121: TestReviewVisibility
func TestReviewVisibility(t *testing.T) {
	database, srv := setupWave5TestEnv(t)
	ctx := context.Background()

	_, _ = database.Handle.ExecContext(ctx, `
		INSERT INTO tasks (id, project_id, category, template_id, template_version, template_hash, status, version)
		VALUES ('tsk_vis', 'proj_a', 'bugfix', 'tpl_std', 'v1', 'sha256:abc', 'succeeded', 1)
	`)
	_ = doWave5Req(t, srv, Caller{UserID: "u_rev_a"}, http.MethodPost, "/api/v1/tasks/tsk_vis/review", map[string]any{
		"decision": "rejected", "reason": "Fix lint warning",
	}, nil)

	// Project submitter reads rejection reason on GET /tasks/{id}, but cannot submit a review.
	recSub := doWave5Req(t, srv, Caller{UserID: "u_sub_a"}, http.MethodGet, "/api/v1/tasks/tsk_vis", nil, nil)
	if recSub.Code != http.StatusOK {
		t.Fatalf("submitter get task want 200, got %d", recSub.Code)
	}
	mSub := decodeMap(t, recSub)
	if mSub["rejectionReason"] != "Fix lint warning" {
		t.Fatalf("expected rejectionReason visible to project submitter, got %v", mSub)
	}
	if recPost := doWave5Req(t, srv, Caller{UserID: "u_sub_a"}, http.MethodPost, "/api/v1/tasks/tsk_vis/review", map[string]any{
		"decision": "accepted",
	}, nil); recPost.Code != http.StatusForbidden {
		t.Fatalf("submitter review post want 403, got %d", recPost.Code)
	}

	// Other-project reviewer gets 403 on GET /tasks/{id}.
	if recOther := doWave5Req(t, srv, Caller{UserID: "u_rev_b"}, http.MethodGet, "/api/v1/tasks/tsk_vis", nil, nil); recOther.Code != http.StatusForbidden {
		t.Fatalf("other-project reviewer get task want 403, got %d", recOther.Code)
	}
}

// Task 150: TestPlatformSettingsIsAdminReadOnly
func TestPlatformSettingsIsAdminReadOnly(t *testing.T) {
	_, srv := setupWave5TestEnv(t)

	// Non-admin -> 403.
	if rec := doWave5Req(t, srv, Caller{UserID: "u_owner_a"}, http.MethodGet, "/api/v1/platform/settings", nil, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("non-admin settings want 403, got %d", rec.Code)
	}

	// Admin GET -> 200 read-only summary.
	admin := Caller{UserID: "u_admin", IsPlatformAdmin: true}
	rec := doWave5Req(t, srv, admin, http.MethodGet, "/api/v1/platform/settings", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("admin settings want 200, got %d", rec.Code)
	}
	m := decodeMap(t, rec)
	if m["readOnly"] != true {
		t.Fatalf("expected readOnly=true, got %v", m)
	}
	settings := m["settings"].(map[string]any)
	if settings["clusterName"] != "omo-prod-east" || settings["isolationTier"] != "gvisor-hardened" {
		t.Fatalf("unexpected settings payload: %v", settings)
	}

	// No write route exists (PUT/PATCH/POST -> 405 method_not_allowed).
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		recW := doWave5Req(t, srv, admin, method, "/api/v1/platform/settings", map[string]any{"clusterName": "hacked"}, nil)
		if recW.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s /api/v1/platform/settings want 405, got %d", method, recW.Code)
		}
	}
}
