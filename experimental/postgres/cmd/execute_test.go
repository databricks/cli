package postgrescmd

import (
	"bytes"
	"net"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgproto3"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeResult is what fakePostgres answers to every statement: one column per
// field (none for `SELECT FROM t`) and rows in the text format, which is the
// result format executeOne asks for.
type fakeResult struct {
	fields     []pgproto3.FieldDescription
	rows       [][][]byte
	commandTag string
}

// fakePostgres serves the Postgres wire protocol on a local port, enough for
// pgx to connect and run statements in QueryExecModeExec. It returns a DSN.
func fakePostgres(t *testing.T, res fakeResult) string {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go serveFakePostgres(c, res)
		}
	}()
	// Both parameters are pgx's defaults, but spelling them out masks
	// PGSSLMODE and PGTARGETSESSIONATTRS from the environment: a TLS request,
	// or the SHOW that read-write makes pgx send, would fail on this fake.
	return "postgres://user@" + ln.Addr().String() + "/db?sslmode=disable&target_session_attrs=any"
}

func serveFakePostgres(c net.Conn, res fakeResult) {
	defer c.Close()
	be := pgproto3.NewBackend(c, c)
	if _, err := be.ReceiveStartupMessage(); err != nil {
		return
	}
	be.Send(&pgproto3.AuthenticationOk{})
	be.Send(&pgproto3.ReadyForQuery{TxStatus: 'I'})
	if be.Flush() != nil {
		return
	}
	for {
		msg, err := be.Receive()
		if err != nil {
			return
		}
		switch m := msg.(type) {
		case *pgproto3.Parse:
			be.Send(&pgproto3.ParseComplete{})
		case *pgproto3.Bind:
			// The rows are sent in the text format, so a request for binary
			// results would make this server lie about what Postgres sends.
			for _, code := range m.ResultFormatCodes {
				if code != pgproto3.TextFormat {
					return
				}
			}
			be.Send(&pgproto3.BindComplete{})
		case *pgproto3.Describe:
			be.Send(&pgproto3.RowDescription{Fields: res.fields})
		case *pgproto3.Execute:
			for _, row := range res.rows {
				be.Send(&pgproto3.DataRow{Values: row})
			}
			be.Send(&pgproto3.CommandComplete{CommandTag: []byte(res.commandTag)})
		case *pgproto3.Sync:
			be.Send(&pgproto3.ReadyForQuery{TxStatus: 'I'})
			if be.Flush() != nil {
				return
			}
		default:
			// Terminate, or a message this fake doesn't serve: close instead
			// of leaving pgx waiting for an answer.
			return
		}
	}
}

// runFake runs one statement against a fakePostgres serving res and returns
// what the sink wrote to stdout.
func runFake(t *testing.T, res fakeResult, newSink func(out *bytes.Buffer) rowSink) (string, error) {
	conn, err := pgx.Connect(t.Context(), fakePostgres(t, res))
	require.NoError(t, err)
	defer conn.Close(t.Context())
	var out bytes.Buffer
	err = executeOne(t.Context(), conn, "SELECT", newSink(&out))
	return out.String(), err
}

func newJSONSinkForTest(out *bytes.Buffer) rowSink { return newJSONSink(out, &bytes.Buffer{}) }

func newTextSinkForTest(out *bytes.Buffer) rowSink { return newTextSink(out) }

func newCSVSinkForTest(out *bytes.Buffer) rowSink { return newCSVSink(out, &bytes.Buffer{}) }

func TestExecuteOne_ZeroColumnSelect(t *testing.T) {
	// What Postgres sends for `SELECT FROM generate_series(1,3)`.
	res := fakeResult{rows: [][][]byte{{}, {}, {}}, commandTag: "SELECT 3"}

	out, err := runFake(t, res, newJSONSinkForTest)
	require.NoError(t, err)
	// BUG: Begin sees no columns and treats the statement as command-only, but
	// Row still writes an object per row, so stdout is not valid JSON. It should
	// be {"command":"SELECT","rows_affected":3}, as the text and multi-input
	// JSON outputs report it.
	assert.Equal(t, "{},\n{},\n{}{\"command\":\"SELECT\",\"rows_affected\":3}\n", out)

	out, err = runFake(t, res, newTextSinkForTest)
	require.NoError(t, err)
	assert.Equal(t, "SELECT 3\n", out)

	// BUG: one empty line per row; it should be nothing, as for a command.
	out, err = runFake(t, res, newCSVSinkForTest)
	require.NoError(t, err)
	assert.Equal(t, "\n\n\n", out)
}

func TestExecuteOne_DecodeErrorClosesJSON(t *testing.T) {
	// What Postgres sends for a date under SET DateStyle = 'SQL, MDY'; pgx
	// parses only the ISO form, so the row fails.
	res := fakeResult{
		fields:     []pgproto3.FieldDescription{{Name: []byte("d"), DataTypeOID: pgtype.DateOID, DataTypeSize: 4, TypeModifier: -1}},
		rows:       [][][]byte{{[]byte("01/02/2024")}},
		commandTag: "SELECT 1",
	}

	out, err := runFake(t, res, newJSONSinkForTest)
	assert.ErrorContains(t, err, "decode row")
	// OnError closes the array, so stdout stays valid JSON.
	assert.Equal(t, "[\n]\n", out)
}

func TestExecuteOne_SQLNull(t *testing.T) {
	jsonb := pgproto3.FieldDescription{Name: []byte("j"), DataTypeOID: pgtype.JSONBOID, DataTypeSize: -1, TypeModifier: -1}
	text := pgproto3.FieldDescription{Name: []byte("t"), DataTypeOID: pgtype.TextOID, DataTypeSize: -1, TypeModifier: -1}
	res := fakeResult{
		fields:     []pgproto3.FieldDescription{jsonb, text},
		rows:       [][][]byte{{nil, nil}, {nil, []byte("")}},
		commandTag: "SELECT 2",
	}

	out, err := runFake(t, res, newJSONSinkForTest)
	require.NoError(t, err)
	assert.Equal(t, "[\n{\"j\":null,\"t\":null},\n{\"j\":null,\"t\":\"\"}\n]\n", out)

	out, err = runFake(t, res, newTextSinkForTest)
	require.NoError(t, err)
	// Row 1: both NULL. Row 2: NULL and an empty string.
	assert.Equal(t, "j     t\n---   ---\nNULL  NULL\nNULL  \n(2 rows)\n", out) //nolint:dupword
}

func TestExecuteOne_ValueRendering(t *testing.T) {
	// pgx decodes timestamptz into time.Local, and text output keeps that zone;
	// pin it so the timestamptz case doesn't depend on the machine's zone.
	local := time.Local
	time.Local = time.UTC
	t.Cleanup(func() { time.Local = local })

	// BUG: rows.Values() decodes numeric, uuid, interval, arrays and json/jsonb
	// into Go structs, slices and maps, which the renderers print with %v; a
	// "char" decodes to its code point and a float4 prints its float64 widening.
	// A value pgx can't decode fails the row. Each of these should print the
	// text Postgres sent (json and jsonb as raw JSON in the JSON output).
	// The integer, float8, text, bool, bytea, date and time cases are not bugs:
	// they print as the renderers document (dates and timestamps in RFC 3339,
	// bytea as base64 in JSON), and the fix leaves them as they are.
	tests := []struct {
		name  string
		oid   uint32
		value string
		// wantJSON is the value in `[{"v":<wantJSON>}]`.
		wantJSON string
		// wantStdout replaces the whole expected JSON stdout when set.
		wantStdout string
		wantErr    string
		wantText   string
		// wantTextErr is the text output's error; it then prints nothing.
		wantTextErr string
	}{
		{
			name:     "int4",
			oid:      pgtype.Int4OID,
			value:    `42`,
			wantJSON: `42`,
			wantText: `42`,
		},
		{
			name:     "int2",
			oid:      pgtype.Int2OID,
			value:    `7`,
			wantJSON: `7`,
			wantText: `7`,
		},
		{
			name:     "int8",
			oid:      pgtype.Int8OID,
			value:    `42`,
			wantJSON: `42`,
			wantText: `42`,
		},
		{
			name:     "int8 above 2^53",
			oid:      pgtype.Int8OID,
			value:    `9007199254740993`,
			wantJSON: `"9007199254740993"`,
			wantText: `9007199254740993`,
		},
		{
			name:     "float8",
			oid:      pgtype.Float8OID,
			value:    `1.5`,
			wantJSON: `1.5`,
			wantText: `1.5`,
		},
		{
			name:     "bytea",
			oid:      pgtype.ByteaOID,
			value:    `\x0102`,
			wantJSON: `"AQI="`,
			wantText: `\x0102`,
		},
		{
			name:     "date",
			oid:      pgtype.DateOID,
			value:    `2024-01-02`,
			wantJSON: `"2024-01-02T00:00:00Z"`,
			wantText: `2024-01-02T00:00:00Z`,
		},
		{
			name:     "timestamp",
			oid:      pgtype.TimestampOID,
			value:    `2024-01-02 03:04:05`,
			wantJSON: `"2024-01-02T03:04:05Z"`,
			wantText: `2024-01-02T03:04:05Z`,
		},
		{
			name:     "text",
			oid:      pgtype.TextOID,
			value:    `hello`,
			wantJSON: `"hello"`,
			wantText: `hello`,
		},
		{
			name:     "float4",
			oid:      pgtype.Float4OID,
			value:    `1.1`,
			wantJSON: `1.100000023841858`,
			wantText: `1.100000023841858`,
		},
		{
			name:     "char",
			oid:      pgtype.QCharOID,
			value:    `r`,
			wantJSON: `114`,
			wantText: `114`,
		},
		{
			name:     "bool",
			oid:      pgtype.BoolOID,
			value:    `t`,
			wantJSON: `true`,
			wantText: `t`,
		},
		{
			name:     "timestamptz",
			oid:      pgtype.TimestamptzOID,
			value:    `2024-01-02 03:04:05+00`,
			wantJSON: `"2024-01-02T03:04:05Z"`,
			wantText: `2024-01-02T03:04:05Z`,
		},
		{
			name:     "text array",
			oid:      pgtype.TextArrayOID,
			value:    `{a,b}`,
			wantJSON: `"[a b]"`,
			wantText: `[a b]`,
		},
		{
			// What Postgres sends under SET IntervalStyle = postgres_verbose.
			name:        "interval in postgres_verbose style",
			oid:         pgtype.IntervalOID,
			value:       `@ 1 day`,
			wantStdout:  "[\n]\n",
			wantErr:     "decode row",
			wantTextErr: "decode row",
		},
		{
			name:     "numeric",
			oid:      pgtype.NumericOID,
			value:    `1.23`,
			wantJSON: `"{123 -2 false finite true}"`,
			wantText: `{123 -2 false finite true}`,
		},
		{
			name:     "uuid",
			oid:      pgtype.UUIDOID,
			value:    `a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11`,
			wantJSON: `"[160 238 188 153 156 11 78 248 187 109 107 185 189 56 10 17]"`,
			wantText: `[160 238 188 153 156 11 78 248 187 109 107 185 189 56 10 17]`,
		},
		{
			name:     "interval",
			oid:      pgtype.IntervalOID,
			value:    `1 day 02:00:00`,
			wantJSON: `"{7200000000 1 0 true}"`,
			wantText: `{7200000000 1 0 true}`,
		},
		{
			name:     "jsonb object",
			oid:      pgtype.JSONBOID,
			value:    `{"a": [1, 2]}`,
			wantJSON: `"map[a:[1 2]]"`,
			wantText: `map[a:[1 2]]`,
		},
		{
			name:     "jsonb integer above 2^53",
			oid:      pgtype.JSONBOID,
			value:    `9007199254740993`,
			wantJSON: `9007199254740992`,
			wantText: `9.007199254740992e+15`,
		},
		{
			name:     "json string that looks like a number",
			oid:      pgtype.JSONOID,
			value:    `"42"`,
			wantJSON: `42`,
			wantText: `42`,
		},
		{
			// JSON null, not SQL NULL.
			name:     "jsonb null",
			oid:      pgtype.JSONBOID,
			value:    `null`,
			wantJSON: `null`,
			wantText: `NULL`,
		},
		{
			// Postgres accepts it; decoding it fails the row in every output.
			name:        "json number outside float64",
			oid:         pgtype.JSONOID,
			value:       `1e400`,
			wantStdout:  "[\n]\n",
			wantErr:     "decode row",
			wantTextErr: "decode row",
		},
		{
			// The JSON output fails halfway through the row.
			name:       "jsonb string",
			oid:        pgtype.JSONBOID,
			value:      `"hello"`,
			wantStdout: "[\n{\"v\":]\n",
			wantErr:    `encode value for "v"`,
			wantText:   `hello`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			res := fakeResult{
				fields: []pgproto3.FieldDescription{{
					Name:         []byte("v"),
					DataTypeOID:  tc.oid,
					DataTypeSize: -1,
					TypeModifier: -1,
				}},
				rows:       [][][]byte{{[]byte(tc.value)}},
				commandTag: "SELECT 1",
			}

			out, err := runFake(t, res, newJSONSinkForTest)
			if tc.wantErr != "" {
				assert.ErrorContains(t, err, tc.wantErr)
			} else {
				assert.NoError(t, err)
			}
			wantStdout := tc.wantStdout
			if wantStdout == "" {
				wantStdout = "[\n{\"v\":" + tc.wantJSON + "}\n]\n"
			}
			assert.Equal(t, wantStdout, out)

			out, err = runFake(t, res, newTextSinkForTest)
			if tc.wantTextErr != "" {
				assert.ErrorContains(t, err, tc.wantTextErr)
				assert.Empty(t, out)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, "v\n---\n"+tc.wantText+"\n(1 row)\n", out)
		})
	}
}
