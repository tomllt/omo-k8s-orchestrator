package testdb_test

import (
	"context"
	"strings"
	"testing"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/testdb"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/testdb/parity"
)

const sqliteBaselineSQL = `
CREATE TABLE widgets (
  id INTEGER NOT NULL PRIMARY KEY,
  name TEXT NOT NULL,
  qty INTEGER NOT NULL,
  status TEXT NOT NULL,
  note TEXT,
  CONSTRAINT widgets_qty_check CHECK (qty >= 0),
  CONSTRAINT widgets_status_check CHECK (status IN ('active', 'disabled'))
);
CREATE TABLE widget_links (
  widget_id INTEGER NOT NULL,
  link TEXT NOT NULL,
  PRIMARY KEY (widget_id, link),
  CONSTRAINT widget_links_widget_fk FOREIGN KEY (widget_id) REFERENCES widgets(id) ON DELETE CASCADE
);
`

func TestParitySyntheticSQLite(t *testing.T) {
	baseline := loadSQLiteSchema(t, sqliteBaselineSQL)
	again := loadSQLiteSchema(t, sqliteBaselineSQL)
	if diffs := parity.CompareSchemas(baseline, again); len(diffs) != 0 {
		t.Fatalf("identical sqlite schemas differ:\n%s", joinDiffs(diffs))
	}

	t.Run("one column type change is reported", func(t *testing.T) {
		mutated := loadSQLiteSchema(t, strings.Replace(sqliteBaselineSQL, "qty INTEGER NOT NULL", "qty TEXT NOT NULL", 1))
		diffs := parity.CompareSchemas(baseline, mutated)
		assertDiff(t, diffs, "column_type", "widgets", "qty")
		if len(diffs) != 1 {
			t.Fatalf("want exactly one difference, got:\n%s", joinDiffs(diffs))
		}
		t.Logf("column drift receipt (%d differences):\n%s", len(diffs), joinDiffs(diffs))
	})

	t.Run("one nullability change is reported", func(t *testing.T) {
		mutated := loadSQLiteSchema(t, strings.Replace(sqliteBaselineSQL, "note TEXT,", "note TEXT NOT NULL,", 1))
		diffs := parity.CompareSchemas(baseline, mutated)
		assertDiff(t, diffs, "column_nullability", "widgets", "note")
		if len(diffs) != 1 {
			t.Fatalf("want exactly one difference, got:\n%s", joinDiffs(diffs))
		}
	})

	t.Run("one check change is reported", func(t *testing.T) {
		mutated := loadSQLiteSchema(t, strings.Replace(sqliteBaselineSQL, "CHECK (qty >= 0)", "CHECK (qty > 0)", 1))
		diffs := parity.CompareSchemas(baseline, mutated)
		assertDiff(t, diffs, "check_missing", "widgets", "")
		assertDiff(t, diffs, "check_extra", "widgets", "")
		if len(diffs) != 2 {
			t.Fatalf("want missing+extra check differences, got:\n%s", joinDiffs(diffs))
		}
		// This is the parity-failure receipt recorded in the evidence file.
		t.Logf("CHECK drift receipt (%d differences):\n%s", len(diffs), joinDiffs(diffs))
	})

	t.Run("a primary key column declared nullable is reported", func(t *testing.T) {
		mutated := loadSQLiteSchema(t, strings.Replace(sqliteBaselineSQL, "id INTEGER NOT NULL PRIMARY KEY", "id INTEGER PRIMARY KEY", 1))
		diffs := parity.CompareSchemas(baseline, mutated)
		assertDiff(t, diffs, "column_nullability", "widgets", "id")
		if len(diffs) != 1 {
			t.Fatalf("want exactly one difference, got:\n%s", joinDiffs(diffs))
		}
	})

	t.Run("unnamed and column-level checks compare by expression", func(t *testing.T) {
		unnamed := loadSQLiteSchema(t, `
CREATE TABLE widgets (
  id INTEGER NOT NULL PRIMARY KEY,
  name TEXT NOT NULL,
  qty INTEGER NOT NULL CHECK (qty >= 0),
  status TEXT NOT NULL CHECK (status IN ('active', 'disabled')),
  note TEXT
);
CREATE TABLE widget_links (
  widget_id INTEGER NOT NULL REFERENCES widgets(id) ON DELETE CASCADE,
  link TEXT NOT NULL,
  PRIMARY KEY (widget_id, link)
);
`)
		if diffs := parity.CompareSchemas(baseline, unnamed); len(diffs) != 0 {
			t.Fatalf("constraint names/placement changed the comparison:\n%s", joinDiffs(diffs))
		}
	})

	t.Run("implicit reference resolves to the parent primary key", func(t *testing.T) {
		implicit := loadSQLiteSchema(t, `
CREATE TABLE parents (
  id INTEGER NOT NULL PRIMARY KEY,
  code TEXT NOT NULL UNIQUE
);
CREATE TABLE children (
  parent_id INTEGER NOT NULL REFERENCES parents ON DELETE CASCADE
);
`)
		explicit := loadSQLiteSchema(t, `
CREATE TABLE parents (
  id INTEGER NOT NULL PRIMARY KEY,
  code TEXT NOT NULL UNIQUE
);
CREATE TABLE children (
  parent_id INTEGER NOT NULL REFERENCES parents(id) ON DELETE CASCADE
);
`)
		if diffs := parity.CompareSchemas(implicit, explicit); len(diffs) != 0 {
			t.Fatalf("implicit REFERENCES parents differs from REFERENCES parents(id):\n%s", joinDiffs(diffs))
		}

		different := loadSQLiteSchema(t, `
CREATE TABLE parents (
  id INTEGER NOT NULL PRIMARY KEY,
  code TEXT NOT NULL UNIQUE
);
CREATE TABLE children (
  parent_id INTEGER NOT NULL REFERENCES parents(code) ON DELETE CASCADE
);
`)
		diffs := parity.CompareSchemas(implicit, different)
		assertDiff(t, diffs, "foreign_key_missing", "children", "")
		assertDiff(t, diffs, "foreign_key_extra", "children", "")
		if len(diffs) != 2 {
			t.Fatalf("want missing+extra foreign-key differences for a genuinely different reference, got:\n%s", joinDiffs(diffs))
		}
		// This is the implicit-reference receipt recorded in the evidence file.
		t.Logf("implicit reference receipt (%d differences):\n%s", len(diffs), joinDiffs(diffs))
	})

	t.Run("primary key and foreign key changes are reported", func(t *testing.T) {
		mutated := loadSQLiteSchema(t, strings.NewReplacer(
			"PRIMARY KEY (widget_id, link)", "PRIMARY KEY (link)",
			"FOREIGN KEY (widget_id) REFERENCES widgets(id) ON DELETE CASCADE", "FOREIGN KEY (widget_id) REFERENCES widgets(id)",
		).Replace(sqliteBaselineSQL))
		diffs := parity.CompareSchemas(baseline, mutated)
		assertDiff(t, diffs, "primary_key", "widget_links", "")
		assertDiff(t, diffs, "foreign_key_missing", "widget_links", "")
		assertDiff(t, diffs, "foreign_key_extra", "widget_links", "")
	})

	t.Run("every difference is reported, not just the first", func(t *testing.T) {
		mutated := loadSQLiteSchema(t, strings.NewReplacer(
			"qty INTEGER NOT NULL", "qty TEXT NOT NULL",
			"CHECK (qty >= 0)", "CHECK (qty > 0)",
		).Replace(sqliteBaselineSQL))
		diffs := parity.CompareSchemas(baseline, mutated)
		assertDiff(t, diffs, "column_type", "widgets", "qty")
		assertDiff(t, diffs, "check_missing", "widgets", "")
		assertDiff(t, diffs, "check_extra", "widgets", "")
		if len(diffs) != 3 {
			t.Fatalf("want 3 differences (column type + check missing + check extra), got %d:\n%s", len(diffs), joinDiffs(diffs))
		}
	})

	assertLoadedTables(t, baseline, "widgets", "widget_links")
}

func loadSQLiteSchema(t *testing.T, ddl string) *parity.Schema {
	t.Helper()
	db := testdb.NewIsolated(t)
	if err := db.ApplyMigrationsSQL(ddl); err != nil {
		t.Fatalf("apply synthetic sqlite ddl to %q: %v", db.Name, err)
	}
	schema, err := parity.Load(context.Background(), db.Handle)
	if err != nil {
		t.Fatalf("load synthetic sqlite schema %q: %v", db.Name, err)
	}
	t.Logf("parity fixture: %s", db.Name)
	return schema
}

func assertLoadedTables(t *testing.T, schema *parity.Schema, want ...string) {
	t.Helper()
	got := make([]string, 0, len(schema.Tables))
	for _, table := range schema.Tables {
		got = append(got, table.Name)
	}
	if len(got) != len(want) {
		t.Fatalf("tables = %v, want %v", got, want)
	}
	seen := make(map[string]bool, len(got))
	for _, name := range got {
		seen[name] = true
	}
	for _, name := range want {
		if !seen[name] {
			t.Fatalf("tables = %v, want %v", got, want)
		}
	}
}

func assertDiff(t *testing.T, diffs []parity.Difference, kind, table, object string) {
	t.Helper()
	for _, d := range diffs {
		if d.Kind == kind && d.Table == table && (object == "" || d.Object == object) {
			return
		}
	}
	t.Fatalf("missing difference kind=%q table=%q object=%q in:\n%s", kind, table, object, joinDiffs(diffs))
}

func joinDiffs(diffs []parity.Difference) string {
	if len(diffs) == 0 {
		return "(no differences)"
	}
	lines := make([]string, 0, len(diffs))
	for _, d := range diffs {
		lines = append(lines, "  - "+d.String())
	}
	return strings.Join(lines, "\n")
}
