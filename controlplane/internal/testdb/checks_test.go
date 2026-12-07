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

// enumeratedColumns are the PRD enumerated columns this unit constrains. The
// allowed sets are the signed vocabularies copied verbatim, not inferred from
// the DDL:
//
//	tasks.status          PRD 9.1 task state machine
//	attempts.status       PRD 9.2 attempt state machine
//	commands.state        PRD 9.3 (six receipt states per FR-29; the "five" in
//	                      9.3's prose is contradicted by its own graph and by
//	                      the six command_* events in 12.2)
//	artifacts.kind        PRD 13.4 ("only patch and report")
//	task_reviews.decision PRD 13.1 task_reviews comment (accepted | rejected)
var enumeratedColumns = []struct {
	table      string
	column     string
	constraint string
	allowed    []string
	invalid    string
	// seed inserts the parent rows the table's signed foreign keys require.
	seed   func(ctx context.Context, db *sql.DB) error
	insert func(ctx context.Context, db *sql.DB, i int, value string) error
}{
	{
		table:      "tasks",
		column:     "status",
		constraint: "tasks_status_check",
		allowed: []string{
			"needs_classification", "queued", "starting", "running",
			"succeeded", "failed", "failed_verification", "waiting_approval",
			"rejected", "expired", "failed_start", "cancelled", "cancel_requested",
		},
		invalid: "not_a_task_status",
		seed: func(ctx context.Context, db *sql.DB) error {
			_, err := db.ExecContext(ctx, `INSERT INTO projects (id, name, org, trust_domain) VALUES ('prj_checks', 'Checks', 'org', 'example.test')`)
			return err
		},
		insert: func(ctx context.Context, db *sql.DB, i int, value string) error {
			if value == "needs_classification" {
				_, err := db.ExecContext(ctx,
					`INSERT INTO tasks (id, project_id, idempotency_key, status) VALUES (?, ?, ?, ?)`,
					fmt.Sprintf("tsk_checks_%d", i), "prj_checks", fmt.Sprintf("idem_checks_%d", i), value)
				return err
			}
			_, err := db.ExecContext(ctx,
				`INSERT INTO tasks (id, project_id, idempotency_key, status, template_id, template_version, template_hash) VALUES (?, ?, ?, ?, 'tpl1', 'v1', 'h1')`,
				fmt.Sprintf("tsk_checks_%d", i), "prj_checks", fmt.Sprintf("idem_checks_%d", i), value)
			return err
		},
	},
	{
		table:      "attempts",
		column:     "status",
		constraint: "attempts_status_check",
		allowed: []string{
			"planned", "launching", "bound", "active", "completed",
			"failed", "aborted", "lost", "abandoned", "launch_failed", "superseded",
		},
		invalid: "not_an_attempt_status",
		seed: func(ctx context.Context, db *sql.DB) error {
			if _, err := db.ExecContext(ctx, `INSERT INTO projects (id, name, org, trust_domain) VALUES ('prj_checks', 'Checks', 'org', 'example.test')`); err != nil {
				return err
			}
			_, err := db.ExecContext(ctx,
				`INSERT INTO tasks (id, project_id, status, template_id, template_version, template_hash) VALUES ('tsk_checks_attempts', 'prj_checks', 'queued', 'tpl1', 'v1', 'h1')`)
			return err
		},
		insert: func(ctx context.Context, db *sql.DB, i int, value string) error {
			_, err := db.ExecContext(ctx,
				`INSERT INTO attempts (id, task_id, fence, status) VALUES (?, ?, ?, ?)`,
				fmt.Sprintf("att_checks_%d", i), "tsk_checks_attempts", int64(i+1), value)
			return err
		},
	},
	{
		table:      "commands",
		column:     "state",
		constraint: "commands_state_check",
		allowed:    []string{"recorded", "accepted", "applied", "completed", "rejected", "unknown"},
		invalid:    "not_a_command_state",
		seed: func(ctx context.Context, db *sql.DB) error {
			if _, err := db.ExecContext(ctx, `INSERT INTO projects (id, name, org, trust_domain) VALUES ('prj_checks', 'Checks', 'org', 'example.test')`); err != nil {
				return err
			}
			_, err := db.ExecContext(ctx,
				`INSERT INTO tasks (id, project_id, status, template_id, template_version, template_hash) VALUES ('tsk_checks_commands', 'prj_checks', 'queued', 'tpl1', 'v1', 'h1')`)
			return err
		},
		insert: func(ctx context.Context, db *sql.DB, i int, value string) error {
			_, err := db.ExecContext(ctx,
				`INSERT INTO commands (id, task_id, type, state) VALUES (?, ?, 'cancel', ?)`,
				fmt.Sprintf("cmd_checks_%d", i), "tsk_checks_commands", value)
			return err
		},
	},
	{
		table:      "artifacts",
		column:     "kind",
		constraint: "artifacts_kind_check",
		allowed:    []string{"patch", "report"},
		invalid:    "not_an_artifact_kind",
		seed: func(ctx context.Context, db *sql.DB) error {
			if _, err := db.ExecContext(ctx, `INSERT INTO projects (id, name, org, trust_domain) VALUES ('prj_checks', 'Checks', 'org', 'example.test')`); err != nil {
				return err
			}
			_, err := db.ExecContext(ctx,
				`INSERT INTO tasks (id, project_id, status, template_id, template_version, template_hash) VALUES ('tsk_checks_artifacts', 'prj_checks', 'queued', 'tpl1', 'v1', 'h1')`)
			return err
		},
		insert: func(ctx context.Context, db *sql.DB, i int, value string) error {
			_, err := db.ExecContext(ctx,
				`INSERT INTO artifacts (id, task_id, attempt_id, kind, uri, sha256, bytes) VALUES (?, ?, ?, ?, ?, ?, ?)`,
				fmt.Sprintf("art_checks_%d", i), "tsk_checks_artifacts",
				fmt.Sprintf("att_checks_artifact_%d", i), value,
				fmt.Sprintf("task/attempt/%s", value), "sha256:checks", int64(1))
			return err
		},
	},
	{
		table:      "task_reviews",
		column:     "decision",
		constraint: "task_reviews_decision_check",
		allowed:    []string{"accepted", "rejected"},
		invalid:    "not_a_review_decision",
		seed: func(ctx context.Context, db *sql.DB) error {
			if _, err := db.ExecContext(ctx, `INSERT INTO projects (id, name, org, trust_domain) VALUES ('prj_checks', 'Checks', 'org', 'example.test')`); err != nil {
				return err
			}
			if _, err := db.ExecContext(ctx,
				`INSERT INTO tasks (id, project_id, status, template_id, template_version, template_hash) VALUES ('tsk_checks_reviews', 'prj_checks', 'queued', 'tpl1', 'v1', 'h1')`); err != nil {
				return err
			}
			_, err := db.ExecContext(ctx,
				`INSERT INTO users (id, email, password_hash) VALUES ('usr_checks_reviewer', 'checks-reviewer@example.test', 'hash')`)
			return err
		},
		insert: func(ctx context.Context, db *sql.DB, i int, value string) error {
			_, err := db.ExecContext(ctx,
				`INSERT INTO task_reviews (id, task_id, reviewer_id, decision) VALUES (?, ?, ?, ?)`,
				fmt.Sprintf("rev_checks_%d", i), "tsk_checks_reviews", "usr_checks_reviewer", value)
			return err
		},
	},
}

// TestEnumeratedColumnsAreConstrained is the red/green driver for the five
// enumerated columns in the derived SQLite fixture: each column must exist as
// NOT NULL, carry a named CHECK whose IN list is exactly the signed PRD
// vocabulary, accept one row per allowed value and reject an out-of-vocabulary
// value.
func TestEnumeratedColumnsAreConstrained(t *testing.T) {
	for _, tc := range enumeratedColumns {
		tc := tc
		t.Run(tc.table+"."+tc.column, func(t *testing.T) {
			db := testdb.NewIsolated(t)
			if err := db.ApplyMigrationsFile(repoPath(t, sqliteMigration)); err != nil {
				t.Fatalf("apply %s to %q: %v", sqliteMigration, db.Name, err)
			}
			ctx := context.Background()
			if tc.seed != nil {
				if err := tc.seed(ctx, db.Handle); err != nil {
					t.Fatalf("seed parent rows for %s: %v", tc.table, err)
				}
			}

			if notNull, found := sqliteColumn(t, db.Handle, tc.table, tc.column); !found {
				t.Fatalf("%s column %q is missing; add the enumerated column before constraining it",
					tc.table, tc.column)
			} else if !notNull {
				t.Fatalf("%s.%s is nullable; an enumerated column must be NOT NULL so NULL cannot bypass the CHECK",
					tc.table, tc.column)
			}

			checks := declaredNamedChecks(t, db.Handle, tc.table)
			expr, ok := checks[tc.constraint]
			if !ok {
				t.Fatalf("%s does not declare CONSTRAINT %s CHECK; declared named checks: %v",
					tc.table, tc.constraint, sortedCheckNames(checks))
			}
			allowed := inListValues(t, expr)
			assertSameSet(t, tc.constraint+" allowed set", allowed, tc.allowed)
			t.Logf("%s CHECK (%s) allows %v", tc.constraint, expr, allowed)

			for i, value := range allowed {
				if err := tc.insert(ctx, db.Handle, i, value); err != nil {
					t.Fatalf("allowed %s value %q was rejected: %v", tc.column, value, err)
				}
			}

			err := tc.insert(ctx, db.Handle, len(allowed), tc.invalid)
			if err == nil {
				t.Fatalf("out-of-vocabulary %s value %q was accepted; want CONSTRAINT %s violation",
					tc.column, tc.invalid, tc.constraint)
			}
			if !isSQLiteConstraintViolation(err) {
				t.Fatalf("out-of-vocabulary %s value %q error = %v; want a CHECK constraint violation",
					tc.column, tc.invalid, err)
			}
			t.Logf("out-of-vocabulary %s value %q rejected: %v", tc.column, tc.invalid, err)
		})
	}
}

// TestPostgresDDLDeclaresTheSameEnumeratedChecks pins the authoritative
// Postgres file to the same named CHECKs and allowed sets as the SQLite
// fixture, so the two dialects cannot drift before the container receipt runs.
func TestPostgresDDLDeclaresTheSameEnumeratedChecks(t *testing.T) {
	script, err := os.ReadFile(repoPath(t, postgresMigration))
	if err != nil {
		t.Fatalf("read %s: %v", postgresMigration, err)
	}
	checks := parseNamedChecks(stripLineComments(string(script)))
	for _, tc := range enumeratedColumns {
		expr, ok := checks[tc.constraint]
		if !ok {
			t.Fatalf("%s does not declare CONSTRAINT %s CHECK; declared named checks: %v",
				postgresMigration, tc.constraint, sortedCheckNames(checks))
		}
		allowed := inListValues(t, expr)
		assertSameSet(t, tc.constraint+" allowed set", allowed, tc.allowed)
		t.Logf("%s declares %s CHECK (%s) allows %v", postgresMigration, tc.constraint, expr, allowed)
	}
}

// sqliteColumn reports whether column exists in table and, when it does,
// whether it is declared NOT NULL.
func sqliteColumn(t *testing.T, db *sql.DB, table, column string) (notNull, found bool) {
	t.Helper()
	rows, err := db.QueryContext(context.Background(), "PRAGMA table_info("+sqliteIdent(table)+")")
	if err != nil {
		t.Fatalf("read columns of %q: %v", table, err)
	}
	defer rows.Close()

	for rows.Next() {
		var (
			cid   int
			name  string
			typ   string
			nn    int
			dflt  sql.NullString
			pkOrd int
		)
		if err := rows.Scan(&cid, &name, &typ, &nn, &dflt, &pkOrd); err != nil {
			t.Fatalf("scan %q column: %v", table, err)
		}
		if strings.EqualFold(name, column) {
			return nn != 0, true
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate %q columns: %v", table, err)
	}
	return false, false
}

// declaredNamedChecks parses the named CHECK constraints out of the CREATE
// TABLE text SQLite stores. SQLite exposes CHECKs only through sqlite_master.
func declaredNamedChecks(t *testing.T, db *sql.DB, table string) map[string]string {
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
	return parseNamedChecks(stripLineComments(ddl.String))
}

var namedCheckRE = regexp.MustCompile(`(?is)CONSTRAINT\s+"?([A-Za-z_][A-Za-z0-9_]*)"?\s+CHECK\s*`)

// parseNamedChecks extracts CONSTRAINT <name> CHECK (<expr>) declarations from
// a CREATE TABLE statement, skipping string literals and quoted identifiers.
func parseNamedChecks(ddl string) map[string]string {
	out := make(map[string]string)
	for _, loc := range namedCheckRE.FindAllStringSubmatchIndex(ddl, -1) {
		name := strings.ToLower(ddl[loc[2]:loc[3]])
		open := loc[1]
		for open < len(ddl) && isSQLSpace(ddl[open]) {
			open++
		}
		if open >= len(ddl) || ddl[open] != '(' {
			continue
		}
		expr, _, ok := readParenExpr(ddl, open)
		if !ok {
			continue
		}
		out[name] = expr
	}
	return out
}

// readParenExpr returns the text inside the parentheses that open at index
// open and the index just past the closing parenthesis.
func readParenExpr(s string, open int) (inner string, end int, ok bool) {
	if open >= len(s) || s[open] != '(' {
		return "", open, false
	}
	depth := 0
	for i := open; i < len(s); {
		switch s[i] {
		case '\'':
			i = skipSingleQuoted(s, i)
			continue
		case '"':
			i = skipDoubleQuoted(s, i)
			continue
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return s[open+1 : i], i + 1, true
			}
		}
		i++
	}
	return "", len(s), false
}

func skipSingleQuoted(s string, start int) int {
	i := start + 1
	for i < len(s) {
		if s[i] != '\'' {
			i++
			continue
		}
		if i+1 < len(s) && s[i+1] == '\'' {
			i += 2
			continue
		}
		return i + 1
	}
	return len(s)
}

func skipDoubleQuoted(s string, start int) int {
	i := start + 1
	for i < len(s) {
		if s[i] != '"' {
			i++
			continue
		}
		if i+1 < len(s) && s[i+1] == '"' {
			i += 2
			continue
		}
		return i + 1
	}
	return len(s)
}

func isSQLSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v'
}

var inListPrefixRE = regexp.MustCompile(`(?is)^\s*"?([A-Za-z_][A-Za-z0-9_]*)"?\s+IN\s*$`)

// inListValues parses an expression that must be exactly IN ('a', 'b', ...)
// and returns the quoted values. Anything else is rejected, so a CHECK cannot
// silently accept a wider or non-enumerated set.
func inListValues(t *testing.T, expr string) []string {
	t.Helper()
	trimmed := strings.TrimSpace(expr)
	open := -1
	for i := 0; i < len(trimmed); i++ {
		switch trimmed[i] {
		case '\'':
			i = skipSingleQuoted(trimmed, i) - 1
			continue
		case '"':
			i = skipDoubleQuoted(trimmed, i) - 1
			continue
		case '(':
			open = i
		}
		if open >= 0 {
			break
		}
	}
	if open < 0 || !inListPrefixRE.MatchString(trimmed[:open]) {
		t.Fatalf("CHECK expression %q does not constrain exactly one column with IN (...)", expr)
	}
	inner, end, ok := readParenExpr(trimmed, open)
	if !ok || strings.TrimSpace(trimmed[end:]) != "" {
		t.Fatalf("CHECK expression %q is not a single IN (...) list", expr)
	}
	return quotedValues(t, inner)
}

// quotedValues parses a comma-separated list of single-quoted SQL strings.
func quotedValues(t *testing.T, inner string) []string {
	t.Helper()
	var values []string
	expectValue := true
	i := 0
	for i < len(inner) {
		c := inner[i]
		if isSQLSpace(c) {
			i++
			continue
		}
		if c == ',' {
			if expectValue {
				t.Fatalf("CHECK IN list %q has a leading or doubled comma", inner)
			}
			expectValue = true
			i++
			continue
		}
		if c != '\'' || !expectValue {
			t.Fatalf("CHECK IN list %q has an unexpected token at %q; only quoted values are allowed",
				inner, inner[i:])
		}
		var b strings.Builder
		j := i + 1
		for j < len(inner) {
			if inner[j] != '\'' {
				b.WriteByte(inner[j])
				j++
				continue
			}
			if j+1 < len(inner) && inner[j+1] == '\'' {
				b.WriteByte('\'')
				j += 2
				continue
			}
			break
		}
		if j >= len(inner) {
			t.Fatalf("CHECK IN list %q has an unterminated string literal", inner)
		}
		values = append(values, b.String())
		expectValue = false
		i = j + 1
	}
	if len(values) == 0 {
		t.Fatalf("CHECK IN list %q is empty", inner)
	}
	if expectValue {
		t.Fatalf("CHECK IN list %q has a trailing comma", inner)
	}
	return values
}

func assertSameSet(t *testing.T, what string, got, want []string) {
	t.Helper()
	g := append([]string(nil), got...)
	w := append([]string(nil), want...)
	sort.Strings(g)
	sort.Strings(w)
	if strings.Join(g, "\x00") != strings.Join(w, "\x00") {
		t.Fatalf("%s = %v, want exactly the signed vocabulary %v", what, g, w)
	}
}

func sortedCheckNames(m map[string]string) []string {
	names := make([]string, 0, len(m))
	for name := range m {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
