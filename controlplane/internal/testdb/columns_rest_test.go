package testdb_test

import (
	"context"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/testdb"
)

// restTable is one of the PRD 13.1 tables this unit completes. columns is the
// signed column set after the SQLite derivation documented at the top of the
// fixture; pgTypes is the same column list in the authoritative Postgres
// spelling; fks is the complete signed foreign-key set (order carries no
// meaning because PRAGMA reports it by its own id ordering).
type restTable struct {
	name    string
	columns []signedColumn
	pgTypes []string
	fks     []signedForeignKey
}

// signedRestTables is the PRD 13.1 CREATE TABLE contract for the thirteen
// tables that were still scaffolds before this unit, in signed declaration
// order. It is copied from the PRD blocks verbatim (text -> text, jsonb -> text,
// timestamptz -> text, int/bigint/bigserial -> integer for the SQLite fixture;
// the Postgres file keeps the PRD spellings).
//
// tasks and attempts are already complete and are pinned by columns_test.go, so
// they are deliberately absent here.
var signedRestTables = []restTable{
	{
		name: "users",
		columns: []signedColumn{
			{"id", "text", true},
			{"email", "text", true},
			{"password_hash", "text", true},
			{"status", "text", true},
			{"refresh_token_hash", "text", false},
			{"refresh_token_sid", "text", false},
			{"refresh_token_expires_at", "text", false},
			{"refresh_token_rotated_at", "text", false},
			{"created_at", "text", true},
			{"updated_at", "text", true},
		},
		pgTypes: []string{
			"text", "text", "text", "text", "text", "text",
			"timestamptz", "timestamptz", "timestamptz", "timestamptz",
		},
	},
	{
		name: "projects",
		columns: []signedColumn{
			{"id", "text", true},
			{"name", "text", true},
			{"org", "text", true},
			{"trust_domain", "text", true},
			{"status", "text", true},
			{"max_concurrency", "integer", true},
			{"version", "integer", true},
			{"allowed_resource_profiles", "text", false},
			{"created_at", "text", true},
		},
		pgTypes: []string{"text", "text", "text", "text", "text", "int", "bigint", "jsonb", "timestamptz"},
	},
	{
		name: "project_repos",
		columns: []signedColumn{
			{"project_id", "text", true},
			{"repo_url", "text", true},
			{"default_branch", "text", true},
			{"write_policy", "text", true},
			{"allowed", "boolean", true},
		},
		pgTypes: []string{"text", "text", "text", "text", "boolean"},
		fks:     []signedForeignKey{{"project_id", "projects", "id"}},
	},
	{
		name: "project_members",
		columns: []signedColumn{
			{"project_id", "text", true},
			{"user_id", "text", true},
			{"role", "text", true},
			{"granted_by", "text", true},
			{"granted_at", "text", true},
		},
		pgTypes: []string{"text", "text", "text", "text", "timestamptz"},
		fks: []signedForeignKey{
			{"project_id", "projects", "id"},
			{"user_id", "users", "id"},
			{"granted_by", "users", "id"},
		},
	},
	{
		name: "project_credentials",
		columns: []signedColumn{
			{"project_id", "text", true},
			{"name", "text", true},
			{"cipher_ref", "text", true},
			{"fingerprint", "text", true},
			{"updated_at", "text", true},
		},
		pgTypes: []string{"text", "text", "text", "text", "timestamptz"},
		fks:     []signedForeignKey{{"project_id", "projects", "id"}},
	},
	{
		name: "project_template_map",
		columns: []signedColumn{
			{"project_id", "text", true},
			{"category", "text", true},
			{"template_id", "text", true},
			{"template_version", "text", true},
		},
		pgTypes: []string{"text", "text", "text", "text", "boolean"},
		fks:     []signedForeignKey{{"project_id", "projects", "id"}},
	},
	{
		name: "templates",
		columns: []signedColumn{
			{"id", "text", true},
			{"version", "text", true},
			{"spec", "text", true},
			{"content_hash", "text", true},
			{"impact_list", "text", false},
			{"published_at", "text", false},
		},
		pgTypes: []string{"text", "text", "jsonb", "text", "jsonb", "timestamptz"},
	},
	{
		name: "repo_locks",
		columns: []signedColumn{
			{"project_id", "text", true},
			{"repo_url", "text", true},
			{"task_id", "text", true},
			{"acquired_at", "text", true},
			{"released_at", "text", false},
		},
		pgTypes: []string{"text", "text", "text", "timestamptz", "timestamptz"},
		fks:     []signedForeignKey{{"task_id", "tasks", "id"}},
	},
	{
		name: "task_events",
		columns: []signedColumn{
			{"task_id", "text", true},
			{"attempt_id", "text", false},
			{"cursor", "integer", true},
			{"type", "text", true},
			{"at", "text", true},
			{"payload", "text", true},
		},
		pgTypes: []string{"text", "text", "bigint", "text", "timestamptz", "jsonb"},
		fks: []signedForeignKey{{"task_id", "attempts", "task_id"}, {"attempt_id", "attempts", "id"}},
	},
	{
		name: "commands",
		columns: []signedColumn{
			{"id", "text", true},
			{"task_id", "text", true},
			{"attempt_id", "text", false},
			{"session_id", "text", false},
			{"expected_turn", "text", false},
			{"type", "text", true},
			{"state", "text", true},
			{"reject_reason", "text", false},
			{"payload", "text", false},
			{"recorded_at", "text", true},
			{"updated_at", "text", true},
		},
		pgTypes: []string{
			"text", "text", "text", "text", "text", "text",
			"text", "text", "jsonb", "timestamptz", "timestamptz",
		},
		fks: []signedForeignKey{
			{"task_id", "attempts", "task_id"},
			{"attempt_id", "attempts", "id"},
			{"task_id", "tasks", "id"},
		},
	},
	{
		name: "artifacts",
		columns: []signedColumn{
			{"id", "text", true},
			{"task_id", "text", true},
			{"attempt_id", "text", true},
			{"kind", "text", true},
			{"uri", "text", true},
			{"sha256", "text", true},
			{"bytes", "integer", true},
			{"created_at", "text", true},
		},
		pgTypes: []string{"text", "text", "text", "text", "text", "text", "bigint", "timestamptz"},
		fks:     []signedForeignKey{{"task_id", "tasks", "id"}},
	},
	{
		name: "task_reviews",
		columns: []signedColumn{
			{"id", "text", true},
			{"task_id", "text", true},
			{"reviewer_id", "text", true},
			{"decision", "text", true},
			{"reason", "text", false},
			{"at", "text", true},
		},
		pgTypes: []string{"text", "text", "text", "text", "text", "timestamptz"},
		fks: []signedForeignKey{
			{"task_id", "tasks", "id"},
			{"reviewer_id", "users", "id"},
		},
	},
	{
		name: "audit_log",
		columns: []signedColumn{
			{"id", "integer", true},
			{"actor", "text", true},
			{"actor_role", "text", true},
			{"project_id", "text", false},
			{"task_id", "text", false},
			{"action", "text", true},
			{"command_id", "text", false},
			{"outcome", "text", true},
			{"at", "text", true},
			{"detail", "text", false},
		},
		pgTypes: []string{
			"bigserial", "text", "text", "text", "text", "text",
			"text", "text", "timestamptz", "jsonb",
		},
	},
}

// TestRemainingTablesSignedColumns applies the derived SQLite fixture and
// compares every one of the thirteen tables column by column - name, canonical
// type, NOT NULL and declaration order - with the signed PRD 13.1 list. Every
// table runs as its own subtest so a red run reports the first failing line per
// table.
func TestRemainingTablesSignedColumns(t *testing.T) {
	db := testdb.NewIsolated(t)
	if err := db.ApplyMigrationsFile(repoPath(t, sqliteMigration)); err != nil {
		t.Fatalf("apply %s to %q: %v", sqliteMigration, db.Name, err)
	}

	for _, tc := range signedRestTables {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			got := sqliteSignedColumns(t, db.Handle, tc.name)
			t.Logf("%s columns (%d): %s", tc.name, len(got), formatSignedColumns(got))
			assertSignedColumns(t, tc.name, got, tc.columns)
		})
	}
}

// TestRemainingTablesForeignKeys requires every foreign key the PRD declares
// on the thirteen tables, both declared in the fixture and enforced. Tables
// with no signed foreign key must declare none, so an invented reference fails
// too.
func TestRemainingTablesForeignKeys(t *testing.T) {
	db := testdb.NewIsolated(t)
	if err := db.ApplyMigrationsFile(repoPath(t, sqliteMigration)); err != nil {
		t.Fatalf("apply %s to %q: %v", sqliteMigration, db.Name, err)
	}

	for _, tc := range signedRestTables {
		tc := tc
		t.Run(tc.name+"/declared", func(t *testing.T) {
			got := sqliteForeignKeys(t, db.Handle, tc.name)
			assertRestForeignKeys(t, tc.name, got, tc.fks)
			t.Logf("%s declares foreign keys %v", tc.name, got)
		})
	}

	const seedSQL = `
INSERT INTO users (id, email, password_hash, status)
VALUES ('usr_rest_fk', 'rest-fk@example.test', 'hash', 'active');
INSERT INTO users (id, email, password_hash, status)
VALUES ('usr_rest_fk2', 'rest-fk2@example.test', 'hash', 'active');
INSERT INTO projects (id, name, org, trust_domain)
VALUES ('prj_rest_fk', 'Rest FK', 'org', 'example.test');
INSERT INTO tasks (id, project_id, status, template_id, template_version, template_hash)
VALUES ('tsk_rest_fk', 'prj_rest_fk', 'queued', 'tpl1', 'v1', 'h1');
`

	// One fresh database per case so the control row and the violating row
	// cannot collide on a primary key and each violation is attributable to
	// exactly one foreign key.
	for _, tc := range []struct {
		name    string
		control string
		invalid string
		fk      signedForeignKey
	}{
		{
			name:    "project_credentials.project_id",
			control: `INSERT INTO project_credentials (project_id, name, cipher_ref, fingerprint) VALUES ('prj_rest_fk', 'cred', 'vault://key', 'fp')`,
			invalid: `INSERT INTO project_credentials (project_id, name, cipher_ref, fingerprint) VALUES ('prj_rest_absent', 'cred', 'vault://key', 'fp')`,
			fk:      signedForeignKey{"project_id", "projects", "id"},
		},
		{
			name:    "project_template_map.project_id",
			control: `INSERT INTO project_template_map (project_id, category, template_id, template_version) VALUES ('prj_rest_fk', 'backend', 'tpl', 'v1')`,
			invalid: `INSERT INTO project_template_map (project_id, category, template_id, template_version) VALUES ('prj_rest_absent', 'backend', 'tpl', 'v1')`,
			fk:      signedForeignKey{"project_id", "projects", "id"},
		},
		{
			name:    "repo_locks.task_id",
			control: `INSERT INTO repo_locks (project_id, repo_url, task_id) VALUES ('prj_rest_fk', 'https://example.test/repo.git', 'tsk_rest_fk')`,
			invalid: `INSERT INTO repo_locks (project_id, repo_url, task_id) VALUES ('prj_rest_fk', 'https://example.test/repo-other.git', 'tsk_rest_absent')`,
			fk:      signedForeignKey{"task_id", "tasks", "id"},
		},
		{
			name:    "commands.task_id",
			control: `INSERT INTO commands (id, task_id, type, state) VALUES ('cmd_rest_ok', 'tsk_rest_fk', 'cancel', 'recorded')`,
			invalid: `INSERT INTO commands (id, task_id, type, state) VALUES ('cmd_rest_bad', 'tsk_rest_absent', 'cancel', 'recorded')`,
			fk:      signedForeignKey{"task_id", "tasks", "id"},
		},
		{
			name:    "artifacts.task_id",
			control: `INSERT INTO artifacts (id, task_id, attempt_id, kind, uri, sha256, bytes) VALUES ('art_rest_ok', 'tsk_rest_fk', 'att_rest', 'patch', 'task/attempt/patch', 'sha', 1)`,
			invalid: `INSERT INTO artifacts (id, task_id, attempt_id, kind, uri, sha256, bytes) VALUES ('art_rest_bad', 'tsk_rest_absent', 'att_rest', 'patch', 'task/attempt/patch', 'sha', 1)`,
			fk:      signedForeignKey{"task_id", "tasks", "id"},
		},
		{
			name:    "task_reviews.task_id",
			control: `INSERT INTO task_reviews (id, task_id, reviewer_id, decision) VALUES ('rev_rest_task_ok', 'tsk_rest_fk', 'usr_rest_fk', 'accepted')`,
			invalid: `INSERT INTO task_reviews (id, task_id, reviewer_id, decision) VALUES ('rev_rest_task_bad', 'tsk_rest_absent', 'usr_rest_fk', 'accepted')`,
			fk:      signedForeignKey{"task_id", "tasks", "id"},
		},
		{
			name:    "task_reviews.reviewer_id",
			control: `INSERT INTO task_reviews (id, task_id, reviewer_id, decision) VALUES ('rev_rest_reviewer_ok', 'tsk_rest_fk', 'usr_rest_fk', 'accepted')`,
			invalid: `INSERT INTO task_reviews (id, task_id, reviewer_id, decision) VALUES ('rev_rest_reviewer_bad', 'tsk_rest_fk', 'usr_rest_absent', 'rejected')`,
			fk:      signedForeignKey{"reviewer_id", "users", "id"},
		},
	} {
		tc := tc
		t.Run(tc.name+"/enforced", func(t *testing.T) {
			db := testdb.NewIsolated(t)
			if err := db.ApplyMigrationsFile(repoPath(t, sqliteMigration)); err != nil {
				t.Fatalf("apply %s to %q: %v", sqliteMigration, db.Name, err)
			}
			ctx := context.Background()
			if _, err := db.Handle.ExecContext(ctx, seedSQL); err != nil {
				t.Fatalf("seed foreign-key parents: %v", err)
			}
			if _, err := db.Handle.ExecContext(ctx, tc.control); err != nil {
				t.Fatalf("control insert rejected: %v", err)
			}
			_, err := db.Handle.ExecContext(ctx, tc.invalid)
			if err == nil || !isSQLiteConstraintViolation(err) || !strings.Contains(err.Error(), "FOREIGN KEY") {
				t.Fatalf("insert violating %s error = %v, want a FOREIGN KEY violation", tc.name, err)
			}
			t.Logf("%s enforced: %v", tc.name, err)
		})
	}
}

// TestPostgresDDLDeclaresRemainingTables pins the authoritative Postgres file
// to the same thirteen column name lists in the same order, the PRD type
// spellings, the signed NOT NULL/nullability and every signed foreign key.
func TestPostgresDDLDeclaresRemainingTables(t *testing.T) {
	script, err := os.ReadFile(repoPath(t, postgresMigration))
	if err != nil {
		t.Fatalf("read %s: %v", postgresMigration, err)
	}
	body := stripLineComments(string(script))

	for _, tc := range signedRestTables {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			got := postgresColumnNames(t, body, tc.name)
			want := signedColumnNames(tc.columns)
			if strings.Join(got, ",") != strings.Join(want, ",") {
				t.Fatalf("%s columns = %v, want signed order %v", postgresMigration, got, want)
			}

			columns := postgresColumns(t, body, tc.name)
			pk := postgresPrimaryKeyColumns(t, body, tc.name)
			for i, col := range tc.columns {
				fields := strings.Fields(columns[col.Name])
				if len(fields) == 0 {
					t.Fatalf("%s %s.%s has no definition", postgresMigration, tc.name, col.Name)
				}
				if gotType := strings.ToLower(fields[0]); gotType != tc.pgTypes[i] {
					t.Fatalf("%s %s.%s type = %q, want %q", postgresMigration, tc.name, col.Name, gotType, tc.pgTypes[i])
				}
				explicitNotNull := regexp.MustCompile(`(?is)\bNOT\s+NULL\b`).MatchString(columns[col.Name])
				inPK := containsString(pk, col.Name)
				if col.NotNull && !explicitNotNull && !inPK {
					t.Fatalf("%s %s.%s = %q, want NOT NULL or a primary-key member", postgresMigration, tc.name, col.Name, columns[col.Name])
				}
				if !col.NotNull && (explicitNotNull || inPK) {
					t.Fatalf("%s %s.%s = %q, want a nullable non-key column", postgresMigration, tc.name, col.Name, columns[col.Name])
				}
			}

			bodyText := postgresTableBody(t, body, tc.name)
			for _, fk := range tc.fks {
				if fk.RefTable == "attempts" {
					if !strings.Contains(bodyText, "FOREIGN KEY (task_id, attempt_id) REFERENCES attempts(task_id, id)") {
						t.Fatalf("%s %s missing composite FK to attempts(task_id, id)", postgresMigration, tc.name)
					}
					continue
				}
				if !referencesTable(columns[fk.Column], fk.RefTable) {
					t.Fatalf("%s %s.%s = %q, want REFERENCES %s(%s)",
						postgresMigration, tc.name, fk.Column, columns[fk.Column], fk.RefTable, fk.RefColumn)
				}
			}
			wantRefs := len(tc.fks)
			if tc.name == "task_events" || tc.name == "commands" {
				wantRefs-- // composite FK (task_id, attempt_id) is one REFERENCES clause
			}
			if got := strings.Count(strings.ToUpper(bodyText), "REFERENCES"); got != wantRefs {
				t.Fatalf("%s %s declares %d REFERENCES, want %d", postgresMigration, tc.name, got, wantRefs)
			}

			t.Logf("%s declares %s columns (%d): %s; foreign keys %v",
				postgresMigration, tc.name, len(got), strings.Join(got, ", "), tc.fks)
		})
	}
}

// assertRestForeignKeys compares signed foreign keys as a multiset: PRAGMA
// orders them by its own id, not by the PRD declaration, but every signed key
// must appear exactly once and no extra key may exist.
func assertRestForeignKeys(t *testing.T, table string, got, want []signedForeignKey) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s foreign keys = %v, want exactly %v", table, got, want)
	}
	remaining := make(map[signedForeignKey]int, len(want))
	for _, fk := range want {
		remaining[fk]++
	}
	for _, fk := range got {
		if remaining[fk] == 0 {
			t.Fatalf("%s foreign keys = %v, want exactly %v", table, got, want)
		}
		remaining[fk]--
	}
}

// postgresPrimaryKeyColumns returns the primary-key columns of one CREATE
// TABLE, accepting either an inline PRIMARY KEY or a table-level PRIMARY KEY
// constraint.
func postgresPrimaryKeyColumns(t *testing.T, ddl, table string) []string {
	t.Helper()
	var cols []string
	for _, item := range splitTableItems(postgresTableBody(t, ddl, table)) {
		trimmed := strings.TrimSpace(item)
		lower := strings.ToLower(trimmed)
		if strings.HasPrefix(lower, "constraint ") {
			rest := strings.TrimSpace(trimmed[len("constraint"):])
			fields := strings.Fields(rest)
			if len(fields) == 0 {
				continue
			}
			rest = strings.TrimSpace(rest[len(fields[0]):])
			lower = strings.ToLower(rest)
			if strings.HasPrefix(lower, "primary key") {
				if open := strings.Index(item, "("); open >= 0 {
					if inner, _, ok := readParenExpr(item, open); ok {
						cols = append(cols, splitColumnList(inner)...)
					}
				}
			}
			continue
		}
		if strings.HasPrefix(lower, "primary key") {
			if open := strings.Index(item, "("); open >= 0 {
				if inner, _, ok := readParenExpr(item, open); ok {
					cols = append(cols, splitColumnList(inner)...)
				}
			}
		}
	}
	for name, def := range postgresColumns(t, ddl, table) {
		if regexp.MustCompile(`(?is)\bPRIMARY\s+KEY\b`).MatchString(def) {
			cols = append(cols, name)
		}
	}
	return cols
}

func containsString(list []string, want string) bool {
	for _, item := range list {
		if item == want {
			return true
		}
	}
	return false
}
