package main

import (
	"bytes"
	"errors"
	"os"
	"strings"
	"testing"
)

// TestStartConfigRequiresJWTSecretInProduction is the acceptance test for the
// JWT signing-secret gate: a production deployment must name a
// CONTROL_PLANE_JWT_SECRET of at least 32 bytes, and those exact bytes are
// what the control plane signs with. Any other environment keeps starting
// without the variable.
func TestStartConfigRequiresJWTSecretInProduction(t *testing.T) {
	const longSecret = "0123456789abcdef0123456789abcdef0123456789abcdef"
	if len(longSecret) < 32 {
		t.Fatalf("test secret is %d bytes, want at least 32", len(longSecret))
	}

	t.Run("production without the variable fails naming it", func(t *testing.T) {
		// A sqlite DSN would trip the production Postgres gate first, so the
		// secret check is reached through a scheme production accepts.
		t.Setenv("ENVIRONMENT", "production")
		t.Setenv("DATABASE_URL", "postgres://user@127.0.0.1:1/db")
		t.Setenv("CONTROL_PLANE_JWT_SECRET", "")

		cfg, err := startConfigFromEnv()
		if !errors.Is(err, errProductionRequiresJWTSecret) {
			t.Fatalf("startConfigFromEnv() = (%+v, %v), want errProductionRequiresJWTSecret", cfg, err)
		}
		if cfg != nil {
			t.Fatalf("startConfigFromEnv() config = %+v, want nil", cfg)
		}
		if msg := err.Error(); !strings.Contains(msg, "CONTROL_PLANE_JWT_SECRET") {
			t.Fatalf("error %q does not name CONTROL_PLANE_JWT_SECRET", msg)
		}
	})

	t.Run("production with a short value fails", func(t *testing.T) {
		t.Setenv("ENVIRONMENT", " production ")
		t.Setenv("DATABASE_URL", "postgres://user@127.0.0.1:1/db")
		t.Setenv("CONTROL_PLANE_JWT_SECRET", longSecret[:31])

		cfg, err := startConfigFromEnv()
		if !errors.Is(err, errProductionRequiresJWTSecret) {
			t.Fatalf("startConfigFromEnv() = (%+v, %v), want errProductionRequiresJWTSecret", cfg, err)
		}
	})

	t.Run("production with a long value carries the bytes", func(t *testing.T) {
		t.Setenv("ENVIRONMENT", "production")
		t.Setenv("DATABASE_URL", "postgres://user@127.0.0.1:1/db")
		t.Setenv("CONTROL_PLANE_JWT_SECRET", longSecret)

		cfg, err := startConfigFromEnv()
		if err != nil {
			t.Fatalf("startConfigFromEnv() error = %v, want nil", err)
		}
		if !cfg.production {
			t.Fatal("startConfigFromEnv() production = false, want true")
		}
		if !bytes.Equal(cfg.jwtSecret, []byte(longSecret)) {
			t.Fatalf("startConfigFromEnv() jwtSecret = %q, want the CONTROL_PLANE_JWT_SECRET bytes", cfg.jwtSecret)
		}
	})

	t.Run("non-production starts without the variable", func(t *testing.T) {
		t.Setenv("ENVIRONMENT", "")
		t.Setenv("DATABASE_URL", "sqlite::memory:")
		os.Unsetenv("CONTROL_PLANE_JWT_SECRET")

		cfg, err := startConfigFromEnv()
		if err != nil {
			t.Fatalf("startConfigFromEnv() error = %v, want nil", err)
		}
		if cfg.production {
			t.Fatal("startConfigFromEnv() production = true, want false")
		}
		if len(cfg.jwtSecret) != 0 {
			t.Fatalf("startConfigFromEnv() jwtSecret = %q, want empty", cfg.jwtSecret)
		}
	})
}
