package convert

import (
	"testing"

	"github.com/databricks/cli/libs/climod"
	"github.com/databricks/cli/libs/dyn/jsonloader"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestNormalizeMessageStruct checks that an object without a schema normalizes as
// [Normalize] normalizes a map[string]any field.
func TestNormalizeMessageStruct(t *testing.T) {
	m := &climod.Mapping{Schemas: map[string]*climod.Schema{
		"test/v1.Message": {Fields: map[string]*climod.Field{
			"params": {Go: "Params", Type: climod.TypeObject},
			"rows":   {Go: "Rows", Type: climod.TypeArray, Items: climod.TypeObject},
		}},
	}}
	type message struct {
		Params map[string]any   `json:"params,omitempty"`
		Rows   []map[string]any `json:"rows,omitempty"`
	}

	cases := []struct {
		name  string
		input string
	}{
		{
			name:  "values pass through",
			input: `{"params": {"n": "60", "o": {"v": true}, "l": [1]}, "rows": [{"a": 1}]}`,
		},
		{
			name:  "not an object",
			input: `{"params": "x", "rows": [1]}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src, err := jsonloader.LoadJSON([]byte(tc.input), "(inline)")
			require.NoError(t, err)
			want, wantDiags := Normalize(message{}, src)
			got, gotDiags := NormalizeMessage(m, "test/v1.Message", src)
			assert.Equal(t, wantDiags, gotDiags)
			assert.Equal(t, want.AsAny(), got.AsAny())
		})
	}
}
