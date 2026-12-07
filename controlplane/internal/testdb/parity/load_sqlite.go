package parity

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"
)

func loadSQLite(ctx context.Context, db *sql.DB) (*Schema, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT name, COALESCE(sql, '')
		FROM sqlite_master
		WHERE type = 'table' AND name NOT LIKE 'sqlite_%'
		ORDER BY name`)
	if err != nil {
		return nil, fmt.Errorf("parity: list sqlite tables: %w", err)
	}
	defer rows.Close()

	type createTable struct {
		name string
		sql  string
	}
	var creates []createTable
	for rows.Next() {
		var ct createTable
		if err := rows.Scan(&ct.name, &ct.sql); err != nil {
			return nil, fmt.Errorf("parity: scan sqlite table: %w", err)
		}
		creates = append(creates, ct)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("parity: iterate sqlite tables: %w", err)
	}

	schema := &Schema{Name: "main"}
	for _, ct := range creates {
		table, err := loadSQLiteTable(ctx, db, ct.name, ct.sql)
		if err != nil {
			return nil, err
		}
		schema.Tables = append(schema.Tables, table)
	}

	// Resolve implicit references (REFERENCES parent with no column list) after
	// every parent primary key is known.
	pks := make(map[string][]string, len(schema.Tables))
	for _, table := range schema.Tables {
		pks[table.Name] = table.PrimaryKey
	}
	for i := range schema.Tables {
		for j := range schema.Tables[i].ForeignKeys {
			fk := &schema.Tables[i].ForeignKeys[j]
			if len(fk.RefColumns) == 0 {
				if pk := pks[fk.RefTable]; len(pk) == len(fk.Columns) {
					fk.RefColumns = append([]string(nil), pk...)
				}
			}
		}
	}
	return schema, nil
}

func loadSQLiteTable(ctx context.Context, db *sql.DB, name, createSQL string) (Table, error) {
	table := Table{Name: name}

	rows, err := db.QueryContext(ctx, "PRAGMA table_info("+sqliteIdent(name)+")")
	if err != nil {
		return Table{}, fmt.Errorf("parity: read sqlite table %q columns: %w", name, err)
	}
	type pkCol struct {
		ordinal int
		name    string
	}
	var pk []pkCol
	for rows.Next() {
		var (
			cid     int
			colName string
			colType string
			notNull int
			dflt    sql.NullString
			pkOrd   int
		)
		if err := rows.Scan(&cid, &colName, &colType, &notNull, &dflt, &pkOrd); err != nil {
			rows.Close()
			return Table{}, fmt.Errorf("parity: scan sqlite table %q column: %w", name, err)
		}
		table.Columns = append(table.Columns, Column{
			Name:    colName,
			Type:    CanonicalType(colType),
			NotNull: notNull != 0,
		})
		if pkOrd > 0 {
			pk = append(pk, pkCol{ordinal: pkOrd, name: colName})
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return Table{}, fmt.Errorf("parity: iterate sqlite table %q columns: %w", name, err)
	}
	rows.Close()

	sort.Slice(pk, func(i, j int) bool { return pk[i].ordinal < pk[j].ordinal })
	for _, c := range pk {
		table.PrimaryKey = append(table.PrimaryKey, c.name)
	}

	table.ForeignKeys, err = loadSQLiteForeignKeys(ctx, db, name)
	if err != nil {
		return Table{}, err
	}

	for _, expr := range extractSQLiteChecks(createSQL) {
		table.Checks = append(table.Checks, CanonicalCheck(expr))
	}
	sort.Strings(table.Checks)
	return table, nil
}

func loadSQLiteForeignKeys(ctx context.Context, db *sql.DB, table string) ([]ForeignKey, error) {
	rows, err := db.QueryContext(ctx, "PRAGMA foreign_key_list("+sqliteIdent(table)+")")
	if err != nil {
		return nil, fmt.Errorf("parity: read sqlite table %q foreign keys: %w", table, err)
	}
	defer rows.Close()

	type pending struct {
		id       int
		seq      int
		refTable string
		from     string
		to       sql.NullString
		onUpdate string
		onDelete string
		match    string
	}
	var raw []pending
	for rows.Next() {
		var p pending
		if err := rows.Scan(&p.id, &p.seq, &p.refTable, &p.from, &p.to, &p.onUpdate, &p.onDelete, &p.match); err != nil {
			return nil, fmt.Errorf("parity: scan sqlite table %q foreign key: %w", table, err)
		}
		raw = append(raw, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("parity: iterate sqlite table %q foreign keys: %w", table, err)
	}

	sort.SliceStable(raw, func(i, j int) bool {
		if raw[i].id != raw[j].id {
			return raw[i].id < raw[j].id
		}
		return raw[i].seq < raw[j].seq
	})

	var fks []ForeignKey
	for i := 0; i < len(raw); {
		j := i
		fk := ForeignKey{RefTable: raw[i].refTable, OnUpdate: normalizeAction(raw[i].onUpdate), OnDelete: normalizeAction(raw[i].onDelete)}
		for j < len(raw) && raw[j].id == raw[i].id {
			fk.Columns = append(fk.Columns, raw[j].from)
			// PRAGMA reports no referenced column for an implicit
			// REFERENCES parent, so leave RefColumns empty and let the
			// caller resolve it against the parent's primary key.
			if raw[j].to.Valid {
				fk.RefColumns = append(fk.RefColumns, raw[j].to.String)
			}
			j++
		}
		fks = append(fks, fk)
		i = j
	}
	return fks, nil
}

func sqliteIdent(name string) string {
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}
