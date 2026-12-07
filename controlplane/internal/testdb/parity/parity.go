// Package parity compares two SQLite schemas structurally: tables, columns
// (name, canonical type, nullability), primary keys, foreign keys and CHECK
// constraints, reporting every difference.
//
// It is the comparator task 3 will run over db/migrations/0001_init.sql's
// derived SQLite fixture; this task proves it against a pair of minimal
// synthetic schemas, including the failure receipts for a changed column or a
// changed CHECK. Postgres cross-dialect comparison is deferred to task 4b.
//
// Type names are canonicalised with the mapping in CanonicalType. Constraint
// names are not compared: SQLite cannot report CHECK names and generated
// foreign-key names are unstable, so CHECKs and foreign keys are compared by
// their normalised definition instead.
package parity

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"
)

// Schema is a structural snapshot of one SQLite database.
type Schema struct {
	Name   string
	Tables []Table
}

// Table describes one base table.
type Table struct {
	Name        string
	Columns     []Column
	PrimaryKey  []string
	ForeignKeys []ForeignKey
	Checks      []string // canonical CHECK expressions
}

// Column describes one column. Type is already canonicalised.
type Column struct {
	Name    string
	Type    string
	NotNull bool
}

// ForeignKey describes one foreign key. Actions are normalised to uppercase
// SQL spellings such as "NO ACTION" and "CASCADE".
type ForeignKey struct {
	Columns    []string
	RefTable   string
	RefColumns []string
	OnUpdate   string
	OnDelete   string
}

// Difference is one structural difference between two schemas.
type Difference struct {
	Kind   string
	Table  string
	Object string
	Left   string
	Right  string
}

func (d Difference) String() string {
	switch d.Kind {
	case "table_missing":
		return fmt.Sprintf("table %q is missing on the right", d.Table)
	case "table_extra":
		return fmt.Sprintf("table %q exists only on the right", d.Table)
	case "column_missing":
		return fmt.Sprintf("table %q column %q is missing on the right", d.Table, d.Object)
	case "column_extra":
		return fmt.Sprintf("table %q column %q exists only on the right", d.Table, d.Object)
	case "column_type":
		return fmt.Sprintf("table %q column %q type: left=%q right=%q", d.Table, d.Object, d.Left, d.Right)
	case "column_nullability":
		return fmt.Sprintf("table %q column %q nullability: left=%q right=%q", d.Table, d.Object, d.Left, d.Right)
	case "primary_key":
		return fmt.Sprintf("table %q primary key: left=(%s) right=(%s)", d.Table, d.Left, d.Right)
	case "foreign_key_missing":
		return fmt.Sprintf("table %q foreign key missing on the right: %s", d.Table, d.Left)
	case "foreign_key_extra":
		return fmt.Sprintf("table %q foreign key exists only on the right: %s", d.Table, d.Right)
	case "check_missing":
		return fmt.Sprintf("table %q CHECK missing on the right: %s", d.Table, d.Left)
	case "check_extra":
		return fmt.Sprintf("table %q CHECK exists only on the right: %s", d.Table, d.Right)
	default:
		return fmt.Sprintf("%s: table=%q object=%q left=%q right=%q", d.Kind, d.Table, d.Object, d.Left, d.Right)
	}
}

// Load reads a structural snapshot from a live SQLite database.
func Load(ctx context.Context, db *sql.DB) (*Schema, error) {
	return loadSQLite(ctx, db)
}

// CompareSchemas returns every structural difference between left and right.
// It never stops at the first difference. An empty slice means the schemas
// match under the canonicalisation rules.
func CompareSchemas(left, right *Schema) []Difference {
	if left == nil || right == nil {
		return []Difference{{Kind: "schema_nil"}}
	}

	leftTables := tablesByName(left)
	rightTables := tablesByName(right)
	var diffs []Difference

	for _, name := range unionNames(leftTables, rightTables) {
		lt, lok := leftTables[name]
		rt, rok := rightTables[name]
		switch {
		case !rok:
			diffs = append(diffs, Difference{Kind: "table_missing", Table: name})
			continue
		case !lok:
			diffs = append(diffs, Difference{Kind: "table_extra", Table: name})
			continue
		}
		diffs = append(diffs, compareTable(lt, rt)...)
	}

	sort.SliceStable(diffs, func(i, j int) bool {
		a, b := diffs[i], diffs[j]
		if a.Table != b.Table {
			return a.Table < b.Table
		}
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		if a.Object != b.Object {
			return a.Object < b.Object
		}
		if a.Left != b.Left {
			return a.Left < b.Left
		}
		return a.Right < b.Right
	})
	return diffs
}

func compareTable(left, right Table) []Difference {
	var diffs []Difference

	leftCols := columnsByName(left)
	rightCols := columnsByName(right)
	for _, name := range unionNames(leftCols, rightCols) {
		lc, lok := leftCols[name]
		rc, rok := rightCols[name]
		switch {
		case !rok:
			diffs = append(diffs, Difference{Kind: "column_missing", Table: left.Name, Object: name})
			continue
		case !lok:
			diffs = append(diffs, Difference{Kind: "column_extra", Table: left.Name, Object: name})
			continue
		}
		if lc.Type != rc.Type {
			diffs = append(diffs, Difference{Kind: "column_type", Table: left.Name, Object: name, Left: lc.Type, Right: rc.Type})
		}
		if lc.NotNull != rc.NotNull {
			diffs = append(diffs, Difference{
				Kind:   "column_nullability",
				Table:  left.Name,
				Object: name,
				Left:   notNullLabel(lc.NotNull),
				Right:  notNullLabel(rc.NotNull),
			})
		}
	}

	if strings.Join(left.PrimaryKey, ",") != strings.Join(right.PrimaryKey, ",") {
		diffs = append(diffs, Difference{
			Kind:  "primary_key",
			Table: left.Name,
			Left:  strings.Join(left.PrimaryKey, ","),
			Right: strings.Join(right.PrimaryKey, ","),
		})
	}

	diffs = append(diffs, compareSet(left.Name, "foreign_key_missing", "foreign_key_extra", foreignKeys(left), foreignKeys(right))...)
	diffs = append(diffs, compareSet(left.Name, "check_missing", "check_extra", left.Checks, right.Checks)...)
	return diffs
}

func compareSet(table, missingKind, extraKind string, left, right []string) []Difference {
	left = sortedCopy(left)
	right = sortedCopy(right)
	var diffs []Difference
	i, j := 0, 0
	for i < len(left) || j < len(right) {
		switch {
		case j >= len(right) || (i < len(left) && left[i] < right[j]):
			diffs = append(diffs, Difference{Kind: missingKind, Table: table, Left: left[i]})
			i++
		case i >= len(left) || (j < len(right) && right[j] < left[i]):
			diffs = append(diffs, Difference{Kind: extraKind, Table: table, Right: right[j]})
			j++
		default:
			i++
			j++
		}
	}
	return diffs
}

func tablesByName(s *Schema) map[string]Table {
	out := make(map[string]Table, len(s.Tables))
	for _, t := range s.Tables {
		out[t.Name] = t
	}
	return out
}

func columnsByName(t Table) map[string]Column {
	out := make(map[string]Column, len(t.Columns))
	for _, c := range t.Columns {
		out[c.Name] = c
	}
	return out
}

func unionNames[A any](left, right map[string]A) []string {
	seen := make(map[string]struct{}, len(left)+len(right))
	for name := range left {
		seen[name] = struct{}{}
	}
	for name := range right {
		seen[name] = struct{}{}
	}
	names := make([]string, 0, len(seen))
	for name := range seen {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func foreignKeys(t Table) []string {
	out := make([]string, 0, len(t.ForeignKeys))
	for _, fk := range t.ForeignKeys {
		out = append(out, fmt.Sprintf(
			"%s->%s(%s) ON UPDATE %s ON DELETE %s",
			strings.Join(fk.Columns, ","),
			fk.RefTable,
			strings.Join(fk.RefColumns, ","),
			normalizeAction(fk.OnUpdate),
			normalizeAction(fk.OnDelete),
		))
	}
	return out
}

func normalizeAction(action string) string {
	action = strings.ToUpper(strings.TrimSpace(action))
	if action == "" {
		return "NO ACTION"
	}
	return action
}

func sortedCopy(in []string) []string {
	out := append([]string(nil), in...)
	sort.Strings(out)
	return out
}

func notNullLabel(notNull bool) string {
	if notNull {
		return "NOT NULL"
	}
	return "NULL"
}
