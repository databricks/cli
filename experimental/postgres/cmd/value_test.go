package postgrescmd

import (
	"encoding/json"
	"math"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestJSONValue_PrimitiveTypes(t *testing.T) {
	assert.Equal(t, true, jsonValue(true))
	assert.Equal(t, "hello", jsonValue("hello"))
	assert.Equal(t, int64(42), jsonValue(int64(42)))
	assert.InDelta(t, 3.14, jsonValue(float64(3.14)), 1e-9)
}

func TestJSONValue_NULL(t *testing.T) {
	assert.Nil(t, jsonValue(nil))
}

func TestJSONValue_FloatSpecials(t *testing.T) {
	assert.Equal(t, "NaN", jsonValue(math.NaN()))
	assert.Equal(t, "Infinity", jsonValue(math.Inf(1)))
	assert.Equal(t, "-Infinity", jsonValue(math.Inf(-1)))
}

func TestJSONValue_LargeIntPreservedAsString(t *testing.T) {
	big := int64(1<<53 + 1)
	assert.Equal(t, "9007199254740993", jsonValue(big))

	negBig := -int64(1<<53 + 1)
	assert.Equal(t, "-9007199254740993", jsonValue(negBig))
}

func TestJSONValue_SafeIntPreservedAsNumber(t *testing.T) {
	safe := int64(1<<53 - 1)
	assert.Equal(t, safe, jsonValue(safe))
}

func TestJSONValue_TimestampToRFC3339(t *testing.T) {
	tm := time.Date(2024, 1, 15, 10, 30, 0, 0, time.UTC)
	v := jsonValue(tm)
	assert.Equal(t, "2024-01-15T10:30:00Z", v)
}

func TestJSONValueWithOID_JSONBPassthrough(t *testing.T) {
	raw := []byte(`{"id":9007199254740993,"name":"alice"}`)
	v := jsonValueWithOID(raw, pgtype.JSONBOID)

	encoded, err := json.Marshal(v)
	assert.NoError(t, err)
	assert.JSONEq(t, string(raw), string(encoded))
}

func TestJSONValueWithOID_ByteaToBase64(t *testing.T) {
	v := jsonValueWithOID([]byte{0xde, 0xad, 0xbe, 0xef}, pgtype.ByteaOID)
	assert.Equal(t, "3q2+7w==", v)
}

func TestJSONValueWithOID_FallsBackToJSONValue(t *testing.T) {
	assert.Equal(t, int64(42), jsonValueWithOID(int64(42), pgtype.Int8OID))
	assert.Nil(t, jsonValueWithOID(nil, pgtype.TextOID))
}

func TestTextValue_NULL(t *testing.T) {
	assert.Equal(t, "NULL", textValue(nil))
}

func TestTextValue_Bool(t *testing.T) {
	assert.Equal(t, "t", textValue(true))
	assert.Equal(t, "f", textValue(false))
}

func TestTextValue_BytesAsHex(t *testing.T) {
	assert.Equal(t, `\xdeadbeef`, textValue([]byte{0xde, 0xad, 0xbe, 0xef}))
}

func TestTextValue_Time(t *testing.T) {
	tm := time.Date(2024, 1, 15, 10, 30, 0, 0, time.UTC)
	assert.Equal(t, "2024-01-15T10:30:00Z", textValue(tm))
}

func TestTextValue_FloatSpecials(t *testing.T) {
	assert.Equal(t, "NaN", textValue(math.NaN()))
	assert.Equal(t, "Infinity", textValue(math.Inf(1)))
	assert.Equal(t, "-Infinity", textValue(math.Inf(-1)))
}

func TestTextValue_FiniteFloat(t *testing.T) {
	assert.Equal(t, "3.14", textValue(float64(3.14)))
	assert.Equal(t, "0", textValue(float64(0)))
}

// decodeText decodes a text-format column the way rows.Values does, then
// applies useWireText the way executeOne does.
func decodeText(t *testing.T, oid uint32, text string) any {
	m := pgtype.NewMap()
	typ, ok := m.TypeForOID(oid)
	require.True(t, ok)
	v, err := typ.Codec.DecodeValue(m, oid, pgtype.TextFormatCode, []byte(text))
	require.NoError(t, err)
	values := []any{v}
	useWireText([]pgconn.FieldDescription{{DataTypeOID: oid, Format: pgtype.TextFormatCode}}, values, [][]byte{[]byte(text)})
	return values[0]
}

func TestUseWireText(t *testing.T) {
	tests := []struct {
		name     string
		oid      uint32
		text     string
		wantText string
		wantJSON string
	}{
		{
			name:     "numeric",
			oid:      pgtype.NumericOID,
			text:     "12.34",
			wantText: "12.34",
			wantJSON: `"12.34"`,
		},
		{
			name:     "interval",
			oid:      pgtype.IntervalOID,
			text:     "1 day",
			wantText: "1 day",
			wantJSON: `"1 day"`,
		},
		{
			name:     "uuid",
			oid:      pgtype.UUIDOID,
			text:     "a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11",
			wantText: "a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11",
			wantJSON: `"a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11"`,
		},
		{
			name:     "text array",
			oid:      pgtype.TextArrayOID,
			text:     "{a,b}",
			wantText: "{a,b}",
			wantJSON: `"{a,b}"`,
		},
		{
			name:     "jsonb object keeps key order and integer precision",
			oid:      pgtype.JSONBOID,
			text:     `{"b": 9007199254740993, "a": 1}`,
			wantText: `{"b": 9007199254740993, "a": 1}`,
			wantJSON: `{"b":9007199254740993,"a":1}`,
		},
		{
			name:     "jsonb string",
			oid:      pgtype.JSONBOID,
			text:     `"hello"`,
			wantText: `"hello"`,
			wantJSON: `"hello"`,
		},
		{
			name:     "json number",
			oid:      pgtype.JSONOID,
			text:     `9007199254740993`,
			wantText: `9007199254740993`,
			wantJSON: `9007199254740993`,
		},
		{
			name:     "time",
			oid:      pgtype.TimeOID,
			text:     "12:34:56",
			wantText: "12:34:56",
			wantJSON: `"12:34:56"`,
		},
		{
			name:     "char",
			oid:      pgtype.QCharOID,
			text:     "x",
			wantText: "x",
			wantJSON: `"x"`,
		},
		{
			name:     "xml",
			oid:      pgtype.XMLOID,
			text:     "<a/>",
			wantText: "<a/>",
			wantJSON: `"\u003ca/\u003e"`,
		},
		{
			name:     "int8 keeps its Go type",
			oid:      pgtype.Int8OID,
			text:     "42",
			wantText: "42",
			wantJSON: `42`,
		},
		{
			name:     "bool keeps its Go type",
			oid:      pgtype.BoolOID,
			text:     "t",
			wantText: "t",
			wantJSON: `true`,
		},
		{
			name:     "timestamptz keeps its Go type",
			oid:      pgtype.TimestamptzOID,
			text:     "2024-01-15 10:30:00+00",
			wantText: "2024-01-15T10:30:00Z",
			wantJSON: `"2024-01-15T10:30:00Z"`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			v := decodeText(t, tc.oid, tc.text)
			assert.Equal(t, tc.wantText, textValue(v))
			encoded, err := json.Marshal(jsonValueWithOID(v, tc.oid))
			require.NoError(t, err)
			assert.Equal(t, tc.wantJSON, string(encoded))
		})
	}
}

func TestUseWireText_LeavesNULLAndBinaryColumns(t *testing.T) {
	values := []any{nil, pgtype.Numeric{}}
	fields := []pgconn.FieldDescription{
		{DataTypeOID: pgtype.NumericOID, Format: pgtype.TextFormatCode},
		{DataTypeOID: pgtype.NumericOID, Format: pgtype.BinaryFormatCode},
	}
	useWireText(fields, values, [][]byte{nil, {0, 1}})
	assert.Nil(t, values[0])
	assert.Equal(t, pgtype.Numeric{}, values[1])
}
