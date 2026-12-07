package testdb_test

import (
	"context"
	"database/sql"
	"sort"
	"strings"
	"testing"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/testdb"
)

// TestTaskEventsPrimaryKeyIsTaskIDCursor asserts the derived SQLite fixture
// declares the event log primary key as the composite (task_id, cursor), with
// both key columns explicitly NOT NULL, matching the authoritative Postgres
// task_events_pkey contract (PRD 13.2).
func TestTaskEventsPrimaryKeyIsTaskIDCursor(t *testing.T) {
	db := testdb.NewIsolated(t)
	if err := db.ApplyMigrationsFile(repoPath(t, sqliteMigration)); err != nil {
		t.Fatalf("apply %s to %q: %v", sqliteMigration, db.Name, err)
	}

	cols := primaryKeyColumns(t, db.Handle, "task_events")
	got := make([]string, 0, len(cols))
	for _, c := range cols {
		got = append(got, c.name)
	}
	want := []string{"task_id", "cursor"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("task_events primary key columns = %v, want %v", got, want)
	}
	for _, c := range cols {
		if !c.notNull {
			t.Errorf("task_events.%s is a primary-key column but is declared nullable; SQLite would accept NULL in the composite key", c.name)
		}
	}
	t.Logf("task_events primary key columns = %v (both NOT NULL)", got)
}

// TestTaskEventsRejectsDuplicateTaskIDCursor asserts the composite key is
// enforced: the same (task_id, cursor) is rejected, while a new cursor for an
// existing task and an existing cursor for a new task are both accepted.
func TestTaskEventsRejectsDuplicateTaskIDCursor(t *testing.T) {
	db := testdb.NewIsolated(t)
	if err := db.ApplyMigrationsFile(repoPath(t, sqliteMigration)); err != nil {
		t.Fatalf("apply %s to %q: %v", sqliteMigration, db.Name, err)
	}
	ctx := context.Background()

	const insertSQL = `INSERT INTO task_events (task_id, cursor, type, at, payload) VALUES (?, ?, 'test', '2026-12-06T00:00:00Z', '{}')`
	insert := func(taskID string, cursor int64) error {
		_, err := db.Handle.ExecContext(ctx, insertSQL, taskID, cursor)
		return err
	}

	if err := insert("tsk_event_key", 7); err != nil {
		t.Fatalf("insert first event row: %v", err)
	}

	err := insert("tsk_event_key", 7)
	if err == nil {
		t.Fatal("duplicate (task_id, cursor) was accepted; want a primary-key violation")
	}
	if !isSQLiteConstraintViolation(err) {
		t.Fatalf("duplicate (task_id, cursor) error = %v, want a constraint violation", err)
	}
	t.Logf("duplicate (task_id, cursor) rejected: %v", err)

	if err := insert("tsk_event_key", 8); err != nil {
		t.Fatalf("next cursor for the same task was rejected: %v", err)
	}
	if err := insert("tsk_event_key_other", 7); err != nil {
		t.Fatalf("same cursor for a different task was rejected: %v", err)
	}
}

type keyColumn struct {
	name    string
	notNull bool
}

// primaryKeyColumns reads the primary-key columns of table in the order the
// schema declares them, using the same PRAGMA introspection as the parity
// loader.
func primaryKeyColumns(t *testing.T, db *sql.DB, table string) []keyColumn {
	t.Helper()
	rows, err := db.QueryContext(context.Background(), "PRAGMA table_info("+sqliteIdent(table)+")")
	if err != nil {
		t.Fatalf("read primary key columns of %q: %v", table, err)
	}
	defer rows.Close()

	type keyed struct {
		ordinal int
		col     keyColumn
	}
	var pk []keyed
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
		if pkOrd > 0 {
			pk = append(pk, keyed{ordinal: pkOrd, col: keyColumn{name: name, notNull: notNull != 0}})
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate %q columns: %v", table, err)
	}
	sort.Slice(pk, func(i, j int) bool { return pk[i].ordinal < pk[j].ordinal })
	out := make([]keyColumn, 0, len(pk))
	for _, k := range pk {
		out = append(out, k.col)
	}
	return out
}

func sqliteIdent(name string) string {
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}

func isSQLiteConstraintViolation(err error) bool {
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "constraint failed") || strings.Contains(msg, "constraint violation")
}
