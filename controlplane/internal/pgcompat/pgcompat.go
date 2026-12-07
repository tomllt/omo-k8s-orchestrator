// Package pgcompat adapts pgx to the control plane's database/sql-shaped
// queries. The whole package tree writes dialect-neutral SQL with "?"
// placeholders; Postgres natively wants "$1..$n", so this package opens a
// database/sql handle whose prepared statements are rewritten in place.
// Rewrite is exported so the conversion is testable without a server.
package pgcompat

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
)

// rewriteConnector opens pgx stdlib connections through the default driver
// and wraps each one so its statements are placeholder-rewritten. Parsing the
// DSN up front is the only eager step: the server is dialed on first use.
type rewriteConnector struct {
	dsn    string
	driver driver.Driver
}

func (c *rewriteConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.driver.Open(c.dsn)
	if err != nil {
		return nil, err
	}
	return &rewriteConn{conn: conn}, nil
}

func (c *rewriteConnector) Driver() driver.Driver {
	return c.driver
}

// rewriteConn is a pgx stdlib connection whose Prepare rewrites "?" to
// "$1..$n". It deliberately exposes only the base driver.Conn surface plus
// Ping and PrepareContext: database/sql bypasses Prepare entirely when a
// connection implements QueryerContext or ExecerContext, so those methods
// must stay hidden from the type assertion and let every statement flow
// through the rewriting Prepare.
type rewriteConn struct {
	conn driver.Conn
}

// PrepareContext rewrites the query before pgx prepares it.
func (c *rewriteConn) PrepareContext(ctx context.Context, query string) (driver.Stmt, error) {
	if preparer, ok := c.conn.(driver.ConnPrepareContext); ok {
		return preparer.PrepareContext(ctx, Rewrite(query))
	}
	return c.Prepare(query)
}

// Prepare rewrites the query before pgx prepares it.
func (c *rewriteConn) Prepare(query string) (driver.Stmt, error) {
	return c.conn.Prepare(Rewrite(query))
}

func (c *rewriteConn) Close() error {
	return c.conn.Close()
}

func (c *rewriteConn) Begin() (driver.Tx, error) {
	return c.conn.Begin()
}

// Ping reaches the server only when the wrapped connection can: without a
// Pinger database/sql reports PingContext as a success without a roundtrip,
// which would turn /readyz into a lie for Postgres.
func (c *rewriteConn) Ping(ctx context.Context) error {
	if pinger, ok := c.conn.(driver.Pinger); ok {
		return pinger.Ping(ctx)
	}
	return nil
}

// Open parses dsn with pgx and returns a *sql.DB backed by pgx's stdlib
// driver, wrapped so "?" placeholders become "$1..$n". Like sql.Open it is
// lazy: construction against an unreachable server succeeds and reachability
// belongs to Ping.
func Open(dsn string) (*sql.DB, error) {
	if _, err := pgx.ParseConfig(dsn); err != nil {
		return nil, fmt.Errorf("pgcompat: parse DSN: %w", err)
	}
	connector := &rewriteConnector{dsn: dsn, driver: stdlib.GetDefaultDriver()}
	return sql.OpenDB(connector), nil
}
