package main

import (
	"context"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestOpenDatabaseSelectsDriver is the acceptance test for DATABASE_URL
// scheme dispatch: the scheme picks the driver, construction never dials, and
// an unknown scheme is rejected with a message that names it.
func TestOpenDatabaseSelectsDriver(t *testing.T) {
	t.Run("sqlite: yields a working handle", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "controld.db")
		db, err := openDatabase("sqlite:" + path)
		if err != nil {
			t.Fatalf("openDatabase(sqlite:) = %v, want nil", err)
		}
		t.Cleanup(func() {
			if err := db.close(); err != nil {
				t.Errorf("close sqlite database: %v", err)
			}
		})
		if got, want := db.driver, "sqlite"; got != want {
			t.Fatalf("driver = %q, want %q", got, want)
		}

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := db.ping(ctx); err != nil {
			t.Fatalf("sqlite ping = %v, want nil", err)
		}
	})

	// The serving process writes through the dispatcher while API reads run on
	// other pooled connections. Pin the connection pragmas that keep that safe:
	// the default journal and lock behaviour answers SQLITE_BUSY immediately
	// instead of waiting, and foreign keys are disabled by default in SQLite.
	t.Run("sqlite: connection pragmas serve concurrent requests", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "pragmas.db")
		db, err := openDatabase("sqlite:" + path)
		if err != nil {
			t.Fatalf("openDatabase(sqlite:) = %v, want nil", err)
		}
		t.Cleanup(func() { _ = db.close() })

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		var busy, foreignKeys int
		if err := db.db.QueryRowContext(ctx, `PRAGMA busy_timeout`).Scan(&busy); err != nil {
			t.Fatalf("read busy_timeout: %v", err)
		}
		if busy != 5000 {
			t.Fatalf("busy_timeout = %d, want 5000 so a second writer waits instead of failing", busy)
		}
		if err := db.db.QueryRowContext(ctx, `PRAGMA foreign_keys`).Scan(&foreignKeys); err != nil {
			t.Fatalf("read foreign_keys: %v", err)
		}
		if foreignKeys != 1 {
			t.Fatalf("foreign_keys = %d, want 1 so the signed constraints are enforced", foreignKeys)
		}
		var journal string
		if err := db.db.QueryRowContext(ctx, `PRAGMA journal_mode`).Scan(&journal); err != nil {
			t.Fatalf("read journal_mode: %v", err)
		}
		if journal != "wal" {
			t.Fatalf("journal_mode = %q, want wal so readers do not block on the writer", journal)
		}
	})

	t.Run("postgres schemes construct without a server", func(t *testing.T) {
		dsns := []string{
			"postgres://user:pass@127.0.0.1:1/db",
			"postgresql://user:pass@127.0.0.1:1/db",
		}
		for _, dsn := range dsns {
			db, err := openDatabase(dsn)
			if err != nil {
				t.Fatalf("openDatabase(%s) = %v, want nil (construction must not dial)", dsn, err)
			}
			if got, want := db.driver, "postgres"; got != want {
				t.Fatalf("%s driver = %q, want %q", dsn, got, want)
			}
			if err := db.close(); err != nil {
				t.Fatalf("close postgres pool: %v", err)
			}
		}
	})

	t.Run("unknown scheme is rejected by name", func(t *testing.T) {
		_, err := openDatabase("mysql://user:pass@127.0.0.1:3306/db")
		if err == nil {
			t.Fatal("openDatabase(mysql://...) = nil error, want unsupported-scheme error")
		}
		if !strings.Contains(err.Error(), "mysql") {
			t.Fatalf("error %q does not name the mysql scheme", err)
		}
	})
}

// TestReadyzUnreachablePostgres pins the readiness half of scheme dispatch: a
// Postgres pool can be constructed while the server is down, and /readyz
// reports 503 rather than failing startup. Port 1 on loopback refuses
// connections, so no real Postgres is needed.
func TestReadyzUnreachablePostgres(t *testing.T) {
	router := newRouter(readinessPing("postgres://user:pass@127.0.0.1:1/db"))

	rec := serve(t, router, http.MethodGet, "/readyz")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("GET /readyz status = %d, want %d; body = %q", rec.Code, http.StatusServiceUnavailable, rec.Body.String())
	}
	if body := rec.Body.String(); body != "not ready" {
		t.Fatalf("GET /readyz body = %q, want %q", body, "not ready")
	}
}
