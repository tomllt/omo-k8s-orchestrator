package authz_test

import (
	"errors"
	"testing"
	"time"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/authz"
)

// TestNewServiceRejectsEmptySecretInProduction pins the signing-secret gate:
// a service configured to require a secret must refuse to start without one
// instead of silently falling back to the development literal baked into the
// source. Outside that mode the development fallback keeps working, so a
// bare service can still sign and verify tokens in unit tests.
func TestNewServiceRejectsEmptySecretInProduction(t *testing.T) {
	db := seedAuthDB(t)

	svc, err := authz.NewService(db.Handle, authz.Config{RequireSecret: true})
	if !errors.Is(err, authz.ErrSigningSecretRequired) {
		t.Fatalf("NewService(RequireSecret, no secret) = (%v, %v), want ErrSigningSecretRequired", svc, err)
	}
	if svc != nil {
		t.Fatal("NewService(RequireSecret, no secret) returned a service, want nil")
	}

	svc, err = authz.NewService(db.Handle, authz.Config{AccessTTL: time.Minute})
	if err != nil {
		t.Fatalf("NewService(dev fallback) error = %v, want nil", err)
	}
	now := time.Now().UTC()
	token, err := svc.SignJWT(authz.Claims{
		Sub: "u1", Iss: "omo-controlplane", Aud: "omo-api", JTI: "jti_1",
		IAT: now.Unix(), NBF: now.Unix(), EXP: now.Add(time.Minute).Unix(),
	})
	if err != nil {
		t.Fatalf("SignJWT with dev fallback error = %v, want nil", err)
	}
	if _, err := svc.VerifyJWT(token); err != nil {
		t.Fatalf("VerifyJWT of a token signed with the dev fallback error = %v, want nil", err)
	}
}

// TestNewServiceRejectsShortSecret pins the minimum key length: under
// RequireSecret a secret shorter than MinSigningSecretBytes is refused and one
// of exactly that length is accepted.
func TestNewServiceRejectsShortSecret(t *testing.T) {
	if authz.MinSigningSecretBytes != 32 {
		t.Fatalf("MinSigningSecretBytes = %d, want 32", authz.MinSigningSecretBytes)
	}
	db := seedAuthDB(t)
	secret := make([]byte, authz.MinSigningSecretBytes)
	for i := range secret {
		secret[i] = byte('a' + i%26)
	}

	for _, n := range []int{1, authz.MinSigningSecretBytes - 1} {
		svc, err := authz.NewService(db.Handle, authz.Config{RequireSecret: true, SigningSecret: secret[:n]})
		if !errors.Is(err, authz.ErrSigningSecretTooShort) {
			t.Fatalf("NewService(RequireSecret, %d-byte secret) = (%v, %v), want ErrSigningSecretTooShort", n, svc, err)
		}
		if svc != nil {
			t.Fatalf("NewService(RequireSecret, %d-byte secret) returned a service, want nil", n)
		}
	}

	svc, err := authz.NewService(db.Handle, authz.Config{RequireSecret: true, SigningSecret: secret})
	if err != nil {
		t.Fatalf("NewService(RequireSecret, %d-byte secret) error = %v, want nil", len(secret), err)
	}
	if svc == nil {
		t.Fatalf("NewService(RequireSecret, %d-byte secret) = nil service, want a service", len(secret))
	}
}
