package authz_test

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/authz"
)

type tokenPair struct {
	AccessToken  string `json:"accessToken"`
	RefreshToken string `json:"refreshToken"`
}

func loginFor(t *testing.T, h http.Handler, email, password string) tokenPair {
	t.Helper()
	rr := doAuthReq(h, http.MethodPost, "/api/v1/auth/login", "", map[string]string{"email": email, "password": password})
	if rr.Code != http.StatusOK {
		t.Fatalf("login failed: %d %s", rr.Code, rr.Body.String())
	}
	var out tokenPair
	if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode login response: %v", err)
	}
	if out.AccessToken == "" || out.RefreshToken == "" {
		t.Fatal("login returned an incomplete token pair")
	}
	return out
}

func refreshWith(h http.Handler, refreshToken string) *httptest.ResponseRecorder {
	return doAuthReq(h, http.MethodPost, "/api/v1/auth/refresh", "", map[string]string{"refreshToken": refreshToken})
}

// H3: refresh tokens live in users.refresh_token_* so a token issued by one
// process is honoured by another process over the same database.
func TestRefreshSurvivesRestart(t *testing.T) {
	db := seedAuthDB(t)
	if err := authz.CreateUser(context.Background(), db.Handle, "u_h3_a", "u_h3_a@example.test", "pass-h3"); err != nil {
		t.Fatal(err)
	}
	secret := []byte("h3-shared-signing-secret-0123456789")
	svcA, err := authz.NewService(db.Handle, authz.Config{SigningSecret: secret})
	if err != nil {
		t.Fatalf("NewService(A) error = %v", err)
	}
	pair := loginFor(t, svcA.ServeAuthMux(nil), "u_h3_a@example.test", "pass-h3")

	svcB, err := authz.NewService(db.Handle, authz.Config{SigningSecret: secret})
	if err != nil {
		t.Fatalf("NewService(B) error = %v", err)
	}
	rr := refreshWith(svcB.ServeAuthMux(nil), pair.RefreshToken)
	if rr.Code != http.StatusOK {
		t.Fatalf("refresh through a second service instance got %d, want 200: %s", rr.Code, rr.Body.String())
	}
	var out tokenPair
	if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode refresh response: %v", err)
	}
	claims, err := svcB.VerifyJWT(out.AccessToken)
	if err != nil {
		t.Fatalf("access token issued by B does not verify: %v", err)
	}
	if claims.Sub != "u_h3_a" || claims.Email != "u_h3_a@example.test" {
		t.Fatal("refresh changed the access token identity")
	}
}

// H3: a refresh token past refresh_token_expires_at is rejected and cleared
// from the row; the clock is injected so no real time passes.
func TestRefreshTokenExpires(t *testing.T) {
	db := seedAuthDB(t)
	if err := authz.CreateUser(context.Background(), db.Handle, "u_h3_exp", "u_h3_exp@example.test", "pass-h3"); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	svc, err := authz.NewService(db.Handle, authz.Config{RefreshTTL: 50 * time.Millisecond, Now: clock})
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}
	mux := svc.ServeAuthMux(nil)
	pair := loginFor(t, mux, "u_h3_exp@example.test", "pass-h3")

	now = now.Add(60 * time.Millisecond)
	rr := refreshWith(mux, pair.RefreshToken)
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("an expired refresh token got %d, want 401: %s", rr.Code, rr.Body.String())
	}
	var hash, sid, expiresAt, rotatedAt sql.NullString
	if err := db.Handle.QueryRow(`SELECT refresh_token_hash, refresh_token_sid, refresh_token_expires_at, refresh_token_rotated_at
		FROM users WHERE id = ?`, "u_h3_exp").Scan(&hash, &sid, &expiresAt, &rotatedAt); err != nil {
		t.Fatalf("read row: %v", err)
	}
	if hash.Valid || sid.Valid || expiresAt.Valid || rotatedAt.Valid {
		t.Fatal("an expired refresh session must clear all four refresh columns")
	}
}

// H3: a refresh token is single use; the rotated token that replaced it works once.
func TestRefreshRotationInvalidatesOldToken(t *testing.T) {
	db := seedAuthDB(t)
	if err := authz.CreateUser(context.Background(), db.Handle, "u_h3_rot", "u_h3_rot@example.test", "pass-h3"); err != nil {
		t.Fatal(err)
	}
	svc, err := authz.NewService(db.Handle, authz.Config{})
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}
	mux := svc.ServeAuthMux(nil)
	pair := loginFor(t, mux, "u_h3_rot@example.test", "pass-h3")

	rr1 := refreshWith(mux, pair.RefreshToken)
	if rr1.Code != http.StatusOK {
		t.Fatalf("first refresh got %d, want 200: %s", rr1.Code, rr1.Body.String())
	}
	var rotated tokenPair
	if err := json.Unmarshal(rr1.Body.Bytes(), &rotated); err != nil {
		t.Fatalf("decode refresh response: %v", err)
	}
	if rotated.RefreshToken == "" || rotated.RefreshToken == pair.RefreshToken {
		t.Fatal("refresh must rotate to a new refresh token")
	}
	if rr := refreshWith(mux, pair.RefreshToken); rr.Code != http.StatusUnauthorized {
		t.Fatalf("replayed original refresh token got %d, want 401", rr.Code)
	}
	if rr := refreshWith(mux, rotated.RefreshToken); rr.Code != http.StatusOK {
		t.Fatalf("rotated refresh token got %d, want 200: %s", rr.Code, rr.Body.String())
	}
	if rr := refreshWith(mux, rotated.RefreshToken); rr.Code != http.StatusUnauthorized {
		t.Fatalf("second use of rotated token got %d, want 401", rr.Code)
	}
}

// H3: logout clears the stored refresh token, so no instance will refresh with it.
func TestLogoutRevokesAcrossInstances(t *testing.T) {
	db := seedAuthDB(t)
	if err := authz.CreateUser(context.Background(), db.Handle, "u_h3_out", "u_h3_out@example.test", "pass-h3"); err != nil {
		t.Fatal(err)
	}
	secret := []byte("h3-shared-signing-secret-0123456789")
	svcA, err := authz.NewService(db.Handle, authz.Config{SigningSecret: secret})
	if err != nil {
		t.Fatalf("NewService(A) error = %v", err)
	}
	pair := loginFor(t, svcA.ServeAuthMux(nil), "u_h3_out@example.test", "pass-h3")
	svcB, err := authz.NewService(db.Handle, authz.Config{SigningSecret: secret})
	if err != nil {
		t.Fatalf("NewService(B) error = %v", err)
	}
	muxB := svcB.ServeAuthMux(nil)
	before := refreshWith(muxB, pair.RefreshToken)
	if before.Code != http.StatusOK {
		t.Fatalf("refresh before logout on another instance got %d, want 200", before.Code)
	}
	var rotated tokenPair
	if err := json.Unmarshal(before.Body.Bytes(), &rotated); err != nil || rotated.RefreshToken == "" {
		t.Fatalf("decode rotated refresh token: %v", err)
	}
	if rr := doAuthReq(svcA.ServeAuthMux(nil), http.MethodPost, "/api/v1/auth/logout", pair.AccessToken, nil); rr.Code != http.StatusOK {
		t.Fatalf("logout got %d, want 200", rr.Code)
	}
	if rr := refreshWith(muxB, rotated.RefreshToken); rr.Code != http.StatusUnauthorized {
		t.Fatalf("refresh after logout on another instance got %d, want 401", rr.Code)
	}
}

// H3: the users row holds only the SHA-256 of the refresh token, plus sid,
// expiry and rotation timestamps.
func TestRefreshTokenStoredHashed(t *testing.T) {
	db := seedAuthDB(t)
	if err := authz.CreateUser(context.Background(), db.Handle, "u_h3_hash", "u_h3_hash@example.test", "pass-h3"); err != nil {
		t.Fatal(err)
	}
	svc, err := authz.NewService(db.Handle, authz.Config{})
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}
	pair := loginFor(t, svc.ServeAuthMux(nil), "u_h3_hash@example.test", "pass-h3")

	var hash, sid, expiresAt, rotatedAt sql.NullString
	err = db.Handle.QueryRow(`SELECT refresh_token_hash, refresh_token_sid, refresh_token_expires_at, refresh_token_rotated_at
		FROM users WHERE id = 'u_h3_hash'`).Scan(&hash, &sid, &expiresAt, &rotatedAt)
	if err != nil {
		t.Fatalf("read row: %v", err)
	}
	sum := sha256.Sum256([]byte(pair.RefreshToken))
	want := hex.EncodeToString(sum[:])
	if hash.String != want {
		t.Fatalf("refresh_token_hash = %q, want sha256 %q", hash.String, want)
	}
	if pair.RefreshToken == hash.String {
		t.Fatal("refresh token stored in plaintext")
	}
	if !sid.Valid || sid.String == "" || !expiresAt.Valid || !rotatedAt.Valid {
		t.Fatalf("sid/expires_at/rotated_at must be set: sid=%v exp=%v rot=%v", sid, expiresAt, rotatedAt)
	}
	if _, err := time.Parse(time.RFC3339Nano, expiresAt.String); err != nil {
		t.Fatalf("refresh_token_expires_at %q is not RFC3339Nano: %v", expiresAt.String, err)
	}
}
