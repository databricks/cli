package zerobus

import (
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReadRecordsFormats(t *testing.T) {
	for name, in := range map[string]string{
		"array":    `[{"id": 1}, {"id": 9223372036854775807}]`,
		"lines":    "{\"id\": 1}\n\n{\"id\": 9223372036854775807}\n",
		"inline":   ` {"id": 1} {"id": 9223372036854775807}`,
		"adjacent": `{"id": 1}{"id": 9223372036854775807}`,
	} {
		t.Run(name, func(t *testing.T) {
			rows, err := ReadRecords(strings.NewReader(in))
			require.NoError(t, err)
			var got []string
			for _, row := range rows {
				got = append(got, string(row))
			}
			// Records are passed through untouched, so int64 max is not rounded.
			// Compare bytes: JSONEq decodes numbers to float64 and would hide rounding.
			assert.Equal(t, []string{`{"id": 1}`, `{"id": 9223372036854775807}`}, got)
		})
	}
}

func TestReadRecordsEmpty(t *testing.T) {
	rows, err := ReadRecords(strings.NewReader("  \n"))
	require.NoError(t, err)
	assert.Empty(t, rows)
}

func TestReadRecordsBOM(t *testing.T) {
	for name, tc := range map[string]struct {
		input string
		want  []string
	}{
		"JSON Lines": {
			input: "\xef\xbb\xbf{\"id\": 1}\n{\"id\": 2}\n",
			want:  []string{`{"id": 1}`, `{"id": 2}`},
		},
		"array": {
			input: "\xef\xbb\xbf[{\"id\": 1}]",
			want:  []string{`{"id": 1}`},
		},
		"only BOM": {
			input: "\xef\xbb\xbf",
		},
		"empty": {},
	} {
		t.Run(name, func(t *testing.T) {
			rows, err := ReadRecords(strings.NewReader(tc.input))
			require.NoError(t, err)
			var got []string
			for _, row := range rows {
				got = append(got, string(row))
			}
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestJSONArrayLen(t *testing.T) {
	rows := []json.RawMessage{json.RawMessage(`{"id":1}`), json.RawMessage(`{"id":2}`)}
	assert.Equal(t, len(`[{"id":1},{"id":2}]`), JSONArrayLen(rows))
	assert.Equal(t, 2, JSONArrayLen[json.RawMessage](nil))
	assert.Equal(t, len(`[{},{}]`), JSONArrayLen([][]byte{[]byte(`{}`), []byte(`{}`)}))
}

func TestReadRecordsRejectsInvalidInput(t *testing.T) {
	errRead := errors.New("read failed")
	for name, tc := range map[string]struct {
		input          string
		readErr        error
		wantErr        string
		wantUnexpected bool
	}{
		"read error after array": {
			input:   `[{"id": 1}] `,
			readErr: errRead,
			wantErr: "reading the input",
		},
		"data after array object": {
			input:   `[{"id": 1}] {"id": 2}`,
			wantErr: "content after the JSON array",
		},
		"data after array garbage": {
			input:   `[{"id": 1}] x`,
			wantErr: "content after the JSON array",
		},
		"truncated value after array": {
			input:   `[{"id": 1}] "abc`,
			wantErr: "content after the JSON array",
		},
		"truncated array": {
			input:          `[{"id": 1},`,
			wantErr:        "not a valid JSON array",
			wantUnexpected: true,
		},
		"truncated JSON Lines": {
			input:          "{\"id\": 1}\n{\"id\": ",
			wantErr:        "record 2 is not valid JSON",
			wantUnexpected: true,
		},
		"number line": {
			input:   "1\n",
			wantErr: "record 1 is not a JSON object",
		},
		"string line": {
			input:   `"x"`,
			wantErr: "record 1 is not a JSON object",
		},
		"non-object in array": {
			input:   `[{"id": 1}, 2]`,
			wantErr: "record 2 is not a JSON object",
		},
	} {
		t.Run(name, func(t *testing.T) {
			var r io.Reader = strings.NewReader(tc.input)
			if tc.readErr != nil {
				r = io.MultiReader(r, iotest.ErrReader(tc.readErr))
			}
			_, err := ReadRecords(r)
			require.ErrorContains(t, err, tc.wantErr)
			assert.Equal(t, tc.wantUnexpected, errors.Is(err, io.ErrUnexpectedEOF))
			if tc.readErr != nil {
				assert.ErrorIs(t, err, tc.readErr)
			}
		})
	}
}
