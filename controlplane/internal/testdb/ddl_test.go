package testdb_test

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"testing"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/testdb"
)

// coreTables is the PRD 13.1 core table set, sorted so a mismatch reads as a
// plain diff. This unit asserts names only; columns, keys and constraints are
// later units.
var coreTables = []string{
	"artifacts",
	"attempts",
	"audit_log",
	"commands",
	"project_credentials",
	"project_members",
	"project_repos",
	"project_template_map",
	"projects",
	"repo_locks",
	"task_events",
	"task_reviews",
	"tasks",
	"templates",
	"users",
}

const (
	postgresMigration = "db/migrations/0001_init.sql"
	sqliteMigration   = "db/migrations/sqlite/0001_init.sql"
)

// TestMigrationsCreateExactlyCoreTables applies the SQLite fixture derived from
// the authoritative Postgres DDL through the task 3 hook and asserts the
// resulting table set is exactly PRD 13.1's 15 core tables.
func TestMigrationsCreateExactlyCoreTables(t *testing.T) {
	db := testdb.NewIsolated(t)
	if err := db.ApplyMigrationsFile(repoPath(t, sqliteMigration)); err != nil {
		t.Fatalf("apply %s to %q: %v", sqliteMigration, db.Name, err)
	}

	got := sqliteTableNames(t, db.Handle)
	t.Logf("tables (%d): %s", len(got), strings.Join(got, ", "))

	if len(got) != len(coreTables) {
		t.Fatalf("table count = %d, want %d\n got: %v\nwant: %v", len(got), len(coreTables), got, coreTables)
	}
	for i := range coreTables {
		if got[i] != coreTables[i] {
			t.Fatalf("table set mismatch\n got: %v\nwant: %v", got, coreTables)
		}
	}
}

// TestSQLiteFixtureDeclaresTheSameTablesAsPostgresDDL keeps the SQLite fixture
// a translation of the authoritative Postgres DDL instead of an independently
// hand-written schema: both files must declare the same CREATE TABLE names.
func TestSQLiteFixtureDeclaresTheSameTablesAsPostgresDDL(t *testing.T) {
	postgres := createTableNames(t, repoPath(t, postgresMigration))
	sqlite := createTableNames(t, repoPath(t, sqliteMigration))

	if strings.Join(postgres, ",") != strings.Join(sqlite, ",") {
		t.Fatalf("fixture drifted from %s\npostgres: %v\n  sqlite: %v", postgresMigration, postgres, sqlite)
	}
	t.Logf("both files declare: %s", strings.Join(postgres, ", "))
}

func sqliteTableNames(t *testing.T, db *sql.DB) []string {
	t.Helper()
	rows, err := db.QueryContext(context.Background(),
		`SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%' ORDER BY name`)
	if err != nil {
		t.Fatalf("list sqlite tables: %v", err)
	}
	defer rows.Close()

	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatalf("scan sqlite table name: %v", err)
		}
		names = append(names, name)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate sqlite tables: %v", err)
	}
	return names
}

var (
	createTableRE    = regexp.MustCompile(`(?is)CREATE\s+TABLE\s+(?:IF\s+NOT\s+EXISTS\s+)?"?([A-Za-z_][A-Za-z0-9_]*)"?`)
	sqlLineCommentRE = regexp.MustCompile(`(?m)--.*$`)
)

func createTableNames(t *testing.T, path string) []string {
	t.Helper()
	script, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	// Ignore commented-out DDL so a disabled table does not count as declared.
	body := sqlLineCommentRE.ReplaceAllString(string(script), "")
	matches := createTableRE.FindAllStringSubmatch(body, -1)
	if len(matches) == 0 {
		t.Fatalf("%s declares no CREATE TABLE", path)
	}
	names := make([]string, 0, len(matches))
	for _, m := range matches {
		names = append(names, strings.ToLower(m[1]))
	}
	sort.Strings(names)
	return names
}

// repoPath resolves a repository-relative path from this test file's location,
// so the test does not depend on the package working directory.
func repoPath(t *testing.T, rel string) string {
	t.Helper()
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("resolve test file path: runtime.Caller failed")
	}
	// controlplane/internal/testdb -> repository root
	root := filepath.Join(filepath.Dir(thisFile), "..", "..", "..")
	path := filepath.Join(root, filepath.FromSlash(rel))
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("migration file %s: %v", path, err)
	}
	return path
}
