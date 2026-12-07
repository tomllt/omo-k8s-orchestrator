package testdb_test

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/testdb"
)

// The three named unique keys from PRD 13.2 and its 13.1 table definitions.
// Column lists are copied from the PRD, not inferred from the fixture:
//
//	tasks     UNIQUE (project_id, idempotency_key)       (13.1 tasks; FR-6)
//	attempts  UNIQUE (task_id, fence)                    (13.1 attempts; 13.2 #2)
//	artifacts UNIQUE (task_id, attempt_id, kind)         (13.2 #6 verbatim)
var uniqueKeyCases = []struct {
	table string
	name  string
	// columns is the PRD 13.2 order; it is also the index order.
	columns []string
	// base is one valid row set; control differs in one unique key column and
	// must therefore be accepted.
	base map[string]any
	// extra carries NOT NULL non-key columns added by later units (the
	// enumerated status columns); they are inserted with every row.
	extra   map[string]any
	control map[string]any
	// idPrefix makes each insert carry a fresh NOT NULL primary key, so the
	// intentionally identical base rows collide on the named key under test
	// instead of on the primary key.
	idPrefix string
	// seed inserts the parent rows the signed foreign keys require.
	seed func(ctx context.Context, db *sql.DB) error
}{
	{
		table:    "tasks",
		name:     "tasks_project_idempotency_key",
		columns:  []string{"project_id", "idempotency_key"},
		base:     map[string]any{"project_id": "prj_unique_key", "idempotency_key": "idem-1"},
		extra:    map[string]any{"status": "queued", "template_id": "tpl1", "template_version": "v1", "template_hash": "h1"},
		control:  map[string]any{"project_id": "prj_unique_key_other", "idempotency_key": "idem-1"},
		idPrefix: "tsk_unique_key",
		seed: func(ctx context.Context, db *sql.DB) error {
			_, err := db.ExecContext(ctx,
				`INSERT INTO projects (id, name, org, trust_domain) VALUES ('prj_unique_key', 'Unique Key', 'org', 'example.test'), ('prj_unique_key_other', 'Unique Key Other', 'org', 'example.test')`)
			return err
		},
	},
	{
		table:    "attempts",
		name:     "attempts_task_fence_key",
		columns:  []string{"task_id", "fence"},
		base:     map[string]any{"task_id": "tsk_unique_key", "fence": int64(1)},
		extra:    map[string]any{"status": "planned"},
		control:  map[string]any{"task_id": "tsk_unique_key", "fence": int64(2)},
		idPrefix: "att_unique_key",
		seed: func(ctx context.Context, db *sql.DB) error {
			if _, err := db.ExecContext(ctx, `INSERT INTO projects (id, name, org, trust_domain) VALUES ('prj_unique_key', 'Unique Key', 'org', 'example.test')`); err != nil {
				return err
			}
			_, err := db.ExecContext(ctx,
				`INSERT INTO tasks (id, project_id, status, template_id, template_version, template_hash) VALUES ('tsk_unique_key', 'prj_unique_key', 'queued', 'tpl1', 'v1', 'h1')`)
			return err
		},
	},
	{
		table:    "artifacts",
		name:     "artifacts_task_attempt_kind_key",
		columns:  []string{"task_id", "attempt_id", "kind"},
		base:     map[string]any{"task_id": "tsk_unique_key", "attempt_id": "att_unique_key", "kind": "patch"},
		extra:    map[string]any{"uri": "task/attempt/patch", "sha256": "sha", "bytes": int64(1)},
		control:  map[string]any{"task_id": "tsk_unique_key", "attempt_id": "att_unique_key", "kind": "report"},
		idPrefix: "art_unique_key",
		seed: func(ctx context.Context, db *sql.DB) error {
			if _, err := db.ExecContext(ctx, `INSERT INTO projects (id, name, org, trust_domain) VALUES ('prj_unique_key', 'Unique Key', 'org', 'example.test')`); err != nil {
				return err
			}
			_, err := db.ExecContext(ctx,
				`INSERT INTO tasks (id, project_id, status, template_id, template_version, template_hash) VALUES ('tsk_unique_key', 'prj_unique_key', 'queued', 'tpl1', 'v1', 'h1')`)
			return err
		},
	},
}

// TestNamedUniqueKeysDeclaredAndEnforced is the red/green driver for the three
// PRD 13.2 named unique keys in the derived SQLite fixture: each key must be
// declared under its PRD name with exactly the PRD column list, be backed by an
// enforced unique index with those columns, reject an identical second row and
// accept a row that differs in a key column.
func TestNamedUniqueKeysDeclaredAndEnforced(t *testing.T) {
	for _, tc := range uniqueKeyCases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.NewIsolated(t)
			if err := db.ApplyMigrationsFile(repoPath(t, sqliteMigration)); err != nil {
				t.Fatalf("apply %s to %q: %v", sqliteMigration, db.Name, err)
			}
			if tc.seed != nil {
				if err := tc.seed(context.Background(), db.Handle); err != nil {
					t.Fatalf("seed parent rows for %s: %v", tc.table, err)
				}
			}

			// 1. The constraint name and its declared columns must be present in
			// the CREATE TABLE text SQLite stored.
			declared := declaredNamedUniqueKeys(t, db.Handle, tc.table)
			gotDeclared, ok := declared[tc.name]
			if !ok {
				t.Fatalf("%s does not declare CONSTRAINT %s UNIQUE %v; declared named unique keys: %v",
					tc.table, tc.name, tc.columns, sortedKeys(declared))
			}
			assertColumns(t, "declared constraint "+tc.name, gotDeclared, tc.columns)
			t.Logf("%s declares %s UNIQUE (%s)", tc.table, tc.name, strings.Join(gotDeclared, ", "))

			// 2. The declaration must be enforced: a unique index over exactly
			// these columns has to exist.
			indexCols := enforcedUniqueIndexColumns(t, db.Handle, tc.table, tc.columns)
			if len(indexCols) == 0 {
				t.Fatalf("%s has no enforced unique index over %v", tc.table, tc.columns)
			}
			t.Logf("%s enforced by unique index (%s)", tc.table, strings.Join(indexCols, ", "))

			// 3. Duplicate insert: one valid row set, then an identical second
			// set must be rejected by that unique key.
			extraCols := sortedAnyKeys(tc.extra)
			insertSeq := 0
			insert := func(values map[string]any) error {
				insertSeq++
				cols := append(append([]string(nil), tc.columns...), extraCols...)
				if tc.idPrefix != "" {
					cols = append([]string{"id"}, cols...)
				}
				args := make([]any, 0, len(cols))
				placeholders := make([]string, 0, len(cols))
				for _, col := range cols {
					if col == "id" && tc.idPrefix != "" {
						args = append(args, fmt.Sprintf("%s_%d", tc.idPrefix, insertSeq))
					} else if v, ok := values[col]; ok {
						args = append(args, v)
					} else {
						args = append(args, tc.extra[col])
					}
					placeholders = append(placeholders, "?")
				}
				sqlText := "INSERT INTO " + sqliteIdent(tc.table) +
					" (" + joinQuoted(cols) + ") VALUES (" + strings.Join(placeholders, ", ") + ")"
				_, err := db.Handle.ExecContext(context.Background(), sqlText, args...)
				return err
			}

			if err := insert(tc.base); err != nil {
				t.Fatalf("insert first %s row %v: %v", tc.table, tc.base, err)
			}
			err := insert(tc.base)
			if err == nil {
				t.Fatalf("duplicate %s key %v was accepted; want CONSTRAINT %s unique violation",
					tc.table, tc.base, tc.name)
			}
			violated, ok := uniqueViolationColumns(err, tc.table)
			if !ok {
				t.Fatalf("duplicate %s insert error = %v; want a UNIQUE constraint violation", tc.table, err)
			}
			assertColumns(t, "rejected duplicate columns", violated, tc.columns)
			if !strings.Contains(err.Error(), tc.name) {
				// SQLite identifies a UNIQUE violation by its indexed columns,
				// never by the constraint name; the name is pinned by the
				// sqlite_master introspection in step 1.
				t.Logf("sqlite names the violated columns, not the constraint: %v", err)
			}
			t.Logf("duplicate %s key rejected by %s: %v", tc.table, tc.name, err)

			// 4. Control: a row differing in a key column must be accepted.
			if err := insert(tc.control); err != nil {
				t.Fatalf("control %s row %v was rejected: %v", tc.table, tc.control, err)
			}
		})
	}
}

// TestPostgresDDLDeclaresTheSameNamedUniqueKeys pins the authoritative Postgres
// file to the same three names and column lists, so the SQLite fixture and the
// Postgres DDL cannot drift before the container receipt runs.
func TestPostgresDDLDeclaresTheSameNamedUniqueKeys(t *testing.T) {
	script, err := os.ReadFile(repoPath(t, postgresMigration))
	if err != nil {
		t.Fatalf("read %s: %v", postgresMigration, err)
	}
	declared := parseNamedUniqueKeys(stripLineComments(string(script)))
	for _, tc := range uniqueKeyCases {
		got, ok := declared[tc.name]
		if !ok {
			t.Fatalf("%s does not declare CONSTRAINT %s UNIQUE %v; declared named unique keys: %v",
				postgresMigration, tc.name, tc.columns, sortedKeys(declared))
		}
		assertColumns(t, postgresMigration+" constraint "+tc.name, got, tc.columns)
		t.Logf("%s declares %s UNIQUE (%s)", postgresMigration, tc.name, strings.Join(got, ", "))
	}
}

func assertColumns(t *testing.T, what string, got, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s columns = %v, want PRD 13.2 columns %v", what, got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("%s columns = %v, want PRD 13.2 columns %v", what, got, want)
		}
	}
}

func joinQuoted(columns []string) string {
	quoted := make([]string, 0, len(columns))
	for _, c := range columns {
		quoted = append(quoted, sqliteIdent(c))
	}
	return strings.Join(quoted, ", ")
}

func sortedAnyKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func sortedKeys(m map[string][]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

var (
	namedUniqueRE = regexp.MustCompile(`(?is)CONSTRAINT\s+"?([A-Za-z_][A-Za-z0-9_]*)"?\s+UNIQUE\s*\(([^)]*)\)`)
	sqlCommentRE  = regexp.MustCompile(`(?m)--.*$`)
)

func stripLineComments(script string) string {
	return sqlCommentRE.ReplaceAllString(script, " ")
}

// parseNamedUniqueKeys extracts CONSTRAINT <name> UNIQUE (<cols>) declarations.
func parseNamedUniqueKeys(ddl string) map[string][]string {
	out := make(map[string][]string)
	for _, m := range namedUniqueRE.FindAllStringSubmatch(ddl, -1) {
		out[strings.ToLower(m[1])] = splitColumnList(m[2])
	}
	return out
}

func splitColumnList(raw string) []string {
	parts := strings.Split(raw, ",")
	cols := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		p = strings.Trim(p, `"`)
		// Drop optional per-column ordering/collation suffixes.
		if i := strings.IndexAny(p, " \t"); i >= 0 {
			p = p[:i]
		}
		cols = append(cols, strings.ToLower(p))
	}
	return cols
}

// declaredNamedUniqueKeys parses the CREATE TABLE text SQLite stored for table.
func declaredNamedUniqueKeys(t *testing.T, db *sql.DB, table string) map[string][]string {
	t.Helper()
	var ddl sql.NullString
	err := db.QueryRowContext(context.Background(),
		`SELECT sql FROM sqlite_master WHERE type = 'table' AND name = ?`, table).Scan(&ddl)
	if err != nil {
		t.Fatalf("read sqlite_master sql for %q: %v", table, err)
	}
	if !ddl.Valid {
		t.Fatalf("table %q has no sqlite_master CREATE TABLE text", table)
	}
	return parseNamedUniqueKeys(stripLineComments(ddl.String))
}

// enforcedUniqueIndexColumns returns the column list of the first enforced
// unique index over columns, or nil when none matches.
func enforcedUniqueIndexColumns(t *testing.T, db *sql.DB, table string, columns []string) []string {
	t.Helper()
	rows, err := db.QueryContext(context.Background(), "PRAGMA index_list("+sqliteIdent(table)+")")
	if err != nil {
		t.Fatalf("list indexes of %q: %v", table, err)
	}
	defer rows.Close()

	type index struct {
		name   string
		unique bool
		origin string
	}
	var indexes []index
	for rows.Next() {
		var (
			seq     int
			name    string
			unique  int
			origin  string
			partial int
		)
		if err := rows.Scan(&seq, &name, &unique, &origin, &partial); err != nil {
			t.Fatalf("scan index of %q: %v", table, err)
		}
		if unique != 0 {
			indexes = append(indexes, index{name: name, unique: true, origin: origin})
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate indexes of %q: %v", table, err)
	}

	for _, idx := range indexes {
		cols := indexColumns(t, db, idx.name)
		if strings.Join(cols, ",") == strings.Join(columns, ",") {
			return cols
		}
	}
	return nil
}

func indexColumns(t *testing.T, db *sql.DB, index string) []string {
	t.Helper()
	rows, err := db.QueryContext(context.Background(), "PRAGMA index_info("+sqliteIdent(index)+")")
	if err != nil {
		t.Fatalf("read index %q columns: %v", index, err)
	}
	defer rows.Close()

	type keyed struct {
		seqno int
		name  string
	}
	var cols []keyed
	for rows.Next() {
		var (
			seqno int
			cid   int
			name  sql.NullString
		)
		if err := rows.Scan(&seqno, &cid, &name); err != nil {
			t.Fatalf("scan index %q column: %v", index, err)
		}
		if name.Valid {
			cols = append(cols, keyed{seqno: seqno, name: strings.ToLower(name.String)})
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate index %q columns: %v", index, err)
	}
	sort.Slice(cols, func(i, j int) bool { return cols[i].seqno < cols[j].seqno })
	names := make([]string, 0, len(cols))
	for _, c := range cols {
		names = append(names, c.name)
	}
	return names
}

const sqliteUniqueViolationMarker = "UNIQUE CONSTRAINT FAILED"

// uniqueViolationColumns extracts the "table.column" list SQLite reports for a
// UNIQUE violation. ok is false when err is not a UNIQUE violation.
func uniqueViolationColumns(err error, table string) ([]string, bool) {
	msg := err.Error()
	idx := strings.Index(strings.ToUpper(msg), sqliteUniqueViolationMarker)
	if idx < 0 {
		return nil, false
	}
	rest := strings.TrimSpace(msg[idx+len(sqliteUniqueViolationMarker):])
	rest = strings.TrimSpace(strings.TrimPrefix(rest, ":"))
	// modernc.org/sqlite appends the extended result code, e.g. " (2067)".
	if i := strings.LastIndex(rest, " ("); i >= 0 {
		rest = rest[:i]
	}
	prefix := strings.ToLower(table) + "."
	parts := strings.Split(rest, ",")
	cols := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.ToLower(strings.Trim(strings.TrimSpace(p), `"`))
		if !strings.HasPrefix(p, prefix) {
			return nil, false
		}
		cols = append(cols, strings.TrimPrefix(p, prefix))
	}
	return cols, len(cols) > 0
}
