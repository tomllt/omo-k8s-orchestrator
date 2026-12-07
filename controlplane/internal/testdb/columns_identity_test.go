package testdb_test

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/testdb"
)

// signedUserColumns is the PRD 13.1 users definition verbatim, in declaration
// order, after the SQLite derivation documented at the top of the fixture:
// text PRIMARY KEY -> TEXT NOT NULL PRIMARY KEY, timestamptz -> TEXT.
var signedUserColumns = []signedColumn{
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
}

// signedProjectColumns is the PRD 13.1 projects definition verbatim.
var signedProjectColumns = []signedColumn{
	{"id", "text", true},
	{"name", "text", true},
	{"org", "text", true},
	{"trust_domain", "text", true},
	{"status", "text", true},
	{"max_concurrency", "integer", true},
	{"version", "integer", true},
	{"allowed_resource_profiles", "text", false},
	{"created_at", "text", true},
}

// signedProjectRepoColumns is the PRD 13.1 project_repos definition verbatim.
var signedProjectRepoColumns = []signedColumn{
	{"project_id", "text", true},
	{"repo_url", "text", true},
	{"default_branch", "text", true},
	{"write_policy", "text", true},
	{"allowed", "boolean", true},
}

// signedProjectMemberColumns is the PRD 13.1 project_members definition
// verbatim.
var signedProjectMemberColumns = []signedColumn{
	{"project_id", "text", true},
	{"user_id", "text", true},
	{"role", "text", true},
	{"granted_by", "text", true},
	{"granted_at", "text", true},
}

// identityTable binds one PRD 13.1 table's SQLite signed columns, Postgres
// declared type spellings and foreign keys.
type identityTable struct {
	name    string
	columns []signedColumn
	pgTypes []string
	fks     []signedForeignKey
}

var signedIdentityTables = []identityTable{
	{
		name:    "users",
		columns: signedUserColumns,
		pgTypes: []string{
			"text", "text", "text", "text", "text", "text",
			"timestamptz", "timestamptz", "timestamptz", "timestamptz",
		},
	},
	{
		name:    "projects",
		columns: signedProjectColumns,
		pgTypes: []string{"text", "text", "text", "text", "text", "int", "bigint", "jsonb", "timestamptz"},
	},
	{
		name:    "project_repos",
		columns: signedProjectRepoColumns,
		pgTypes: []string{"text", "text", "text", "text", "boolean"},
		fks:     []signedForeignKey{{"project_id", "projects", "id"}},
	},
	{
		name:    "project_members",
		columns: signedProjectMemberColumns,
		pgTypes: []string{"text", "text", "text", "text", "timestamptz"},
		fks: []signedForeignKey{
			{"project_id", "projects", "id"},
			{"user_id", "users", "id"},
			{"granted_by", "users", "id"},
		},
	},
}

// TestIdentityTablesSignedColumns applies the derived SQLite fixture and
// compares users, projects, project_repos and project_members column by
// column (name, canonical type, NOT NULL, declaration order) with PRD 13.1.
func TestIdentityTablesSignedColumns(t *testing.T) {
	db := testdb.NewIsolated(t)
	if err := db.ApplyMigrationsFile(repoPath(t, sqliteMigration)); err != nil {
		t.Fatalf("apply %s to %q: %v", sqliteMigration, db.Name, err)
	}

	for _, tc := range signedIdentityTables {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			got := sqliteSignedColumns(t, db.Handle, tc.name)
			t.Logf("%s columns (%d): %s", tc.name, len(got), formatSignedColumns(got))
			assertSignedColumns(t, tc.name, got, tc.columns)
		})
	}
}

// TestIdentityTablesForeignKeys requires the signed foreign keys in the SQLite
// fixture, both declared and enforced: project_repos.project_id -> projects(id)
// and project_members.{project_id,user_id,granted_by} -> projects(id) /
// users(id). users and projects have no foreign keys in PRD 13.1.
func TestIdentityTablesForeignKeys(t *testing.T) {
	db := testdb.NewIsolated(t)
	if err := db.ApplyMigrationsFile(repoPath(t, sqliteMigration)); err != nil {
		t.Fatalf("apply %s to %q: %v", sqliteMigration, db.Name, err)
	}
	ctx := context.Background()

	for _, tc := range signedIdentityTables {
		tc := tc
		t.Run(tc.name+"/declared", func(t *testing.T) {
			got := sqliteForeignKeys(t, db.Handle, tc.name)
			assertForeignKeys(t, tc.name, got, tc.fks)
			t.Logf("%s declares foreign keys %v", tc.name, got)
		})
	}

	mustExec(t, db.Handle, `INSERT INTO users (id, email, password_hash) VALUES ('usr_identity_fk', 'identity-fk@example.test', 'hash')`)
	mustExec(t, db.Handle, `INSERT INTO users (id, email, password_hash) VALUES ('usr_identity_fk2', 'identity-fk2@example.test', 'hash')`)
	mustExec(t, db.Handle, `INSERT INTO projects (id, name, org, trust_domain) VALUES ('prj_identity_fk', 'Identity FK', 'org', 'example.test')`)
	mustExec(t, db.Handle, `INSERT INTO project_repos (project_id, repo_url, default_branch) VALUES ('prj_identity_fk', 'https://example.test/repo.git', 'main')`)
	mustExec(t, db.Handle, `INSERT INTO project_members (project_id, user_id, role, granted_by) VALUES ('prj_identity_fk', 'usr_identity_fk', 'owner', 'usr_identity_fk')`)

	for _, tc := range []struct {
		name string
		sql  string
		fk   signedForeignKey
	}{
		{
			name: "project_repos.project_id",
			sql:  `INSERT INTO project_repos (project_id, repo_url, default_branch) VALUES ('prj_identity_absent', 'https://example.test/x.git', 'main')`,
			fk:   signedForeignKey{"project_id", "projects", "id"},
		},
		{
			name: "project_members.project_id",
			sql:  `INSERT INTO project_members (project_id, user_id, role, granted_by) VALUES ('prj_identity_absent', 'usr_identity_fk', 'owner', 'usr_identity_fk')`,
			fk:   signedForeignKey{"project_id", "projects", "id"},
		},
		{
			name: "project_members.user_id",
			sql:  `INSERT INTO project_members (project_id, user_id, role, granted_by) VALUES ('prj_identity_fk', 'usr_identity_absent', 'owner', 'usr_identity_fk')`,
			fk:   signedForeignKey{"user_id", "users", "id"},
		},
		{
			name: "project_members.granted_by",
			sql:  `INSERT INTO project_members (project_id, user_id, role, granted_by) VALUES ('prj_identity_fk', 'usr_identity_fk2', 'owner', 'usr_identity_absent')`,
			fk:   signedForeignKey{"granted_by", "users", "id"},
		},
	} {
		tc := tc
		t.Run(tc.name+"/enforced", func(t *testing.T) {
			_, err := db.Handle.ExecContext(ctx, tc.sql)
			if err == nil || !isSQLiteConstraintViolation(err) || !strings.Contains(err.Error(), "FOREIGN KEY") {
				t.Fatalf("insert violating %s error = %v, want a FOREIGN KEY violation", tc.name, err)
			}
			t.Logf("%s enforced: %v", tc.name, err)
		})
	}
}

// TestPostgresDDLDeclaresIdentityTables pins the authoritative Postgres file to
// the same four column name lists in the same order, the same PRD type
// spellings and the same foreign keys as the SQLite fixture.
func TestPostgresDDLDeclaresIdentityTables(t *testing.T) {
	script, err := os.ReadFile(repoPath(t, postgresMigration))
	if err != nil {
		t.Fatalf("read %s: %v", postgresMigration, err)
	}
	body := stripLineComments(string(script))

	for _, tc := range signedIdentityTables {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			got := postgresColumnNames(t, body, tc.name)
			want := signedColumnNames(tc.columns)
			if strings.Join(got, ",") != strings.Join(want, ",") {
				t.Fatalf("%s columns = %v, want signed order %v", postgresMigration, got, want)
			}

			columns := postgresColumns(t, body, tc.name)
			for i, col := range tc.columns {
				fields := strings.Fields(columns[col.Name])
				if len(fields) == 0 {
					t.Fatalf("%s %s.%s has no definition", postgresMigration, tc.name, col.Name)
				}
				if gotType := strings.ToLower(fields[0]); gotType != tc.pgTypes[i] {
					t.Fatalf("%s %s.%s type = %q, want %q", postgresMigration, tc.name, col.Name, gotType, tc.pgTypes[i])
				}
			}

			for _, fk := range tc.fks {
				if !referencesTable(columns[fk.Column], fk.RefTable) {
					t.Fatalf("%s %s.%s = %q, want REFERENCES %s(%s)",
						postgresMigration, tc.name, fk.Column, columns[fk.Column], fk.RefTable, fk.RefColumn)
				}
			}
			if got, want := strings.Count(strings.ToUpper(postgresTableBody(t, body, tc.name)), "REFERENCES"), len(tc.fks); got != want {
				t.Fatalf("%s %s declares %d REFERENCES, want %d", postgresMigration, tc.name, got, want)
			}

			t.Logf("%s declares %s columns (%d): %s; foreign keys %v",
				postgresMigration, tc.name, len(got), strings.Join(got, ", "), tc.fks)
		})
	}
}

// assertForeignKeys compares the declared foreign keys as a set: order is not
// part of the PRD contract, but every signed key must be present exactly once
// and no extra key may exist.
func assertForeignKeys(t *testing.T, table string, got, want []signedForeignKey) {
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
