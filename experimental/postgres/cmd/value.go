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

// rowValues returns the current row's values for the sinks. Only the column
// types textValue and jsonValue have a case for are decoded by pgx (see
// decodesNatively); every other column is the text Postgres sent. pgx would
// decode those into values the renderers print with %v (pgtype.Numeric,
// [16]byte for uuid, maps for json, a rune for "char"), unmarshal json and
// jsonb (losing string types and large numbers), and fail the row on text it
// can't parse (an interval under IntervalStyle = postgres_verbose). The raw
// bytes are that text because executeOne's QueryExecModeExec gets every
// column in the text format.
func rowValues(rows pgx.Rows) ([]any, error) {
	raw := rows.RawValues()
	typeMap := rows.Conn().TypeMap()
	values := make([]any, len(raw))
	for i, f := range rows.FieldDescriptions() {
		if raw[i] == nil {
			// SQL NULL; a jsonb 'null' has raw bytes.
			continue
		}
		switch {
		case f.DataTypeOID == pgtype.Float4OID:
			// A float32 widened to float64 prints digits Postgres didn't send
			// (1.1 becomes 1.100000023841858); its text parses to the float64
			// that prints the same. ParseFloat accepts NaN and Infinity.
			v, err := strconv.ParseFloat(string(raw[i]), 64)
			if err != nil {
				return nil, err
			}
			values[i] = v
		case decodesNatively(f.DataTypeOID):
			t, _ := typeMap.TypeForOID(f.DataTypeOID)
			v, err := t.Codec.DecodeValue(typeMap, f.DataTypeOID, f.Format, raw[i])
			if err != nil {
				return nil, err
			}
			values[i] = v
			// 'infinity' timestamps decode to an InfinityModifier.
			if _, ok := v.(time.Time); !ok && isTimeOID(f.DataTypeOID) {
				values[i] = string(raw[i])
			}
		default:
			values[i] = string(raw[i])
		}
	}
	return values, nil
}

// decodesNatively reports whether textValue and jsonValue have a case for
// pgx's Go value of the column type oid, so rowValues decodes it.
func decodesNatively(oid uint32) bool {
	switch oid {
	case pgtype.BoolOID, pgtype.Int2OID, pgtype.Int4OID, pgtype.Int8OID, pgtype.Float8OID, pgtype.ByteaOID:
		return true
	}
	return isTimeOID(oid)
}

func isTimeOID(oid uint32) bool {
	return oid == pgtype.DateOID || oid == pgtype.TimestampOID || oid == pgtype.TimestamptzOID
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
		// bytea; base64 is lossless.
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

// jsonValueWithOID applies oid-aware overrides on top of jsonValue: json and
// jsonb, which rowValues hands over as the text Postgres sent, pass through
// as raw JSON instead of a JSON string.
func jsonValueWithOID(v any, oid uint32) any {
	if v == nil {
		return nil
	}

	switch oid {
	case pgtype.JSONOID, pgtype.JSONBOID:
		switch x := v.(type) {
		case string:
			return json.RawMessage(x)
		case []byte:
			return json.RawMessage(x)
		}
	case pgtype.ByteaOID:
		if b, ok := v.([]byte); ok {
			return base64.StdEncoding.EncodeToString(b)
		}
	}

	return jsonValue(v)
}
