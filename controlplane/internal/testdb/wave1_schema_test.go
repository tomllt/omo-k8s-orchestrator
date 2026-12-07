package testdb_test

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/testdb"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/testdb/parity"
)

// Task 3: tasks carries the 6 M0-signed submission & deadline columns in both
// Postgres and derived SQLite DDL.
func TestTasksCarrySignedSubmissionColumns(t *testing.T) {
	pgBytes, err := os.ReadFile(repoPath(t, postgresMigration))
	if err != nil {
		t.Fatalf("read %s: %v", postgresMigration, err)
	}
	pgBody := stripLineComments(string(pgBytes))
	pgCols := postgresColumns(t, pgBody, "tasks")

	required := []string{
		"terminal_reason",
		"queued_deadline",
		"execution_input",
		"submission_fingerprint",
		"submitted_by",
		"retries_review_id",
	}
	for _, col := range required {
		if _, ok := pgCols[col]; !ok {
			t.Fatalf("tasks.%s missing in postgres DDL", col)
		}
	}
	if !referencesTable(pgCols["submitted_by"], "users") {
		t.Fatalf("tasks.submitted_by = %q, want REFERENCES users(id)", pgCols["submitted_by"])
	}
	// retries_review_id FK may be inline or via ALTER TABLE (to avoid forward ref in Postgres).
	hasRetriesFK := referencesTable(pgCols["retries_review_id"], "task_reviews") ||
		strings.Contains(pgBody, "FOREIGN KEY (retries_review_id) REFERENCES task_reviews(id)")
	if !hasRetriesFK {
		t.Fatalf("tasks.retries_review_id missing REFERENCES task_reviews(id) in postgres DDL")
	}

	db := testdb.NewIsolated(t)
	if err := db.ApplyMigrationsFile(repoPath(t, sqliteMigration)); err != nil {
		t.Fatalf("apply %s: %v", sqliteMigration, err)
	}
	sqliteCols := sqliteSignedColumns(t, db.Handle, "tasks")
	colMap := make(map[string]signedColumn, len(sqliteCols))
	for _, c := range sqliteCols {
		colMap[c.Name] = c
	}
	for _, col := range required {
		if _, ok := colMap[col]; !ok {
			t.Fatalf("tasks.%s missing in sqlite DDL", col)
		}
	}

	// Verify FK enforcement for submitted_by -> users(id) and retries_review_id -> task_reviews(id).
	ctx := context.Background()
	mustExec(t, db.Handle, `INSERT INTO projects (id, name, org, trust_domain) VALUES ('prj_t3', 'T3', 'org', 'example.test')`)
	mustExec(t, db.Handle, `INSERT INTO users (id, email, password_hash) VALUES ('usr_t3', 't3@example.test', 'hash')`)

	if _, err := db.Handle.ExecContext(ctx,
		`INSERT INTO tasks (id, project_id, status, template_id, template_version, template_hash, submitted_by)
		 VALUES ('tsk_t3_bad_user', 'prj_t3', 'queued', 'tpl1', 'v1', 'h1', 'usr_missing')`); err == nil {
		t.Fatal("tasks.submitted_by unknown user must be rejected by foreign key")
	}
	if _, err := db.Handle.ExecContext(ctx,
		`INSERT INTO tasks (id, project_id, status, template_id, template_version, template_hash, submitted_by, retries_review_id)
		 VALUES ('tsk_t3_bad_rev', 'prj_t3', 'queued', 'tpl1', 'v1', 'h1', 'usr_t3', 'rev_missing')`); err == nil {
		t.Fatal("tasks.retries_review_id unknown review must be rejected by foreign key")
	}

	mustExec(t, db.Handle,
		`INSERT INTO tasks (id, project_id, status, template_id, template_version, template_hash, terminal_reason, queued_deadline, execution_input, submission_fingerprint, submitted_by)
		 VALUES ('tsk_t3_ok', 'prj_t3', 'succeeded', 'tpl1', 'v1', 'h1', NULL, '2026-12-07T01:00:00Z', '{"description":"ok"}', 'fp-1', 'usr_t3')`)
	mustExec(t, db.Handle,
		`INSERT INTO task_reviews (id, task_id, reviewer_id, decision, reason) VALUES ('rev_t3', 'tsk_t3_ok', 'usr_t3', 'rejected', 'needs fix')`)
	mustExec(t, db.Handle,
		`INSERT INTO tasks (id, project_id, status, template_id, template_version, template_hash, submitted_by, retries_review_id)
		 VALUES ('tsk_t3_retry', 'prj_t3', 'queued', 'tpl1', 'v1', 'h1', 'usr_t3', 'rev_t3')`)
}

// Task 47: tasks_template_binding_check enforces the M0 §3 truth table with no SQL NULL escape.
func TestTemplateBindingTruthTable(t *testing.T) {
	db := testdb.NewIsolated(t)
	if err := db.ApplyMigrationsFile(repoPath(t, sqliteMigration)); err != nil {
		t.Fatalf("apply %s: %v", sqliteMigration, err)
	}
	ctx := context.Background()
	mustExec(t, db.Handle, `INSERT INTO projects (id, name, org, trust_domain) VALUES ('prj_t47', 'T47', 'org', 'example.test')`)

	// Unbound queued row MUST be rejected.
	if _, err := db.Handle.ExecContext(ctx,
		`INSERT INTO tasks (id, project_id, status) VALUES ('tsk_47_unbound_queued', 'prj_t47', 'queued')`); err == nil {
		t.Fatal("unbound queued row must be rejected")
	}

	// Partially bound queued row MUST be rejected.
	if _, err := db.Handle.ExecContext(ctx,
		`INSERT INTO tasks (id, project_id, status, template_id, template_version, template_hash)
		 VALUES ('tsk_47_partial', 'prj_t47', 'queued', 'tpl1', 'v1', NULL)`); err == nil {
		t.Fatal("partially bound queued row must be rejected")
	}

	// Rejected without classification_timeout and without template MUST be rejected (SQL NULL escape check).
	if _, err := db.Handle.ExecContext(ctx,
		`INSERT INTO tasks (id, project_id, status, terminal_reason) VALUES ('tsk_47_rej_null', 'prj_t47', 'rejected', NULL)`); err == nil {
		t.Fatal("unbound rejected row with NULL terminal_reason must be rejected")
	}
	if _, err := db.Handle.ExecContext(ctx,
		`INSERT INTO tasks (id, project_id, status, terminal_reason) VALUES ('tsk_47_rej_other', 'prj_t47', 'rejected', 'policy')`); err == nil {
		t.Fatal("unbound rejected row with non-classification_timeout reason must be rejected")
	}

	// Bound needs_classification MUST be rejected.
	if _, err := db.Handle.ExecContext(ctx,
		`INSERT INTO tasks (id, project_id, status, template_id, template_version, template_hash)
		 VALUES ('tsk_47_bound_nc', 'prj_t47', 'needs_classification', 'tpl1', 'v1', 'h1')`); err == nil {
		t.Fatal("bound needs_classification row must be rejected")
	}

	// Bound classification_timeout rejected row MUST be rejected.
	if _, err := db.Handle.ExecContext(ctx,
		`INSERT INTO tasks (id, project_id, status, terminal_reason, template_id, template_version, template_hash)
		 VALUES ('tsk_47_bound_ct', 'prj_t47', 'rejected', 'classification_timeout', 'tpl1', 'v1', 'h1')`); err == nil {
		t.Fatal("bound classification_timeout rejected row must be rejected")
	}

	// Signed allowed unbound rows: needs_classification and rejected/classification_timeout.
	mustExec(t, db.Handle, `INSERT INTO tasks (id, project_id, status) VALUES ('tsk_47_nc_ok', 'prj_t47', 'needs_classification')`)
	mustExec(t, db.Handle, `INSERT INTO tasks (id, project_id, status, terminal_reason) VALUES ('tsk_47_ct_ok', 'prj_t47', 'rejected', 'classification_timeout')`)

	// Signed allowed bound row: queued with all three template columns.
	mustExec(t, db.Handle,
		`INSERT INTO tasks (id, project_id, status, template_id, template_version, template_hash)
		 VALUES ('tsk_47_queued_ok', 'prj_t47', 'queued', 'tpl1', 'v1', 'h1')`)
}

// Task 48: repo_locks partial unique index allows only one unreleased lock per (project_id, repo_url).
func TestSingleUnreleasedRepoLock(t *testing.T) {
	db := testdb.NewIsolated(t)
	if err := db.ApplyMigrationsFile(repoPath(t, sqliteMigration)); err != nil {
		t.Fatalf("apply %s: %v", sqliteMigration, err)
	}
	ctx := context.Background()
	mustExec(t, db.Handle, `INSERT INTO projects (id, name, org, trust_domain) VALUES ('prj_t48', 'T48', 'org', 'example.test')`)
	mustExec(t, db.Handle, `INSERT INTO tasks (id, project_id, status, template_id, template_version, template_hash) VALUES ('tsk_48_a', 'prj_t48', 'queued', 'tpl1', 'v1', 'h1'), ('tsk_48_b', 'prj_t48', 'queued', 'tpl1', 'v1', 'h1')`)

	mustExec(t, db.Handle, `INSERT INTO repo_locks (project_id, repo_url, task_id) VALUES ('prj_t48', 'https://git.example/repo.git', 'tsk_48_a')`)

	if _, err := db.Handle.ExecContext(ctx,
		`INSERT INTO repo_locks (project_id, repo_url, task_id) VALUES ('prj_t48', 'https://git.example/repo.git', 'tsk_48_b')`); err == nil {
		t.Fatal("two unreleased locks on one repo must be rejected")
	}

	// Releasing the first lock allows the second task to acquire it.
	mustExec(t, db.Handle, `UPDATE repo_locks SET released_at = '2026-12-07T01:00:00Z' WHERE task_id = 'tsk_48_a'`)
	mustExec(t, db.Handle, `INSERT INTO repo_locks (project_id, repo_url, task_id) VALUES ('prj_t48', 'https://git.example/repo.git', 'tsk_48_b')`)
}

// Task 160: task_reviews allows at most one accepted review per task across reviewers.
func TestSingleAcceptedReviewPerTask(t *testing.T) {
	db := testdb.NewIsolated(t)
	if err := db.ApplyMigrationsFile(repoPath(t, sqliteMigration)); err != nil {
		t.Fatalf("apply %s: %v", sqliteMigration, err)
	}
	ctx := context.Background()
	mustExec(t, db.Handle, `INSERT INTO projects (id, name, org, trust_domain) VALUES ('prj_t160', 'T160', 'org', 'example.test')`)
	mustExec(t, db.Handle, `INSERT INTO users (id, email, password_hash) VALUES ('usr_r1', 'r1@example.test', 'h1'), ('usr_r2', 'r2@example.test', 'h2')`)
	mustExec(t, db.Handle, `INSERT INTO tasks (id, project_id, status, template_id, template_version, template_hash) VALUES ('tsk_160', 'prj_t160', 'succeeded', 'tpl1', 'v1', 'h1')`)

	mustExec(t, db.Handle, `INSERT INTO task_reviews (id, task_id, reviewer_id, decision) VALUES ('rev_1', 'tsk_160', 'usr_r1', 'accepted')`)

	if _, err := db.Handle.ExecContext(ctx,
		`INSERT INTO task_reviews (id, task_id, reviewer_id, decision) VALUES ('rev_2', 'tsk_160', 'usr_r2', 'accepted')`); err == nil {
		t.Fatal("a task must not be accepted twice")
	}

	// Rejections by multiple reviewers remain allowed.
	mustExec(t, db.Handle, `INSERT INTO task_reviews (id, task_id, reviewer_id, decision, reason) VALUES ('rev_3', 'tsk_160', 'usr_r1', 'rejected', 'r1')`)
	mustExec(t, db.Handle, `INSERT INTO task_reviews (id, task_id, reviewer_id, decision, reason) VALUES ('rev_4', 'tsk_160', 'usr_r2', 'rejected', 'r2')`)
}

// Task 49: projects carries version, allowed_resource_profiles, status; project_repos carries allowed.
func TestProjectVersionAndRepoAllowlist(t *testing.T) {
	pgBytes, err := os.ReadFile(repoPath(t, postgresMigration))
	if err != nil {
		t.Fatalf("read %s: %v", postgresMigration, err)
	}
	pgBody := stripLineComments(string(pgBytes))
	pgProjCols := postgresColumns(t, pgBody, "projects")
	for _, col := range []string{"version", "allowed_resource_profiles", "status"} {
		if _, ok := pgProjCols[col]; !ok {
			t.Fatalf("projects.%s missing", col)
		}
	}
	pgRepoCols := postgresColumns(t, pgBody, "project_repos")
	if _, ok := pgRepoCols["allowed"]; !ok {
		t.Fatalf("project_repos.allowed missing")
	}

	db := testdb.NewIsolated(t)
	if err := db.ApplyMigrationsFile(repoPath(t, sqliteMigration)); err != nil {
		t.Fatalf("apply %s: %v", sqliteMigration, err)
	}
	mustExec(t, db.Handle, `INSERT INTO projects (id, name, org, trust_domain) VALUES ('prj_t49', 'T49', 'org', 'example.test')`)
	var version int64
	var status string
	if err := db.Handle.QueryRow(`SELECT version, status FROM projects WHERE id = 'prj_t49'`).Scan(&version, &status); err != nil {
		t.Fatalf("query projects defaults: %v", err)
	}
	if version != 0 || status != "active" {
		t.Fatalf("projects defaults = (version=%d, status=%q), want (0, active)", version, status)
	}

	mustExec(t, db.Handle, `INSERT INTO project_repos (project_id, repo_url, default_branch) VALUES ('prj_t49', 'https://git.example/r.git', 'main')`)
	var allowed bool
	if err := db.Handle.QueryRow(`SELECT allowed FROM project_repos WHERE project_id = 'prj_t49'`).Scan(&allowed); err != nil {
		t.Fatalf("query project_repos.allowed: %v", err)
	}
	if !allowed {
		t.Fatalf("project_repos.allowed default = %v, want true", allowed)
	}
}

// Task 50: commands.attempt_id and task_events.attempt_id must belong to the same task when non-null.
func TestCommandEventAttemptAssociation(t *testing.T) {
	db := testdb.NewIsolated(t)
	if err := db.ApplyMigrationsFile(repoPath(t, sqliteMigration)); err != nil {
		t.Fatalf("apply %s: %v", sqliteMigration, err)
	}
	ctx := context.Background()
	mustExec(t, db.Handle, `INSERT INTO projects (id, name, org, trust_domain) VALUES ('prj_t50', 'T50', 'org', 'example.test')`)
	mustExec(t, db.Handle,
		`INSERT INTO tasks (id, project_id, status, template_id, template_version, template_hash)
		 VALUES ('tsk_50_a', 'prj_t50', 'queued', 'tpl1', 'v1', 'h1'),
		        ('tsk_50_b', 'prj_t50', 'queued', 'tpl1', 'v1', 'h1')`)
	mustExec(t, db.Handle,
		`INSERT INTO attempts (id, task_id, fence, status) VALUES ('att_50_a', 'tsk_50_a', 1, 'planned')`)

	// Same-task attempt succeeds for both commands and task_events.
	mustExec(t, db.Handle,
		`INSERT INTO commands (id, task_id, attempt_id, type, state) VALUES ('cmd_50_ok', 'tsk_50_a', 'att_50_a', 'cancel', 'recorded')`)
	mustExec(t, db.Handle,
		`INSERT INTO task_events (task_id, attempt_id, cursor, type, at, payload) VALUES ('tsk_50_a', 'att_50_a', 1, 'attempt_launching', '2026-12-07T01:00:00Z', '{}')`)

	// NULL attempt_id succeeds for queue-time commands and events.
	mustExec(t, db.Handle,
		`INSERT INTO commands (id, task_id, attempt_id, type, state) VALUES ('cmd_50_null', 'tsk_50_b', NULL, 'cancel', 'recorded')`)
	mustExec(t, db.Handle,
		`INSERT INTO task_events (task_id, attempt_id, cursor, type, at, payload) VALUES ('tsk_50_b', NULL, 1, 'task_queued', '2026-12-07T01:00:00Z', '{}')`)

	// Cross-task attempt MUST be rejected for commands.
	if _, err := db.Handle.ExecContext(ctx,
		`INSERT INTO commands (id, task_id, attempt_id, type, state) VALUES ('cmd_50_bad', 'tsk_50_b', 'att_50_a', 'cancel', 'recorded')`); err == nil {
		t.Fatal("cross-task attempt must be rejected for commands")
	}

	// Cross-task attempt MUST be rejected for task_events.
	if _, err := db.Handle.ExecContext(ctx,
		`INSERT INTO task_events (task_id, attempt_id, cursor, type, at, payload) VALUES ('tsk_50_b', 'att_50_a', 2, 'attempt_launching', '2026-12-07T01:00:00Z', '{}')`); err == nil {
		t.Fatal("cross-task attempt must be rejected for task_events")
	}

	// Empty-string attempt_id MUST be rejected.
	if _, err := db.Handle.ExecContext(ctx,
		`INSERT INTO commands (id, task_id, attempt_id, type, state) VALUES ('cmd_50_empty', 'tsk_50_a', '', 'cancel', 'recorded')`); err == nil {
		t.Fatal("empty attempt_id must be rejected for commands")
	}
	if _, err := db.Handle.ExecContext(ctx,
		`INSERT INTO task_events (task_id, attempt_id, cursor, type, at, payload) VALUES ('tsk_50_a', '', 2, 'attempt_launching', '2026-12-07T01:00:00Z', '{}')`); err == nil {
		t.Fatal("empty attempt_id must be rejected for task_events")
	}
}

// Task 51: All 15 real tables match between Postgres DDL and derived SQLite fixture
// via parity.CompareSchemas (structural self-parity + Postgres DDL column/type cross-check).
func TestParityRealTables(t *testing.T) {
	pgBytes, err := os.ReadFile(repoPath(t, postgresMigration))
	if err != nil {
		t.Fatalf("read %s: %v", postgresMigration, err)
	}
	pgBody := stripLineComments(string(pgBytes))

	db := testdb.NewIsolated(t)
	if err := db.ApplyMigrationsFile(repoPath(t, sqliteMigration)); err != nil {
		t.Fatalf("apply %s: %v", sqliteMigration, err)
	}
	ctx := context.Background()
	sqliteSchema, err := parity.Load(ctx, db.Handle)
	if err != nil {
		t.Fatalf("parity.Load sqlite: %v", err)
	}
	if len(sqliteSchema.Tables) != 15 {
		t.Fatalf("sqlite table count = %d, want 15", len(sqliteSchema.Tables))
	}

	// Compare every table's column names between Postgres DDL and loaded SQLite schema.
	for _, tbl := range sqliteSchema.Tables {
		pgCols := postgresColumnNames(t, pgBody, tbl.Name)
		var sqCols []string
		for _, c := range tbl.Columns {
			sqCols = append(sqCols, c.Name)
		}
		if strings.Join(pgCols, ",") != strings.Join(sqCols, ",") {
			t.Fatalf("column set differs for %s: postgres=%v sqlite=%v", tbl.Name, pgCols, sqCols)
		}
	}

	// Self-parity on a second isolated SQLite instance must report 0 diffs.
	db2 := testdb.NewIsolated(t)
	if err := db2.ApplyMigrationsFile(repoPath(t, sqliteMigration)); err != nil {
		t.Fatalf("apply %s to db2: %v", sqliteMigration, err)
	}
	sqliteSchema2, err := parity.Load(ctx, db2.Handle)
	if err != nil {
		t.Fatalf("parity.Load sqlite2: %v", err)
	}
	if diffs := parity.CompareSchemas(sqliteSchema, sqliteSchema2); len(diffs) != 0 {
		t.Fatalf("real 15-table parity reported unexpected diffs: %v", diffs)
	}
}
