package postgrescmd

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// rowSink consumes a query result one row at a time. Sinks that maintain open
// output structures (e.g. a streaming JSON array) implement OnError so they
// can close cleanly when the iteration terminates with a partial result.
type rowSink interface {
	// Begin is called once with the column descriptions before any Row.
	// For statements without columns, Begin is still called with an empty
	// slice so the sink can lock in its rows-vs-command shape, and Row is
	// never called.
	Begin(fields []pgconn.FieldDescription) error
	// Row delivers one decoded row. Values aligns with the fields passed to
	// Begin and uses pgx's Go type mapping (int64, float64, time.Time, ...).
	Row(values []any) error
	// End is called once on successful completion.
	End(ctx context.Context, commandTag string) error
	// OnError is called if iteration errors after Begin returned successfully.
	// The sink is expected to flush any in-progress output structures so
	// stdout remains well-formed. The caller still surfaces err to its caller.
	// If Begin itself errors, OnError is NOT called: sinks must not write any
	// framing before Begin succeeds.
	OnError(err error)
}

// executeOne runs a single SQL statement and streams the result through sink.
//
// We pass QueryExecModeExec explicitly (not the pgx default
// QueryExecModeCacheStatement) for two reasons:
//
//  1. Statement caching has no benefit for a one-shot CLI: the connection is
//     closed at the end of the command, so the cached prepared statement
//     never gets reused.
//  2. Exec mode uses Postgres' extended-protocol "exec" path with text-format
//     result columns. rowValues hands the sinks pgx's Go values for the types
//     they render and the text Postgres sent for everything else;
//     jsonValue/textValue then map them to canonical strings for text/CSV
//     and to JSON-typed values for JSON.
//
// QueryExecModeExec still uses extended protocol with a single statement and
// no implicit transaction wrap, so transaction-disallowed DDL like
// CREATE DATABASE works.
func executeOne(ctx context.Context, conn *pgx.Conn, sql string, sink rowSink) error {
	decodeJSONAsText(conn)
	rows, err := conn.Query(ctx, sql, pgx.QueryExecModeExec)
	if err != nil {
		return fmt.Errorf("query failed: %w", err)
	}
	defer rows.Close()

	fields := rows.FieldDescriptions()
	if err := sink.Begin(fields); err != nil {
		return err
	}

	for rows.Next() {
		// A SELECT with no columns (`SELECT FROM t`) still returns rows. The
		// sinks report it like a command, with the row count from the tag.
		if len(fields) == 0 {
			continue
		}
		values, err := rowValues(rows)
		if err != nil {
			sink.OnError(err)
			return fmt.Errorf("decode row: %w", err)
		}
		if err := sink.Row(values); err != nil {
			sink.OnError(err)
			return err
		}
	}
	if err := rows.Err(); err != nil {
		sink.OnError(err)
		return fmt.Errorf("query failed: %w", err)
	}

	return sink.End(ctx, rows.CommandTag().String())
}
