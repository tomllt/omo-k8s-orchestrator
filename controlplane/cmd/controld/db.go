package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
	_ "modernc.org/sqlite"
)

// pinger reports whether the database answers. It is a func value so the
// router takes no concrete driver and tests inject a real temp file without
// any network.
type pinger func(ctx context.Context) error

// dbHandle is the driver selected from DATABASE_URL. driver records which
// scheme won, ping is the dependency /readyz probes, and close releases the
// underlying handle.
type dbHandle struct {
	driver string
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

// openDatabase turns DATABASE_URL into the selected driver's ping. sqlite:
// opens a database/sql handle and postgres:// (or postgresql://) builds a pgx
// pool; both connect lazily, so construction never requires a reachable
// server and a down database surfaces as a failed ping (/readyz 503) instead
// of a startup crash. Any other scheme is rejected by name.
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
		db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?mode=rwc")
		if err != nil {
			return dbHandle{}, err
		}
		return dbHandle{driver: "sqlite", ping: db.PingContext, close: db.Close}, nil
	case "postgres", "postgresql":
		pool, err := pgxpool.New(context.Background(), spec)
		if err != nil {
			return dbHandle{}, fmt.Errorf("DATABASE_URL: %w", err)
		}
		return dbHandle{driver: "postgres", ping: pool.Ping, close: func() error { pool.Close(); return nil }}, nil
	default:
		return dbHandle{}, fmt.Errorf("DATABASE_URL scheme %q is not supported by this build (want sqlite:, postgres:// or postgresql://)", scheme)
	}
}
