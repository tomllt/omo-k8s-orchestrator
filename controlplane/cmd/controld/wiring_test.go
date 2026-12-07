package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/authz"
	_ "modernc.org/sqlite"
)

// migPath is the authoritative SQLite DDL applied to every wiring-test
// database, so the login and API routes exercise the real schema.
var migPath = filepath.Join("..", "..", "..", "db", "migrations", "sqlite", "0001_init.sql")

// wiringTestDB opens a temp SQLite database, so the wired handlers run
// against a real driver; the authoritative DDL is applied by newControlPlane
// through startConfig.migrationsFile (a fresh temp file is always empty, so
// the non-idempotent script applies exactly once).
func wiringTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(filepath.Join(t.TempDir(), "wiring.db"))+"?mode=rwc")
	if err != nil {
		t.Fatalf("open temp sqlite: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// TestControlPlaneWiring is the acceptance test for the wired control plane:
// the auth service, the product API, the SSE stream and the internal worker
// endpoints are all served from one handler, in front of the real SQLite
// schema, instead of the bare health probe surface.
func TestControlPlaneWiring(t *testing.T) {
	db := wiringTestDB(t)

	// newControlPlane applies the DDL named by migrationsFile, so the plane is
	// wired before the user is seeded into the schema it created.
	handler, stop, err := newControlPlane(&startConfig{db: db, migrationsFile: migPath})
	if err != nil {
		t.Fatalf("newControlPlane() error = %v, want nil", err)
	}
	t.Cleanup(stop)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := authz.CreateUser(ctx, db, "usr_admin", "admin@example.test", "correct-horse-battery"); err != nil {
		t.Fatalf("seed admin user: %v", err)
	}

	t.Run("login answers 200 with a token", func(t *testing.T) {
		rec := doWiring(handler, http.MethodPost, "/api/v1/auth/login",
			`{"email":"admin@example.test","password":"correct-horse-battery"}`)
		if rec.Code != http.StatusOK {
			t.Fatalf("POST /api/v1/auth/login status = %d, want %d; body = %q",
				rec.Code, http.StatusOK, rec.Body.String())
		}
		var body struct {
			AccessToken string `json:"accessToken"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("login body is not JSON: %v; body = %q", err, rec.Body.String())
		}
		if body.AccessToken == "" {
			t.Fatal("login accessToken is empty, want a signed JWT")
		}
	})

	t.Run("projects without a token answers 401 unauthenticated", func(t *testing.T) {
		rec := doWiring(handler, http.MethodGet, "/api/v1/projects", "")
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("GET /api/v1/projects status = %d, want %d", rec.Code, http.StatusUnauthorized)
		}
		var body struct {
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("401 body is not JSON: %v; body = %q", err, rec.Body.String())
		}
		// The route is the real API: its error body carries the contract's
		// unauthenticated code, not the default 404 page.
		if body.Error.Code != "unauthenticated" {
			t.Fatalf("error.code = %q, want %q; body = %q", body.Error.Code, "unauthenticated", rec.Body.String())
		}
	})

	t.Run("task stream without a token answers 401", func(t *testing.T) {
		rec := doWiring(handler, http.MethodGet, "/api/v1/tasks/tsk_1/stream", "")
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("GET /api/v1/tasks/tsk_1/stream status = %d, want %d (SSE must be mounted behind auth, not 404)",
				rec.Code, http.StatusUnauthorized)
		}
	})

	t.Run("internal observations without worker identity answers 401", func(t *testing.T) {
		rec := doWiring(handler, http.MethodPost, "/internal/attempts/att_1/observations", "{}")
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("POST /internal/attempts/att_1/observations status = %d, want %d",
				rec.Code, http.StatusUnauthorized)
		}
	})
}

// TestControlPlaneAutoMigrateIsIdempotent pins the restart path: the signed
// DDL is not idempotent, so a second wiring against the same database must
// detect the existing schema and skip the script instead of failing startup.
func TestControlPlaneAutoMigrateIsIdempotent(t *testing.T) {
	db := wiringTestDB(t)
	cfg := &startConfig{db: db, driver: "sqlite", migrationsFile: migPath}

	_, stop, err := newControlPlane(cfg)
	if err != nil {
		t.Fatalf("first newControlPlane() error = %v, want nil", err)
	}
	stop()

	if _, stop, err = newControlPlane(cfg); err != nil {
		t.Fatalf("second newControlPlane() error = %v, want nil (schema already present must be skipped)", err)
	}
	stop()
}

// TestControlPlaneWithoutDatabase pins the startup gate: a config with no
// database handle cannot serve the product API, so wiring fails loudly
// instead of serving a permanently broken surface.
func TestControlPlaneWithoutDatabase(t *testing.T) {
	_, _, err := newControlPlane(&startConfig{})
	if err == nil {
		t.Fatal("newControlPlane(no db) = nil error, want a startup error")
	}
	if want := "no database handle"; !strings.Contains(err.Error(), want) {
		t.Fatalf("error %q does not name the missing database handle", err.Error())
	}
}

// TestStopWaitsForLoops pins the background-loop lifecycle: stop cancels the
// loops' context and waits for both goroutines before returning.
func TestStopWaitsForLoops(t *testing.T) {
	stop := startBackgroundLoops(wiringTestDB(t))
	done := make(chan struct{})
	go func() {
		stop()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("stop did not wait for the background loops to exit")
	}
}

// doWiring issues one request against the wired handler, carrying body as the
// JSON request body when it is not empty.
func doWiring(h http.Handler, method, target, body string) *httptest.ResponseRecorder {
	var rdr *bytes.Reader
	if body != "" {
		rdr = bytes.NewReader([]byte(body))
	} else {
		rdr = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, target, rdr)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}
