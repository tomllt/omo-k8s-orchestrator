package authz_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/authz"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/testdb"
)

func seedAuthDB(t *testing.T) *testdb.DB {
	t.Helper()
	db := testdb.NewIsolated(t)
	migPath := filepath.Join("..", "..", "..", "db", "migrations", "sqlite", "0001_init.sql")
	if err := db.ApplyMigrationsFile(migPath); err != nil {
		t.Fatalf("apply migration: %v", err)
	}
	return db
}

func doAuthReq(h http.Handler, method, path, bearer string, body any) *httptest.ResponseRecorder {
	var rdr *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rdr = bytes.NewReader(b)
	} else {
		rdr = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, rdr)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	req.RemoteAddr = "203.0.113.10:12345"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// Task 43: users table stores Argon2id hash with salt/params; plaintext never stored.
func TestPasswordHashedArgon2id(t *testing.T) {
	db := seedAuthDB(t)
	const plain = "S3cur3-P@ssw0rd!"
	if err := authz.CreateUser(context.Background(), db.Handle, "u43", "u43@example.test", plain); err != nil {
		t.Fatalf("create user: %v", err)
	}
	var stored string
	if err := db.Handle.QueryRow(`SELECT password_hash FROM users WHERE id = 'u43'`).Scan(&stored); err != nil {
		t.Fatalf("read hash: %v", err)
	}
	if !strings.HasPrefix(stored, "$argon2id$") || strings.Contains(stored, plain) {
		t.Fatalf("stored password must be an argon2id hash without plaintext: %q", stored)
	}
	if !authz.VerifyPassword(plain, stored) || authz.VerifyPassword("wrong", stored) {
		t.Fatal("VerifyPassword mismatch")
	}
	if err := authz.UpdatePassword(context.Background(), db.Handle, "u43", "N3w-P@ss!"); err != nil {
		t.Fatalf("update password: %v", err)
	}
	_ = db.Handle.QueryRow(`SELECT password_hash FROM users WHERE id = 'u43'`).Scan(&stored)
	if !strings.HasPrefix(stored, "$argon2id$") || !authz.VerifyPassword("N3w-P@ss!", stored) {
		t.Fatal("updated password must be a valid argon2id hash")
	}
}

// Task 132: login issues short-lived JWT (sub, role, exp, jti) + refresh token; wrong password & unknown email return identical 401.
func TestLoginIssuesShortLivedJWT(t *testing.T) {
	db := seedAuthDB(t)
	_ = authz.CreateUser(context.Background(), db.Handle, "u132", "u132@example.test", "pass132")
	svc, err := authz.NewService(db.Handle, authz.Config{AccessTTL: 10 * time.Minute})
	if err != nil {
		t.Fatalf("NewService() error = %v, want nil", err)
	}
	mux := svc.ServeAuthMux(nil)

	rrBadPass := doAuthReq(mux, http.MethodPost, "/api/v1/auth/login", "", map[string]string{"email": "u132@example.test", "password": "wrong"})
	rrUnknown := doAuthReq(mux, http.MethodPost, "/api/v1/auth/login", "", map[string]string{"email": "nobody@example.test", "password": "wrong"})
	if rrBadPass.Code != http.StatusUnauthorized || rrUnknown.Code != http.StatusUnauthorized || rrBadPass.Body.String() != rrUnknown.Body.String() {
		t.Fatalf("wrong password and unknown email must return identical 401: %d %s vs %d %s",
			rrBadPass.Code, rrBadPass.Body.String(), rrUnknown.Code, rrUnknown.Body.String())
	}

	rrOK := doAuthReq(mux, http.MethodPost, "/api/v1/auth/login", "", map[string]string{"email": "u132@example.test", "password": "pass132"})
	if rrOK.Code != http.StatusOK {
		t.Fatalf("login failed: %d %s", rrOK.Code, rrOK.Body.String())
	}
	var out struct {
		AccessToken  string `json:"accessToken"`
		RefreshToken string `json:"refreshToken"`
		ExpiresAt    string `json:"expiresAt"`
	}
	_ = json.Unmarshal(rrOK.Body.Bytes(), &out)
	claims, err := svc.VerifyJWT(out.AccessToken)
	if err != nil {
		t.Fatalf("verify issued JWT: %v", err)
	}
	if claims.Sub != "u132" || claims.Role != "member" || claims.JTI == "" || out.RefreshToken == "" {
		t.Fatalf("incomplete claims/tokens: %+v", claims)
	}
	if time.Unix(claims.EXP, 0).Sub(time.Unix(claims.IAT, 0)) > 15*time.Minute {
		t.Fatal("access token lifetime must be short-lived")
	}
}

// Task 133: refresh rotates token; replaying old refresh token returns 401.
func TestRefreshRotation(t *testing.T) {
	db := seedAuthDB(t)
	_ = authz.CreateUser(context.Background(), db.Handle, "u133", "u133@example.test", "pass133")
	svc, err := authz.NewService(db.Handle, authz.Config{})
	if err != nil {
		t.Fatalf("NewService() error = %v, want nil", err)
	}
	mux := svc.ServeAuthMux(nil)

	rrLogin := doAuthReq(mux, http.MethodPost, "/api/v1/auth/login", "", map[string]string{"email": "u133@example.test", "password": "pass133"})
	var loginOut struct {
		RefreshToken string `json:"refreshToken"`
	}
	_ = json.Unmarshal(rrLogin.Body.Bytes(), &loginOut)

	rr1 := doAuthReq(mux, http.MethodPost, "/api/v1/auth/refresh", "", map[string]string{"refreshToken": loginOut.RefreshToken})
	if rr1.Code != http.StatusOK {
		t.Fatalf("first refresh failed: %d", rr1.Code)
	}
	// Replay old refresh token -> 401.
	rr2 := doAuthReq(mux, http.MethodPost, "/api/v1/auth/refresh", "", map[string]string{"refreshToken": loginOut.RefreshToken})
	if rr2.Code != http.StatusUnauthorized {
		t.Fatalf("a replayed refresh token must be rejected with 401, got %d", rr2.Code)
	}
}

// Task 180: logout revokes current jti so subsequent requests with the same access token are rejected.
func TestLogoutRevokes(t *testing.T) {
	db := seedAuthDB(t)
	_ = authz.CreateUser(context.Background(), db.Handle, "u180", "u180@example.test", "pass180")
	svc, err := authz.NewService(db.Handle, authz.Config{})
	if err != nil {
		t.Fatalf("NewService() error = %v, want nil", err)
	}
	mux := svc.ServeAuthMux(nil)

	rrLogin := doAuthReq(mux, http.MethodPost, "/api/v1/auth/login", "", map[string]string{"email": "u180@example.test", "password": "pass180"})
	var loginOut struct {
		AccessToken string `json:"accessToken"`
	}
	_ = json.Unmarshal(rrLogin.Body.Bytes(), &loginOut)

	rrLogout := doAuthReq(mux, http.MethodPost, "/api/v1/auth/logout", loginOut.AccessToken, nil)
	if rrLogout.Code != http.StatusOK {
		t.Fatalf("logout failed: %d", rrLogout.Code)
	}
	rrMe := doAuthReq(mux, http.MethodGet, "/api/v1/auth/me", loginOut.AccessToken, nil)
	if rrMe.Code != http.StatusUnauthorized {
		t.Fatalf("a logged-out access token must be rejected with 401, got %d", rrMe.Code)
	}
}

// Task 181: GET /api/v1/auth/me returns principal and roles only, zero secrets/tokens.
func TestMe(t *testing.T) {
	db := seedAuthDB(t)
	_ = authz.CreateUser(context.Background(), db.Handle, "u181", "u181@example.test", "pass181")
	svc, err := authz.NewService(db.Handle, authz.Config{PlatformAdminIDs: map[string]bool{"u181": true}})
	if err != nil {
		t.Fatalf("NewService() error = %v, want nil", err)
	}
	mux := svc.ServeAuthMux(nil)

	rrLogin := doAuthReq(mux, http.MethodPost, "/api/v1/auth/login", "", map[string]string{"email": "u181@example.test", "password": "pass181"})
	var loginOut struct {
		AccessToken string `json:"accessToken"`
	}
	_ = json.Unmarshal(rrLogin.Body.Bytes(), &loginOut)

	rrMe := doAuthReq(mux, http.MethodGet, "/api/v1/auth/me", loginOut.AccessToken, nil)
	if rrMe.Code != http.StatusOK {
		t.Fatalf("me failed: %d", rrMe.Code)
	}
	body := rrMe.Body.String()
	if !strings.Contains(body, `"userId":"u181"`) || !strings.Contains(body, `"role":"platform_admin"`) {
		t.Fatalf("the me endpoint must return the principal and roles only: %s", body)
	}
	if strings.Contains(body, "argon2id") || strings.Contains(body, "pass181") || strings.Contains(body, "accessToken") {
		t.Fatalf("me endpoint leaked secret/token material: %s", body)
	}
}

// Task 134: middleware rejects tampered, expired, wrong-aud tokens, and enforces auth on all non-whitelisted routes.
func TestMiddlewareRejects(t *testing.T) {
	db := seedAuthDB(t)
	_ = authz.CreateUser(context.Background(), db.Handle, "u134", "u134@example.test", "pass134")
	svc, err := authz.NewService(db.Handle, authz.Config{})
	if err != nil {
		t.Fatalf("NewService() error = %v, want nil", err)
	}
	protected := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		actor, _ := authz.ActorFrom(r.Context())
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok:" + actor.UserID))
	})
	mux := svc.ServeAuthMux(protected)

	// Unauthenticated protected route -> 401.
	if rr := doAuthReq(mux, http.MethodGet, "/api/v1/projects", "", nil); rr.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous /api/v1/projects got %d, want 401", rr.Code)
	}
	// Healthz whitelisted -> 200.
	if rr := doAuthReq(mux, http.MethodGet, "/healthz", "", nil); rr.Code != http.StatusOK {
		t.Fatalf("/healthz got %d, want 200", rr.Code)
	}

	rrLogin := doAuthReq(mux, http.MethodPost, "/api/v1/auth/login", "", map[string]string{"email": "u134@example.test", "password": "pass134"})
	var loginOut struct {
		AccessToken string `json:"accessToken"`
	}
	_ = json.Unmarshal(rrLogin.Body.Bytes(), &loginOut)

	// Tampered signature -> 401.
	tampered := loginOut.AccessToken + "x"
	if rr := doAuthReq(mux, http.MethodGet, "/api/v1/projects", tampered, nil); rr.Code != http.StatusUnauthorized {
		t.Fatalf("a tampered token must be rejected, got %d", rr.Code)
	}
	// Valid token -> 200 with injected actor.
	rrOK := doAuthReq(mux, http.MethodGet, "/api/v1/projects", loginOut.AccessToken, nil)
	if rrOK.Code != http.StatusOK || rrOK.Body.String() != "ok:u134" {
		t.Fatalf("valid token got %d %q", rrOK.Code, rrOK.Body.String())
	}
}

// Task 135: repeated login failures are audited (no plaintext) and rate limited with 429; success resets counter.
func TestLoginRateLimit(t *testing.T) {
	db := seedAuthDB(t)
	_ = authz.CreateUser(context.Background(), db.Handle, "u135", "u135@example.test", "pass135")
	svc, err := authz.NewService(db.Handle, authz.Config{MaxFailures: 3})
	if err != nil {
		t.Fatalf("NewService() error = %v, want nil", err)
	}
	mux := svc.ServeAuthMux(nil)

	for i := 0; i < 3; i++ {
		rr := doAuthReq(mux, http.MethodPost, "/api/v1/auth/login", "", map[string]string{"email": "u135@example.test", "password": "WRONG_PLAIN_SECRET"})
		if rr.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d got %d, want 401", i+1, rr.Code)
		}
	}
	// 4th attempt hits rate limit -> 429.
	rr4 := doAuthReq(mux, http.MethodPost, "/api/v1/auth/login", "", map[string]string{"email": "u135@example.test", "password": "WRONG_PLAIN_SECRET"})
	if rr4.Code != http.StatusTooManyRequests {
		t.Fatalf("repeated failures must be rate limited with 429, got %d", rr4.Code)
	}

	var auditCount int
	var detail string
	_ = db.Handle.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action = 'auth_login_failed'`).Scan(&auditCount)
	_ = db.Handle.QueryRow(`SELECT detail FROM audit_log WHERE action = 'auth_login_failed' LIMIT 1`).Scan(&detail)
	if auditCount < 4 || strings.Contains(detail, "WRONG_PLAIN_SECRET") {
		t.Fatalf("audit count=%d detail=%s (must not contain plaintext password)", auditCount, detail)
	}
}

func TestLoginRateLimitProxyPolicy(t *testing.T) {
	db := seedAuthDB(t)
	type request struct {
		peer      string
		forwarded []string
		want      int
	}
	for _, tc := range []struct {
		name     string
		trusted  bool
		requests []request
	}{
		{"direct", false, []request{
			{"203.0.113.10:12345", nil, http.StatusUnauthorized},
			{"203.0.113.10:12345", []string{"198.51.100.1"}, http.StatusTooManyRequests},
			{"203.0.113.10:12346", nil, http.StatusTooManyRequests},
			{"203.0.113.10", nil, http.StatusTooManyRequests},
		}},
		{"trusted", true, []request{
			{"203.0.113.10:12345", []string{"192.0.2.1, 198.51.100.1"}, http.StatusUnauthorized},
			{"203.0.113.10:12345", []string{"192.0.2.1", "198.51.100.2"}, http.StatusUnauthorized},
			{"203.0.113.10:12345", []string{"198.51.100.1"}, http.StatusTooManyRequests},
			{"203.0.113.10:12345", nil, http.StatusUnauthorized},
			{"203.0.113.10:12346", []string{"192.0.2.1, invalid"}, http.StatusTooManyRequests},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, err := authz.NewService(db.Handle, authz.Config{TrustedProxy: tc.trusted, MaxFailures: 1, Now: func() time.Time {
				return time.Unix(1700000000, 0)
			}})
			if err != nil {
				t.Fatal(err)
			}
			for i, input := range tc.requests {
				req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login",
					strings.NewReader(`{"email":"rate-limit@example.test","password":"wrong"}`))
				req.RemoteAddr = input.peer
				for _, value := range input.forwarded {
					req.Header.Add("X-Forwarded-For", value)
				}
				rec := httptest.NewRecorder()
				svc.HandleLogin(rec, req)
				if rec.Code != input.want {
					t.Errorf("request %d got %d, want %d", i+1, rec.Code, input.want)
				}
			}
		})
	}
}

// Task 136: 401 carries WWW-Authenticate: Bearer; 403 returns forbidden without resource leakage.
func TestAuthErrorSemantics(t *testing.T) {
	db := seedAuthDB(t)
	_ = authz.CreateUser(context.Background(), db.Handle, "u136", "u136@example.test", "pass136")
	svc, err := authz.NewService(db.Handle, authz.Config{})
	if err != nil {
		t.Fatalf("NewService() error = %v, want nil", err)
	}
	adminOnly := authz.RequireAdmin(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"secretCluster":"prod-1"}`))
	}))
	mux := svc.ServeAuthMux(adminOnly)

	// 401 carries WWW-Authenticate: Bearer.
	rr401 := doAuthReq(mux, http.MethodGet, "/api/v1/platform/settings", "", nil)
	if rr401.Code != http.StatusUnauthorized || !strings.HasPrefix(rr401.Header().Get("WWW-Authenticate"), "Bearer") {
		t.Fatalf("401 responses must carry a WWW-Authenticate header: code=%d hdr=%q", rr401.Code, rr401.Header().Get("WWW-Authenticate"))
	}

	// Authenticated non-admin -> 403 forbidden without leaking resource.
	rrLogin := doAuthReq(mux, http.MethodPost, "/api/v1/auth/login", "", map[string]string{"email": "u136@example.test", "password": "pass136"})
	var loginOut struct {
		AccessToken string `json:"accessToken"`
	}
	_ = json.Unmarshal(rrLogin.Body.Bytes(), &loginOut)

	rr403 := doAuthReq(mux, http.MethodGet, "/api/v1/platform/settings", loginOut.AccessToken, nil)
	if rr403.Code != http.StatusForbidden || strings.Contains(rr403.Body.String(), "prod-1") || !strings.Contains(rr403.Body.String(), `"forbidden"`) {
		t.Fatalf("expected 403 forbidden with no resource leak: code=%d body=%s", rr403.Code, rr403.Body.String())
	}
}
