package postgrescmd

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// safeIntegerBound is the largest absolute integer value that can be
// represented exactly in IEEE 754 double precision. Beyond this, encoding an
// int64 as a JSON number silently loses precision in JavaScript-style
// consumers. We render those as JSON strings to preserve the original digits.
const safeIntegerBound = 1<<53 - 1

// decodeJSONAsText makes pgx return json and jsonb values as the text Postgres
// sent. Its default codecs unmarshal them, which loses the JSON type of a
// string, the precision of numbers above 2^53, and fails on numbers outside
// the float64 range; jsonValueWithOID passes the text through as raw JSON.
func decodeJSONAsText(conn *pgx.Conn) {
	conn.TypeMap().RegisterType(&pgtype.Type{Name: "json", OID: pgtype.JSONOID, Codec: pgtype.TextCodec{}})
	conn.TypeMap().RegisterType(&pgtype.Type{Name: "jsonb", OID: pgtype.JSONBOID, Codec: pgtype.TextCodec{}})
}

// rowValues returns the current row's values for the sinks. pgx decodes the
// types it has codecs for into Go values that textValue and jsonValue can't
// print (pgtype.Numeric, [16]byte for uuid, []any for arrays, a rune for
// "char"), so such a value is replaced by the text Postgres sent for it. The
// raw bytes are that text because executeOne's QueryExecModeExec gets every
// column in the text format.
func rowValues(rows pgx.Rows) ([]any, error) {
	values, err := rows.Values()
	if err != nil {
		return nil, err
	}
	raw := rows.RawValues()
	for i, f := range rows.FieldDescriptions() {
		switch {
		case values[i] == nil:
		case f.DataTypeOID == pgtype.QCharOID || !isRenderedNatively(values[i]):
			values[i] = string(raw[i])
		case f.DataTypeOID == pgtype.Float4OID:
			// A float32 widened to float64 prints digits Postgres didn't send
			// (1.1 becomes 1.100000023841858); its text parses to the float64
			// that prints the same. ParseFloat accepts NaN and Infinity.
			values[i], err = strconv.ParseFloat(string(raw[i]), 64)
			if err != nil {
				return nil, err
			}
		}
	}
	return values, nil
}

// isRenderedNatively reports whether textValue and jsonValue have a case for
// v's type, so pgx's decoded value is used as is.
func isRenderedNatively(v any) bool {
	switch v.(type) {
	case bool, int16, int32, int64, float32, float64, string, []byte, time.Time:
		return true
	}
	return false
}

// textValue renders a Go value (as decoded by pgx) to its canonical Postgres
// text representation. Used by --output text and --output csv.
//
// NULL renders as the literal "NULL" so it lines up with the column rather
// than appearing as an empty cell. CSV converts that back to an empty field
// at write time (matches `psql --csv`).
//
// IEEE special floats use Postgres' canonical wording ("NaN" / "Infinity"
// / "-Infinity"), not Go's `fmt.Sprintf("%v")` defaults (which would emit
// "+Inf"/"-Inf"). Finite floats use Go's shortest-round-trip 'g' format,
// which may differ from psql in exponential vs fixed notation around the
// 'g' boundary (e.g. Go prints `1e+10`; psql prints `10000000000`). Full
// psql parity is not worth a custom formatter.
func textValue(v any) string {
	if v == nil {
		return "NULL"
	}

	switch x := v.(type) {
	case string:
		return x
	case []byte:
		return `\x` + hex.EncodeToString(x)
	case bool:
		if x {
			return "t"
		}
		return "f"
	case float64:
		return floatTextForm(x)
	case float32:
		return floatTextForm(float64(x))
	case time.Time:
		return x.Format(time.RFC3339Nano)
	case fmt.Stringer:
		return x.String()
	}

	return fmt.Sprintf("%v", v)
}

// floatTextForm formats a float using Postgres' canonical text wording for
// the IEEE specials and Go's shortest-round-trip 'g' format otherwise.
func floatTextForm(f float64) string {
	switch {
	case math.IsNaN(f):
		return "NaN"
	case math.IsInf(f, 1):
		return "Infinity"
	case math.IsInf(f, -1):
		return "-Infinity"
	}
	return strconv.FormatFloat(f, 'g', -1, 64)
}

// jsonValue renders a Go value (as decoded by pgx) to a JSON-encodable
// representation. Returns a value the standard json.Marshal can handle
// directly and the JSON shape we want; never returns Go values that would
// silently lose information (e.g. NaN, oversized integers).
//
// The mapping intentionally favors machine-friendly output:
//   - jsonb / json bytes round-trip as raw JSON (preserves bigint precision
//     inside JSON values, e.g. {"id": 9007199254740993}).
//   - bytea encodes as base64.
//   - timestamps render in RFC3339 with subsecond precision.
//   - Postgres NaN / +Inf / -Inf become JSON strings (JSON has no IEEE-special).
//   - Integers outside ±2^53 become JSON strings to preserve precision.
//   - Numerics, intervals, geometric types, and unknown types fall back to
//     the canonical Postgres text representation as a JSON string.
func jsonValue(v any) any {
	if v == nil {
		return nil
	}

	switch x := v.(type) {
	case bool:
		return x
	case string:
		return x
	case int16, int32:
		return x
	case int64:
		// pgx decodes Postgres int8 to Go int64. Outside the IEEE-754 safe
		// integer range we render as a string so JavaScript-style consumers
		// don't silently lose precision.
		if x > safeIntegerBound || x < -safeIntegerBound {
			return strconv.FormatInt(x, 10)
		}
		return x
	case float32:
		return jsonFloat(float64(x))
	case float64:
		return jsonFloat(x)
	case []byte:
		// Postgres jsonb / json arrive as []byte holding raw JSON. Anything
		// else we'd like to base64-encode. We can't tell them apart from the
		// Go type alone; the sink calls jsonValueWithOID for oid-aware
		// disambiguation. This bare path is the conservative fallback and
		// treats unknown bytes as base64 (lossless and correct for bytea).
		return base64.StdEncoding.EncodeToString(x)
	case time.Time:
		return x.UTC().Format(time.RFC3339Nano)
	case *big.Int:
		// numeric without scale; preserve as string to keep precision.
		return x.String()
	case fmt.Stringer:
		return x.String()
	}

	return fmt.Sprintf("%v", v)
}

// jsonFloat handles the IEEE-special cases that JSON cannot represent.
// Finite values pass through unchanged.
func jsonFloat(f float64) any {
	switch {
	case math.IsNaN(f):
		return "NaN"
	case math.IsInf(f, 1):
		return "Infinity"
	case math.IsInf(f, -1):
		return "-Infinity"
	}
	return f
}

// jsonValueWithOID applies oid-aware overrides on top of jsonValue. The two
// places this matters today are JSON/JSONB and bytea: both arrive from pgx as
// []byte but want different JSON shapes (raw JSON passthrough vs base64).
func jsonValueWithOID(v any, oid uint32) any {
	if v == nil {
		return nil
	}

	switch oid {
	case pgtype.JSONOID, pgtype.JSONBOID:
		// decodeJSONAsText makes pgx return json/jsonb as the text Postgres
		// sent, which is raw JSON.
		switch x := v.(type) {
		case []byte:
			return json.RawMessage(x)
		case string:
			return json.RawMessage(x)
		}
	case pgtype.ByteaOID:
		if b, ok := v.([]byte); ok {
			return base64.StdEncoding.EncodeToString(b)
		}
	}

	return jsonValue(v)
}
