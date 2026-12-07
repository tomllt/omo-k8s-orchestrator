// Package testdb provides per-test SQLite databases for the Go control plane
// test suite.
//
// The fixture is configured exclusively through TEST_DATABASE_URL:
//
//	TEST_DATABASE_URL=sqlite:<path>
//
// Each isolated test gets a fresh temporary database file next to <path>; the
// file (and its -wal/-shm companions) is removed at teardown. A missing or
// blank TEST_DATABASE_URL fails loudly; there is no hardcoded connection
// string and no in-memory fallback.
//
// Task 3 applies the authoritative SQLite migration through the hook:
//
//	db := testdb.NewIsolated(t)
//	if err := db.ApplyMigrationsFile("db/migrations/sqlite/0001_init.sql"); err != nil {
//	    t.Fatal(err)
//	}
//
// Postgres schema mode is deferred to task 4b.
package testdb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

// EnvVar is the only environment variable this package reads.
const EnvVar = "TEST_DATABASE_URL"

// ErrMissingEnv is returned when TEST_DATABASE_URL is unset or blank.
var ErrMissingEnv = fmt.Errorf("%s is unset or empty", EnvVar)

// Config is the parsed TEST_DATABASE_URL.
type Config struct {
	// Raw is the trimmed TEST_DATABASE_URL.
	Raw string
	// SQLitePath is the path resolved from a sqlite: URL.
	SQLitePath string
}

// LoadConfig parses TEST_DATABASE_URL. Every error names the variable, and a
// missing or blank value is an error rather than a default.
func LoadConfig() (Config, error) {
	raw := strings.TrimSpace(os.Getenv(EnvVar))
	if raw == "" {
		return Config{}, ErrMissingEnv
	}
	return ParseConfig(raw)
}

// ParseConfig parses a sqlite:<path> spec. Postgres is deferred to task 4b and
// is rejected explicitly instead of being silently treated as SQLite.
func ParseConfig(raw string) (Config, error) {
	spec := strings.TrimSpace(raw)
	if spec == "" {
		return Config{}, ErrMissingEnv
	}
	if !strings.HasPrefix(strings.ToLower(spec), "sqlite:") {
		scheme := spec
		if i := strings.IndexByte(spec, ':'); i >= 0 {
			scheme = spec[:i+1]
		}
		return Config{}, fmt.Errorf("%s must be a sqlite: path (got %q); Postgres support is deferred to task 4b", EnvVar, scheme)
	}
	path := spec[len("sqlite:"):]
	if strings.HasPrefix(path, "//") {
		path = path[2:]
	}
	if path == "" {
		return Config{}, fmt.Errorf("%s has an empty sqlite: path", EnvVar)
	}
	return Config{Raw: spec, SQLitePath: path}, nil
}

// DB is one isolated test database.
type DB struct {
	// Name is the SQLite file path for this test.
	Name string
	// Handle is the database/sql handle for the isolated file.
	Handle *sql.DB
}

// Ping verifies the connection with the same SELECT 1 the db-test script uses.
func (d *DB) Ping() error {
	if d == nil || d.Handle == nil {
		return errors.New("testdb: database is not open")
	}
	var one int
	if err := d.Handle.QueryRow("SELECT 1").Scan(&one); err != nil {
		return err
	}
	if one != 1 {
		return fmt.Errorf("testdb: SELECT 1 returned %d", one)
	}
	return nil
}

// ApplyMigrationsFile applies a SQLite migration file inside the isolated
// database. This is the task 3 hook.
func (d *DB) ApplyMigrationsFile(path string) error {
	script, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("testdb: read migrations %q: %w", path, err)
	}
	return d.ApplyMigrationsSQL(string(script))
}

// ApplyMigrationsSQL applies a DDL script inside the isolated database.
func (d *DB) ApplyMigrationsSQL(script string) error {
	if d == nil || d.Handle == nil {
		return errors.New("testdb: database is not open")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if _, err := d.Handle.ExecContext(ctx, script); err != nil {
		return fmt.Errorf("testdb: apply migrations: %w", err)
	}
	return nil
}

// Close releases the connection pool. File teardown is registered by
// NewIsolated and runs at test cleanup, after Close.
func (d *DB) Close() error {
	if d == nil || d.Handle == nil {
		return nil
	}
	return d.Handle.Close()
}

// Open connects to the configured SQLite file without creating an isolation
// unit. It is for connectivity and parsing checks; tests that create tables
// must use NewIsolated.
func Open(t testing.TB) *DB {
	t.Helper()
	cfg, err := LoadConfig()
	if err != nil {
		failConfig(t, err)
	}
	if err := ensureDirFor(cfg.SQLitePath); err != nil {
		t.Fatalf("testdb: %v", err)
	}
	handle, err := openSQLite(cfg.SQLitePath)
	if err != nil {
		t.Fatalf("testdb: open %s sqlite file %q: %v", EnvVar, cfg.SQLitePath, err)
	}
	t.Cleanup(func() { _ = handle.Close() })
	return &DB{Name: cfg.SQLitePath, Handle: handle}
}

// NewIsolated creates a fresh database file and registers its teardown. Tests
// that create tables, apply migrations or assert file isolation must use it.
func NewIsolated(t testing.TB) *DB {
	t.Helper()
	cfg, err := LoadConfig()
	if err != nil {
		failConfig(t, err)
	}

	dir := os.TempDir()
	if cfg.SQLitePath != ":memory:" {
		dir = filepath.Dir(cfg.SQLitePath)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("testdb: create sqlite directory %q: %v", dir, err)
	}
	path := filepath.Join(dir, newIdentity(t)+".sqlite")

	handle, err := openSQLite(path)
	if err != nil {
		t.Fatalf("testdb: open %s sqlite file %q: %v", EnvVar, path, err)
	}
	t.Cleanup(func() {
		if err := handle.Close(); err != nil {
			t.Errorf("testdb: close sqlite file %q: %v", path, err)
		}
		for _, p := range []string{path, path + "-wal", path + "-shm"} {
			if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
				t.Errorf("testdb: remove sqlite file %q: %v", p, err)
			}
		}
	})
	return &DB{Name: path, Handle: handle}
}

// FailMissingEnv turns ErrMissingEnv into a loud test failure. It is exported
// so subprocess tests can assert the same message from a child process.
func FailMissingEnv(t testing.TB) {
	t.Helper()
	t.Fatalf("testdb: %v; set %s to a sqlite: path", ErrMissingEnv, EnvVar)
}

// failConfig reports the real configuration problem: only a missing or blank
// TEST_DATABASE_URL is the missing-env failure, anything else keeps its own
// message (unsupported scheme, empty sqlite: path).
func failConfig(t testing.TB, err error) {
	t.Helper()
	if errors.Is(err, ErrMissingEnv) {
		FailMissingEnv(t)
	}
	t.Fatalf("testdb: %v", err)
}

func ensureDirFor(path string) error {
	if path == ":memory:" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create sqlite directory for %q: %w", path, err)
	}
	return nil
}

func openSQLite(path string) (*sql.DB, error) {
	dsn := "file:" + filepath.ToSlash(path) +
		"?mode=rwc&_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)"
	if path == ":memory:" {
		dsn = "file::memory:?cache=shared&_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)"
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// One connection keeps per-connection pragmas deterministic and avoids
	// SQLite writer contention in a single test.
	db.SetMaxOpenConns(1)
	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

var (
	identityCounter  uint64
	identityCounterM sync.Mutex
)

// newIdentity returns a unique identifier that is safe as a SQLite file name
// and includes the sanitised test name so evidence shows which test owned it.
func newIdentity(t testing.TB) string {
	t.Helper()
	identityCounterM.Lock()
	identityCounter++
	n := identityCounter
	identityCounterM.Unlock()

	suffix := fmt.Sprintf("_%d_%d", os.Getpid(), n)
	base := "t" + sanitizeName(t.Name())
	if max := 63 - len(suffix); len(base) > max {
		base = base[:max]
	}
	return base + suffix
}

var nonNameChars = regexp.MustCompile(`[^a-z0-9]+`)

func sanitizeName(name string) string {
	flat := nonNameChars.ReplaceAllString(strings.ToLower(name), "_")
	flat = strings.Trim(flat, "_")
	if flat != "" && flat[0] >= '0' && flat[0] <= '9' {
		flat = "t" + flat
	}
	return flat
}
