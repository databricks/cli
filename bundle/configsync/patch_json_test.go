package configsync

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"
)

func TestFormatPatchedJSON(t *testing.T) {
	for _, tc := range []struct {
		name  string
		input string
		want  string
		err   string
	}{
		{
			name:  "key order and exact numbers",
			input: `{"z":9007199254740993,"a":1.234567890123456789}`,
			want:  "{\n  \"z\": 9007199254740993,\n  \"a\": 1.234567890123456789\n}\n",
		},
		{
			name:  "escaping and scalar types",
			input: `["a\"b\\c\n", "001", true, false, null, {}, []]`,
			want:  "[\n  \"a\\\"b\\\\c\\n\",\n  \"001\",\n  true,\n  false,\n  null,\n  {},\n  []\n]\n",
		},
		{
			name:  "timestamp",
			input: "date: 2026-12-07T00:00:00Z",
			want:  "{\n  \"date\": \"2026-12-07T00:00:00Z\"\n}\n",
		},
		{
			name:  "alias",
			input: "a: &value 1\nb: *value",
			err:   `cannot represent YAML alias "value" in JSON`,
		},
		{
			name:  "unsupported tag",
			input: "!custom value",
			err:   `cannot represent YAML tag "!custom" in JSON`,
		},
		{
			name:  "non-JSON number",
			input: ".inf",
			err:   "invalid character",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var doc yaml.Node
			require.NoError(t, yaml.Unmarshal([]byte(tc.input), &doc))
			got, err := formatPatchedJSON(&doc)
			if tc.err != "" {
				require.ErrorContains(t, err, tc.err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, string(got))
		})
	}
}
