package testdb_test

import (
	"context"
	"database/sql"
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/testdb"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/testdb/parity"
)

// signedColumn is one column of a PRD 13.1 signed column set after the SQLite
// derivation: Type is the canonical type parity.CanonicalType reports for the
// fixture's declared type.
//
// The derivation keeps SQLite's storage classes:
//
//	text        -> TEXT        -> canonical text
//	jsonb       -> TEXT        -> canonical text
//	timestamptz -> TEXT        -> canonical text
//	int         -> INTEGER     -> canonical integer
//	bigint      -> INTEGER     -> canonical integer
//	numeric(12,3) -> NUMERIC(12,3) -> canonical numeric(12,3)
type signedColumn struct {
	Name    string
	Type    string
	NotNull bool
}

// signedTaskColumns is the PRD 13.1 tasks definition verbatim, in declaration
// order, plus the two event-cursor columns added by the plan's task 3 card:
// last_event_cursor is the highest allocated cursor and
// retention_pruned_through the highest cursor deleted by retention (initial 0).
// Both are bigint counters, so they derive to INTEGER NOT NULL DEFAULT 0.
var signedTaskColumns = []signedColumn{
	{"id", "text", true},
	{"project_id", "text", true},
	{"category", "text", false},
	{"template_id", "text", false},
	{"template_version", "text", false},
	{"template_hash", "text", false},
	{"status", "text", true},
	{"queue_reason", "text", false},
	{"base_commit", "text", false},
	{"run_budget_sec", "integer", false},
	{"requested_resources", "text", false},
	{"idempotency_key", "text", false},
	{"version", "integer", true},
	{"created_at", "text", true},
	{"queued_at", "text", false},
	{"started_at", "text", false},
	{"finished_at", "text", false},
	{"last_event_cursor", "integer", true},
	{"retention_pruned_through", "integer", true},
	{"terminal_reason", "text", false},
	{"queued_deadline", "text", false},
	{"execution_input", "text", false},
	{"submission_fingerprint", "text", false},
	{"submitted_by", "text", false},
	{"retries_review_id", "text", false},
}

// signedAttemptColumns is the PRD 13.1 attempts definition verbatim, in
// declaration order. The three deadline columns are the FR-15 clocks;
// launch_intent is the approved Pod spec summary from FR-18 and core_seconds
// is numeric(12,3) cost attribution.
var signedAttemptColumns = []signedColumn{
	{"id", "text", true},
	{"task_id", "text", true},
	{"fence", "integer", true},
	{"status", "text", true},
	{"pod_name", "text", false},
	{"pod_uid", "text", false},
	{"image_digest", "text", false},
	{"launch_intent", "text", false},
	{"durable_session_id", "text", false},
	{"queued_deadline", "text", false},
	{"start_deadline", "text", false},
	{"run_deadline", "text", false},
	{"cpu_millicores", "integer", false},
	{"core_seconds", "numeric(12,3)", false},
	{"created_at", "text", true},
}

// TestTasksAndAttemptsSignedColumns applies the derived SQLite fixture and
// compares the physical columns of tasks and attempts, in declaration order,
// with the signed name, canonical type and NOT NULL lists above.
func TestTasksAndAttemptsSignedColumns(t *testing.T) {
	db := testdb.NewIsolated(t)
	if err := db.ApplyMigrationsFile(repoPath(t, sqliteMigration)); err != nil {
		t.Fatalf("apply %s to %q: %v", sqliteMigration, db.Name, err)
	}

	for _, tc := range []struct {
		table string
		want  []signedColumn
	}{
		{"tasks", signedTaskColumns},
		{"attempts", signedAttemptColumns},
	} {
		tc := tc
		t.Run(tc.table, func(t *testing.T) {
			got := sqliteSignedColumns(t, db.Handle, tc.table)
			t.Logf("%s columns (%d): %s", tc.table, len(got), formatSignedColumns(got))
			assertSignedColumns(t, tc.table, got, tc.want)
		})
	}
}

// TestTasksAndAttemptsForeignKeys requires the two signed foreign keys:
// tasks.project_id -> projects(id) and attempts.task_id -> tasks(id). Both the
// declaration in the fixture and its enforcement are checked, so a comment or
// an unenforced REFERENCES cannot pass.
func TestTasksAndAttemptsForeignKeys(t *testing.T) {
	db := testdb.NewIsolated(t)
	if err := db.ApplyMigrationsFile(repoPath(t, sqliteMigration)); err != nil {
		t.Fatalf("apply %s to %q: %v", sqliteMigration, db.Name, err)
	}
	ctx := context.Background()

	t.Run("declared", func(t *testing.T) {
		for _, tc := range []struct {
			table string
			want  []signedForeignKey
		}{
			{"tasks", []signedForeignKey{
				{"project_id", "projects", "id"},
				{"retries_review_id", "task_reviews", "id"},
				{"submitted_by", "users", "id"},
			}},
			{"attempts", []signedForeignKey{{"task_id", "tasks", "id"}}},
		} {
			got := sqliteForeignKeys(t, db.Handle, tc.table)
			sort.Slice(got, func(i, j int) bool { return got[i].Column < got[j].Column })
			if len(got) != len(tc.want) {
				t.Fatalf("%s foreign keys = %v, want %v", tc.table, got, tc.want)
			}
			for i := range tc.want {
				if got[i] != tc.want[i] {
					t.Fatalf("%s foreign keys = %v, want %v", tc.table, got, tc.want)
				}
			}
		}
	})

	t.Run("enforced", func(t *testing.T) {
		mustExec(t, db.Handle, `INSERT INTO projects (id, name, org, trust_domain) VALUES ('prj_columns_fk', 'Columns FK', 'org', 'example.test')`)
		mustExec(t, db.Handle, `INSERT INTO tasks (id, project_id, status, template_id, template_version, template_hash) VALUES ('tsk_columns_fk', 'prj_columns_fk', 'queued', 'tpl1', 'v1', 'h1')`)

		_, err := db.Handle.ExecContext(ctx,
			`INSERT INTO tasks (id, project_id, status, template_id, template_version, template_hash) VALUES ('tsk_columns_bad_fk', 'prj_columns_absent', 'queued', 'tpl1', 'v1', 'h1')`)
		if err == nil || !isSQLiteConstraintViolation(err) {
			t.Fatalf("task with unknown project_id error = %v, want a FOREIGN KEY violation", err)
		}
		t.Logf("task with unknown project_id rejected: %v", err)

		_, err = db.Handle.ExecContext(ctx,
			`INSERT INTO attempts (id, task_id, fence, status) VALUES ('att_columns_bad_fk', 'tsk_columns_absent', 1, 'planned')`)
		if err == nil || !isSQLiteConstraintViolation(err) {
			t.Fatalf("attempt with unknown task_id error = %v, want a FOREIGN KEY violation", err)
		}
		t.Logf("attempt with unknown task_id rejected: %v", err)

		mustExec(t, db.Handle, `INSERT INTO attempts (id, task_id, fence, status) VALUES ('att_columns_fk', 'tsk_columns_fk', 1, 'planned')`)
	})
}

// TestTasksTemplateBindingCheck requires the named tasks_template_binding_check
// with the PRD 13.1 expression verbatim: needs_classification may only exist
// without a template, so a template on that status is rejected and a NULL
// template is accepted.
func TestTasksTemplateBindingCheck(t *testing.T) {
	db := testdb.NewIsolated(t)
	if err := db.ApplyMigrationsFile(repoPath(t, sqliteMigration)); err != nil {
		t.Fatalf("apply %s to %q: %v", sqliteMigration, db.Name, err)
	}
	ctx := context.Background()

	checks := declaredNamedChecks(t, db.Handle, "tasks")
	expr, ok := checks["tasks_template_binding_check"]
	if !ok {
		t.Fatalf("tasks does not declare CONSTRAINT tasks_template_binding_check CHECK; declared named checks: %v",
			sortedCheckNames(checks))
	}
	const wantExpr = "((status = 'needs_classification' OR (status = 'rejected' AND COALESCE(terminal_reason, '') = 'classification_timeout')) AND template_id IS NULL AND template_version IS NULL AND template_hash IS NULL) OR (status <> 'needs_classification' AND NOT (status = 'rejected' AND COALESCE(terminal_reason, '') = 'classification_timeout') AND template_id IS NOT NULL AND template_version IS NOT NULL AND template_hash IS NOT NULL)"
	if got, want := parity.CanonicalCheck(expr), parity.CanonicalCheck(wantExpr); got != want {
		t.Fatalf("tasks_template_binding_check = %q (canonical %q), want %q (canonical %q)", expr, got, wantExpr, want)
	}
	t.Logf("tasks_template_binding_check CHECK (%s)", expr)

	mustExec(t, db.Handle, `INSERT INTO projects (id, name, org, trust_domain) VALUES ('prj_template_binding', 'Template Binding', 'org', 'example.test')`)

	t.Run("rejects needs_classification with a template", func(t *testing.T) {
		_, err := db.Handle.ExecContext(ctx,
			`INSERT INTO tasks (id, project_id, status, template_id) VALUES ('tsk_binding_bad', 'prj_template_binding', 'needs_classification', 'tpl_binding')`)
		if err == nil {
			t.Fatal("needs_classification with template_id was accepted; want tasks_template_binding_check violation")
		}
		if !isSQLiteConstraintViolation(err) || !strings.Contains(err.Error(), "tasks_template_binding_check") {
			t.Fatalf("needs_classification with template_id error = %v, want a tasks_template_binding_check violation", err)
		}
		t.Logf("needs_classification with a template rejected: %v", err)
	})

	t.Run("accepts needs_classification without a template", func(t *testing.T) {
		_, err := db.Handle.ExecContext(ctx,
			`INSERT INTO tasks (id, project_id, status, template_id) VALUES ('tsk_binding_ok', 'prj_template_binding', 'needs_classification', NULL)`)
		if err != nil {
			t.Fatalf("needs_classification with NULL template_id was rejected: %v", err)
		}
	})
}

// TestPostgresDDLDeclaresTasksAndAttemptsColumns pins the authoritative
// Postgres file to the same column names in the same order, the same named
// template-binding CHECK expression and both foreign keys. The SQLite fixture
// and the Postgres DDL therefore cannot drift on this unit's contract.
func TestPostgresDDLDeclaresTasksAndAttemptsColumns(t *testing.T) {
	script, err := os.ReadFile(repoPath(t, postgresMigration))
	if err != nil {
		t.Fatalf("read %s: %v", postgresMigration, err)
	}
	body := stripLineComments(string(script))

	for _, tc := range []struct {
		table string
		want  []signedColumn
	}{
		{"tasks", signedTaskColumns},
		{"attempts", signedAttemptColumns},
	} {
		tc := tc
		t.Run(tc.table, func(t *testing.T) {
			got := postgresColumnNames(t, body, tc.table)
			want := signedColumnNames(tc.want)
			if strings.Join(got, ",") != strings.Join(want, ",") {
				t.Fatalf("%s columns = %v, want signed order %v", postgresMigration, got, want)
			}
			t.Logf("%s declares %s columns (%d): %s", postgresMigration, tc.table, len(got), strings.Join(got, ", "))
		})
	}

	checks := parseNamedChecks(body)
	expr, ok := checks["tasks_template_binding_check"]
	if !ok {
		t.Fatalf("%s does not declare CONSTRAINT tasks_template_binding_check CHECK; declared named checks: %v",
			postgresMigration, sortedCheckNames(checks))
	}
	const wantExpr = "((status = 'needs_classification' OR (status = 'rejected' AND COALESCE(terminal_reason, '') = 'classification_timeout')) AND template_id IS NULL AND template_version IS NULL AND template_hash IS NULL) OR (status <> 'needs_classification' AND NOT (status = 'rejected' AND COALESCE(terminal_reason, '') = 'classification_timeout') AND template_id IS NOT NULL AND template_version IS NOT NULL AND template_hash IS NOT NULL)"
	if got, want := parity.CanonicalCheck(expr), parity.CanonicalCheck(wantExpr); got != want {
		t.Fatalf("%s tasks_template_binding_check = %q (canonical %q), want %q (canonical %q)",
			postgresMigration, expr, got, wantExpr, want)
	}
	t.Logf("%s declares tasks_template_binding_check CHECK (%s)", postgresMigration, expr)

	columns := postgresColumns(t, body, "tasks")
	if !referencesTable(columns["project_id"], "projects") {
		t.Fatalf("%s tasks.project_id = %q, want REFERENCES projects(id)", postgresMigration, columns["project_id"])
	}
	columns = postgresColumns(t, body, "attempts")
	if !referencesTable(columns["task_id"], "tasks") {
		t.Fatalf("%s attempts.task_id = %q, want REFERENCES tasks(id)", postgresMigration, columns["task_id"])
	}
	t.Logf("%s declares both signed foreign keys", postgresMigration)
}

// signedForeignKey is one foreign key in PRAGMA foreign_key_list terms.
type signedForeignKey struct {
	Column    string
	RefTable  string
	RefColumn string
}

// sqliteSignedColumns reads table's physical columns in declaration order and
// canonicalises each declared SQLite type.
func sqliteSignedColumns(t *testing.T, db *sql.DB, table string) []signedColumn {
	t.Helper()
	rows, err := db.QueryContext(context.Background(), "PRAGMA table_info("+sqliteIdent(table)+")")
	if err != nil {
		t.Fatalf("read columns of %q: %v", table, err)
	}
	defer rows.Close()

	var cols []signedColumn
	for rows.Next() {
		var (
			cid     int
			name    string
			typ     string
			notNull int
			dflt    sql.NullString
			pkOrd   int
		)
		if err := rows.Scan(&cid, &name, &typ, &notNull, &dflt, &pkOrd); err != nil {
			t.Fatalf("scan %q column: %v", table, err)
		}
		cols = append(cols, signedColumn{Name: name, Type: parity.CanonicalType(typ), NotNull: notNull != 0})
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate %q columns: %v", table, err)
	}
	return cols
}

func assertSignedColumns(t *testing.T, table string, got, want []signedColumn) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s has %d columns %v, want %d signed columns %v",
			table, len(got), signedColumnNames(got), len(want), signedColumnNames(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("%s column %d = {name=%s type=%s notNull=%t}, want {name=%s type=%s notNull=%t}",
				table, i, got[i].Name, got[i].Type, got[i].NotNull,
				want[i].Name, want[i].Type, want[i].NotNull)
		}
	}
}

func signedColumnNames(cols []signedColumn) []string {
	names := make([]string, 0, len(cols))
	for _, c := range cols {
		names = append(names, c.Name)
	}
	return names
}

func formatSignedColumns(cols []signedColumn) string {
	parts := make([]string, 0, len(cols))
	for _, c := range cols {
		nullability := "NULL"
		if c.NotNull {
			nullability = "NOT NULL"
		}
		parts = append(parts, c.Name+" "+c.Type+" "+nullability)
	}
	return strings.Join(parts, ", ")
}

// sqliteForeignKeys reads PRAGMA foreign_key_list(table), ordered by foreign
// key id and column sequence so composite keys keep declaration order.
func sqliteForeignKeys(t *testing.T, db *sql.DB, table string) []signedForeignKey {
	t.Helper()
	rows, err := db.QueryContext(context.Background(), "PRAGMA foreign_key_list("+sqliteIdent(table)+")")
	if err != nil {
		t.Fatalf("read foreign keys of %q: %v", table, err)
	}
	defer rows.Close()

	type keyed struct {
		id, seq int
		fk      signedForeignKey
	}
	var raw []keyed
	for rows.Next() {
		var (
			id, seq                   int
			refTable, from            string
			to                        sql.NullString
			onUpdate, onDelete, match string
		)
		if err := rows.Scan(&id, &seq, &refTable, &from, &to, &onUpdate, &onDelete, &match); err != nil {
			t.Fatalf("scan %q foreign key: %v", table, err)
		}
		raw = append(raw, keyed{id: id, seq: seq, fk: signedForeignKey{Column: from, RefTable: refTable, RefColumn: to.String}})
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate %q foreign keys: %v", table, err)
	}
	sort.SliceStable(raw, func(i, j int) bool {
		if raw[i].id != raw[j].id {
			return raw[i].id < raw[j].id
		}
		return raw[i].seq < raw[j].seq
	})
	fks := make([]signedForeignKey, 0, len(raw))
	for _, k := range raw {
		fks = append(fks, k.fk)
	}
	return fks
}

func mustExec(t *testing.T, db *sql.DB, sqlText string) {
	t.Helper()
	if _, err := db.ExecContext(context.Background(), sqlText); err != nil {
		t.Fatalf("exec %q: %v", sqlText, err)
	}
}

// postgresTableBody returns the text inside one CREATE TABLE (...) statement,
// comments already stripped.
func postgresTableBody(t *testing.T, ddl, table string) string {
	t.Helper()
	re := regexp.MustCompile(`(?is)CREATE\s+TABLE\s+(?:IF\s+NOT\s+EXISTS\s+)?"?` + regexp.QuoteMeta(table) + `"?\s*\(`)
	loc := re.FindStringIndex(ddl)
	if loc == nil {
		t.Fatalf("cannot find CREATE TABLE %s", table)
	}
	inner, _, ok := readParenExpr(ddl, loc[1]-1)
	if !ok {
		t.Fatalf("unbalanced CREATE TABLE %s parentheses", table)
	}
	return inner
}

// postgresColumnNames lists every column of one Postgres CREATE TABLE in
// declaration order, skipping table-level constraints.
func postgresColumnNames(t *testing.T, ddl, table string) []string {
	t.Helper()
	return postgresColumnOrder(t, ddl, table)
}

// postgresColumnOrder returns every column name in declaration order.
func postgresColumnOrder(t *testing.T, ddl, table string) []string {
	t.Helper()
	var names []string
	for _, item := range splitTableItems(postgresTableBody(t, ddl, table)) {
		if isTableConstraint(item) {
			continue
		}
		fields := strings.Fields(item)
		if len(fields) == 0 {
			continue
		}
		names = append(names, strings.ToLower(strings.Trim(fields[0], `"`)))
	}
	return names
}

// postgresColumns maps each column name to its full definition text.
func postgresColumns(t *testing.T, ddl, table string) map[string]string {
	t.Helper()
	out := make(map[string]string)
	for _, item := range splitTableItems(postgresTableBody(t, ddl, table)) {
		if isTableConstraint(item) {
			continue
		}
		fields := strings.Fields(item)
		if len(fields) == 0 {
			continue
		}
		name := strings.ToLower(strings.Trim(fields[0], `"`))
		def := strings.TrimSpace(item[len(fields[0]):])
		out[name] = def
	}
	return out
}

func isTableConstraint(item string) bool {
	lower := strings.ToLower(strings.TrimSpace(item))
	for _, prefix := range []string{"constraint", "primary", "unique", "check", "foreign", "exclude"} {
		if lower == prefix || strings.HasPrefix(lower, prefix+" ") {
			return true
		}
	}
	return false
}

// splitTableItems splits a CREATE TABLE body on top-level commas, ignoring
// commas inside parentheses or string/quoted identifiers and NULL-containing
// top-level constraints. It is the SQL-aware split the regexes cannot do.
func splitTableItems(body string) []string {
	var items []string
	depth := 0
	start := 0
	for i := 0; i < len(body); {
		switch body[i] {
		case '\'':
			i = skipSingleQuoted(body, i)
			continue
		case '"':
			i = skipDoubleQuoted(body, i)
			continue
		case '(':
			depth++
		case ')':
			depth--
		case ',':
			if depth == 0 {
				items = append(items, strings.TrimSpace(body[start:i]))
				start = i + 1
			}
		}
		i++
	}
	items = append(items, strings.TrimSpace(body[start:]))
	return items
}

func referencesTable(def, table string) bool {
	re := regexp.MustCompile(`(?is)\bREFERENCES\s+` + regexp.QuoteMeta(table) + `\s*\(\s*id\s*\)`)
	return re.MatchString(def)
}
