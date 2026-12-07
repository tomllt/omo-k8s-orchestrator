package main

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
)

// errDatabaseURLUnset is the startup gate for the one configuration value the
// control plane cannot run without. It names the variable so an operator can
// fix the deployment without reading source; keep the name in the message.
var errDatabaseURLUnset = errors.New("DATABASE_URL is unset or blank; set DATABASE_URL to a sqlite: or postgres:// URL")

// errProductionRequiresPostgres is the production startup gate: a deployment
// that declares itself production may only use Postgres. It is distinct from
// errDatabaseURLUnset so an operator can tell a missing value from a scheme
// this environment forbids.
var errProductionRequiresPostgres = errors.New("ENVIRONMENT=production requires a postgres:// or postgresql:// DATABASE_URL")

// defaultMigrationsFile is the authoritative SQLite DDL applied when
// AUTO_MIGRATE=1 names no MIGRATIONS_FILE.
const defaultMigrationsFile = "db/migrations/sqlite/0001_init.sql"

// defaultPostgresMigrationsFile is the authoritative Postgres DDL applied
// when AUTO_MIGRATE=1 names no MIGRATIONS_FILE on a postgres DATABASE_URL.
const defaultPostgresMigrationsFile = "db/migrations/0001_init.sql"

// startConfig is the validated startup configuration: where the server
// listens, the database handle the product API is served from, the
// dependency /readyz probe, the handle release for shutdown, the DDL to
// apply when AUTO_MIGRATE=1, and the shared secret the internal worker
// routes authenticate with.
type startConfig struct {
	addr           string
	db             *sql.DB
	driver         string
	ping           pinger
	closeFn        func() error
	migrationsFile string
	workerToken    string
}

// AUTO_MIGRATE=1 names the DDL to apply: MIGRATIONS_FILE wins, then the
// dialect's authoritative script. Postgres gets the signed Postgres DDL, the
// SQLite test fixture stays the SQLite default.
func autoMigrationsFile(driver string) string {
	if os.Getenv("AUTO_MIGRATE") != "1" {
		return ""
	}
	if driver == "postgres" {
		return envOr("MIGRATIONS_FILE", defaultPostgresMigrationsFile)
	}
	return envOr("MIGRATIONS_FILE", defaultMigrationsFile)
}

// startConfigFromEnv builds the startup configuration. A missing, empty or
// whitespace-only DATABASE_URL returns a nil config and errDatabaseURLUnset;
// in production a non-Postgres scheme returns a nil config and
// errProductionRequiresPostgres. Any other present URL is handed to the scheme
// dispatch unchanged, so a well-formed but unreachable database still starts
// and reports 503 from /readyz; only a scheme this build cannot open at all
// is a startup error.
func startConfigFromEnv() (*startConfig, error) {
	dsn := strings.TrimSpace(os.Getenv("DATABASE_URL"))
	if dsn == "" {
		return nil, errDatabaseURLUnset
	}
	if err := validateProductionDatabaseURL(os.Getenv("ENVIRONMENT"), dsn); err != nil {
		return nil, err
	}

	db, err := openDatabase(dsn)
	if err != nil {
		return nil, err
	}
	return &startConfig{
		addr:           ":" + envOr("PORT", defaultPort),
		db:             db.db,
		driver:         db.driver,
		ping:           db.ping,
		closeFn:        db.close,
		migrationsFile: autoMigrationsFile(db.driver),
		workerToken:    os.Getenv("WORKER_API_TOKEN"),
	}, nil
}

// validateProductionDatabaseURL enforces the production-only Postgres rule:
// when ENVIRONMENT is production, the DATABASE_URL scheme must be postgres://
// or postgresql://. The scheme is parsed, never dialed, so an unreachable
// database still starts and reports 503 from /readyz. Every other environment
// returns nil and keeps the existing scheme dispatch.
func validateProductionDatabaseURL(environment, dsn string) error {
	if !strings.EqualFold(strings.TrimSpace(environment), "production") {
		return nil
	}
	scheme, _, err := databaseScheme(dsn)
	if err != nil {
		return fmt.Errorf("%w: %v", errProductionRequiresPostgres, err)
	}
	switch scheme {
	case "postgres", "postgresql":
		return nil
	default:
		return fmt.Errorf("%w; got scheme %q", errProductionRequiresPostgres, scheme)
	}
}
