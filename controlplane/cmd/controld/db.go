package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/pgcompat"
	_ "modernc.org/sqlite"
)

// pinger reports whether the database answers. It is a func value so the
// router takes no concrete driver and tests inject a real temp file without
// any network.
type pinger func(ctx context.Context) error

// dbHandle is the driver selected from DATABASE_URL. driver records which
// scheme won, db is the shared *sql.DB the product API, the SSE stream and
// the internal worker endpoints all read through, ping is the dependency
// /readyz probes, and close releases the underlying handle.
type dbHandle struct {
	driver string
	db     *sql.DB
	ping   pinger
	close  func() error
}

// databaseScheme splits a DATABASE_URL into its lower-cased scheme and the
// remainder after the first colon. It parses only; callers decide whether the
// scheme is supported.
func databaseScheme(spec string) (scheme, rest string, err error) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return "", "", errors.New("DATABASE_URL is unset")
	}
	colon := strings.IndexByte(spec, ':')
	if colon < 0 {
		return "", "", fmt.Errorf("DATABASE_URL %q has no scheme; want sqlite:, postgres:// or postgresql://", spec)
	}
	return strings.ToLower(spec[:colon]), spec[colon+1:], nil
}

// openDatabase turns DATABASE_URL into the selected driver's handle. sqlite:
// opens a database/sql handle and postgres:// (or postgresql://) opens
// through pgcompat, whose prepared statements rewrite "?" placeholders to
// Postgres's "$1..$n" so the dialect-neutral queries stay untouched; both
// connect lazily, so construction never requires a reachable server and a
// down database surfaces as a failed ping (/readyz 503) instead of a startup
// crash. Any other scheme is rejected by name.
func openDatabase(dsn string) (dbHandle, error) {
	spec := strings.TrimSpace(dsn)
	scheme, rest, err := databaseScheme(spec)
	if err != nil {
		return dbHandle{}, err
	}

	switch scheme {
	case "sqlite":
		path := strings.TrimPrefix(rest, "//")
		if path == "" {
			return dbHandle{}, errors.New("DATABASE_URL has an empty sqlite: path")
		}
		// A serving process has concurrent readers and the dispatch writer on
		// separate pooled connections, so the file needs WAL plus a busy timeout:
		// without them a second request fails immediately with SQLITE_BUSY
		// instead of waiting for the writer. Foreign keys are off by default in
		// SQLite, so they must be enabled explicitly for the signed constraints.
		dsn := "file:" + filepath.ToSlash(path) +
			"?mode=rwc&_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)"
		db, err := sql.Open("sqlite", dsn)
		if err != nil {
			return dbHandle{}, err
		}
		return dbHandle{driver: "sqlite", db: db, ping: db.PingContext, close: db.Close}, nil
	case "postgres", "postgresql":
		db, err := pgcompat.Open(spec)
		if err != nil {
			return dbHandle{}, fmt.Errorf("DATABASE_URL: %w", err)
		}
		return dbHandle{driver: "postgres", db: db, ping: db.PingContext, close: db.Close}, nil
	default:
		return dbHandle{}, fmt.Errorf("DATABASE_URL scheme %q is not supported by this build (want sqlite:, postgres:// or postgresql://)", scheme)
	}
}
