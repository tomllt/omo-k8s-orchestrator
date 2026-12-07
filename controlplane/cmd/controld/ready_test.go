package main

import (
	"database/sql"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

// TestReadyz exercises the real router. The readiness dependency is injected
// as a ping function, so the test needs a real SQLite file but no network.
func TestReadyz(t *testing.T) {
	t.Run("live database answers 200", func(t *testing.T) {
		db, _ := openTempDB(t)
		router := newRouter(db.PingContext)

		rec := serve(t, router, http.MethodGet, "/readyz")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /readyz status = %d, want %d; body = %q", rec.Code, http.StatusOK, rec.Body.String())
		}
	})

	t.Run("closed database answers 503 without leaking the DSN", func(t *testing.T) {
		db, dsn := openTempDB(t)
		if err := db.Close(); err != nil {
			t.Fatalf("close temp database: %v", err)
		}
		router := newRouter(db.PingContext)

		rec := serve(t, router, http.MethodGet, "/readyz")
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("GET /readyz status = %d, want %d; body = %q", rec.Code, http.StatusServiceUnavailable, rec.Body.String())
		}
		body := rec.Body.String()
		if strings.Contains(body, dsn) || strings.Contains(body, "ready.db") || strings.Contains(body, "sqlite") {
			t.Fatalf("GET /readyz body leaks the database DSN: %q", body)
		}
	})
}

// openTempDB creates a real SQLite database file under t.TempDir and returns
// the handle plus the DSN it was opened with.
func openTempDB(t *testing.T) (*sql.DB, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "ready.db")
	dsn := "file:" + filepath.ToSlash(path) + "?mode=rwc"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		t.Fatalf("open temp sqlite %q: %v", path, err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db, dsn
}
