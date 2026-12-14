package sdkgo

import (
	"testing"

	"github.com/databricks/cli/libs/dyn/convert"
	"github.com/databricks/cli/libs/dyn/jsonloader"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestNormalizeMessageMatchesClassic covers the types that the sdk-go requests in
// json_test.go don't have, against convert.Normalize on a struct with the same fields.
func TestNormalizeMessageMatchesClassic(t *testing.T) {
	m := &Mapping{Schemas: map[string]*Schema{
		"test/v1.Message": {Fields: map[string]*Field{
			"params":     {Go: "Params", Type: JSONTypeObject},
			"rows":       {Go: "Rows", Type: JSONTypeArray, Items: JSONTypeObject},
			"value_from": {Go: "ValueFrom", Type: JSONTypeString},
		}},
	}}
	type message struct {
		Params    map[string]any   `json:"params,omitempty"`
		Rows      []map[string]any `json:"rows,omitempty"`
		ValueFrom string           `json:"value_from,omitempty"`
	}

	cases := []struct {
		name  string
		input string
	}{
		{
			name:  "struct values pass through",
			input: `{"params": {"n": "60", "o": {"v": true}, "l": [1]}, "rows": [{"a": 1}]}`,
		},
		{
			name:  "struct that is not an object",
			input: `{"params": "x", "rows": [1]}`,
		},
		{
			name:  "valueFrom hint",
			input: `{"valueFrom": "x"}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src, err := jsonloader.LoadJSON([]byte(tc.input), "(inline)")
			require.NoError(t, err)
			want, wantDiags := convert.Normalize(message{}, src)
			got, gotDiags := normalizeMessage(m, "test/v1.Message", src, nil)
			assert.Equal(t, wantDiags, gotDiags)
			assert.Equal(t, want.AsAny(), got.AsAny())
		})
	}
}
