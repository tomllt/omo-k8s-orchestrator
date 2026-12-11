package main

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

// TestStartConfigFromEnvRequiresDatabaseURL is the acceptance test for the
// startup gate: a missing, empty or whitespace-only DATABASE_URL is a
// configuration error that names the variable, so the process can refuse to
// start instead of serving a permanently unready pod.
func TestStartConfigFromEnvRequiresDatabaseURL(t *testing.T) {
	cases := []struct {
		name  string
		setup func(t *testing.T)
	}{
		{name: "unset", setup: func(t *testing.T) { os.Unsetenv("DATABASE_URL") }},
		{name: "empty", setup: func(t *testing.T) { t.Setenv("DATABASE_URL", "") }},
		{name: "whitespace only", setup: func(t *testing.T) { t.Setenv("DATABASE_URL", " \t\n ") }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Set a valid value first so the unset case restores cleanly and
			// every case starts from the same baseline.
			t.Setenv("DATABASE_URL", "sqlite::memory:")
			tc.setup(t)

			cfg, err := startConfigFromEnv()
			if !errors.Is(err, errDatabaseURLUnset) {
				t.Fatalf("startConfigFromEnv() error = %v, want errDatabaseURLUnset", err)
			}
			if cfg != nil {
				t.Fatalf("startConfigFromEnv() config = %+v, want nil", cfg)
			}
			if msg := err.Error(); !strings.Contains(msg, "DATABASE_URL") {
				t.Fatalf("error %q does not name DATABASE_URL", msg)
			}
		})
	}
}

// TestStartConfigFromEnvProductionRequiresPostgres is the acceptance test for
// the production database gate: with ENVIRONMENT=production only the Postgres
// schemes may start, while every other environment keeps the existing sqlite:
// dispatch. A rejected DSN is a startup error that names both the environment
// and the offending scheme, and the two rejection cases stay distinct.
func TestStartConfigFromEnvProductionRequiresPostgres(t *testing.T) {
	t.Run("production rejects non-postgres schemes", func(t *testing.T) {
		cases := []struct {
			name   string
			dsn    string
			scheme string
		}{
			{name: "sqlite", dsn: "sqlite::memory:", scheme: "sqlite"},
			{name: "unsupported", dsn: "mysql://user:pass@127.0.0.1:3306/db", scheme: "mysql"},
		}
		rejected := make(map[string]string, len(cases))
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Setenv("ENVIRONMENT", "production")
				t.Setenv("DATABASE_URL", tc.dsn)

				cfg, err := startConfigFromEnv()
				if err == nil {
					t.Fatalf("startConfigFromEnv() = %+v, nil; want a startup error for production+%s", cfg, tc.scheme)
				}
				if cfg != nil {
					t.Fatalf("startConfigFromEnv() config = %+v, want nil for production+%s", cfg, tc.scheme)
				}
				if !errors.Is(err, errProductionRequiresPostgres) {
					t.Fatalf("startConfigFromEnv() error = %v, want errProductionRequiresPostgres", err)
				}
				if errors.Is(err, errDatabaseURLUnset) {
					t.Fatalf("startConfigFromEnv() error = %v, want a production-scheme error, not errDatabaseURLUnset", err)
				}
				msg := err.Error()
				if !strings.Contains(msg, "production") {
					t.Fatalf("error %q does not name the production environment", msg)
				}
				if !strings.Contains(msg, tc.scheme) {
					t.Fatalf("error %q does not name the %s scheme", msg, tc.scheme)
				}
				rejected[tc.name] = msg
			})
		}
		if rejected["sqlite"] == rejected["unsupported"] {
			t.Fatalf("production sqlite and unsupported-scheme errors are identical (%q), want distinct errors", rejected["sqlite"])
		}
	})

	t.Run("production accepts postgres schemes without dialing", func(t *testing.T) {
		t.Setenv("ENVIRONMENT", "production")
		// Production also requires a signing secret; supply one so this case
		// stays about the database scheme, not the JWT gate.
		t.Setenv("CONTROL_PLANE_JWT_SECRET", "postgres-scheme-case-signing-secret-0123456789")
		// Port 1 on loopback refuses connections, so an eager dial would fail
		// here; construction must stay lazy for /readyz to own reachability.
		for _, dsn := range []string{
			"postgres://user@127.0.0.1:1/db",
			"postgresql://user@127.0.0.1:1/db",
		} {
			t.Setenv("DATABASE_URL", dsn)

			cfg, err := startConfigFromEnv()
			if err != nil {
				t.Fatalf("startConfigFromEnv(%s) error = %v, want nil (unreachable is not a startup failure)", dsn, err)
			}
			if cfg == nil || cfg.ping == nil {
				t.Fatalf("startConfigFromEnv(%s) config = %+v, want a usable postgres probe", dsn, cfg)
			}
		}
	})

	t.Run("other environments keep sqlite dispatch", func(t *testing.T) {
		environments := []struct {
			name  string
			value string
		}{
			{name: "unset", value: ""},
			{name: "development", value: "development"},
			{name: "test", value: "test"},
		}
		for _, environment := range environments {
			t.Run(environment.name, func(t *testing.T) {
				t.Setenv("ENVIRONMENT", environment.value)
				t.Setenv("DATABASE_URL", "sqlite::memory:")

				cfg, err := startConfigFromEnv()
				if err != nil {
					t.Fatalf("startConfigFromEnv() error = %v, want nil for ENVIRONMENT=%q + sqlite:", err, environment.value)
				}
				if cfg == nil || cfg.ping == nil {
					t.Fatalf("startConfigFromEnv() config = %+v, want a usable sqlite probe", cfg)
				}
			})
		}
	})
}

// TestStartConfigFromEnvAcceptsWellFormedURLs pins the other half: a present,
// well-formed URL yields a usable config, and a well-formed but unreachable
// database is still a successful startup (reachability belongs to /readyz).
func TestStartConfigFromEnvAcceptsWellFormedURLs(t *testing.T) {
	// This test is about non-production environments; pin one so an
	// operator's exported ENVIRONMENT cannot change the outcome.
	t.Setenv("ENVIRONMENT", "development")

	t.Run("sqlite:", func(t *testing.T) {
		// An in-memory database needs no file, so the ping does not have to
		// race t.TempDir cleanup on platforms that lock open files.
		t.Setenv("DATABASE_URL", "sqlite::memory:")

		cfg, err := startConfigFromEnv()
		if err != nil {
			t.Fatalf("startConfigFromEnv() error = %v, want nil", err)
		}
		if cfg == nil {
			t.Fatal("startConfigFromEnv() config = nil, want a usable config")
		}
		if cfg.ping == nil {
			t.Fatal("startConfigFromEnv() ping = nil, want the sqlite probe")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := cfg.ping(ctx); err != nil {
			t.Fatalf("sqlite ping = %v, want nil", err)
		}
	})

	t.Run("postgres:// unreachable server still starts", func(t *testing.T) {
		t.Setenv("ENVIRONMENT", "development")
		t.Setenv("DATABASE_URL", "postgres://user:pass@127.0.0.1:1/db")

		cfg, err := startConfigFromEnv()
		if err != nil {
			t.Fatalf("startConfigFromEnv() error = %v, want nil (unreachable is not a startup failure)", err)
		}
		if cfg == nil || cfg.ping == nil {
			t.Fatalf("startConfigFromEnv() config = %+v, want a usable postgres probe", cfg)
		}
	})
}

// TestPlatformAdminAllowlistIsTrustedConfig pins the PLATFORM_ADMIN_USER_IDS
// contract: the platform role comes only from the signed deployment allowlist,
// blank entries are ignored, and an unset or blank variable authorizes nobody.
func TestPlatformAdminAllowlistIsTrustedConfig(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want map[string]bool
	}{
		{name: "unset", raw: "", want: nil},
		{name: "blank entries only", raw: " , \t, ", want: nil},
		{name: "one id", raw: "usr_admin", want: map[string]bool{"usr_admin": true}},
		{name: "trimmed list", raw: " usr_admin ,, usr_sre ", want: map[string]bool{"usr_admin": true, "usr_sre": true}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("DATABASE_URL", "sqlite::memory:")
			t.Setenv("PLATFORM_ADMIN_USER_IDS", tc.raw)

			cfg, err := startConfigFromEnv()
			if err != nil {
				t.Fatalf("startConfigFromEnv() error = %v, want nil", err)
			}
			if len(cfg.platformAdminIDs) != len(tc.want) {
				t.Fatalf("platformAdminIDs = %v, want %v", cfg.platformAdminIDs, tc.want)
			}
			for id := range tc.want {
				if !cfg.platformAdminIDs[id] {
					t.Fatalf("platformAdminIDs = %v, missing %q", cfg.platformAdminIDs, id)
				}
			}
		})
	}
}
