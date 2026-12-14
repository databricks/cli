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
			got, gotDiags := normalizeMessage(m, "test/v1.Message", src)
			assert.Equal(t, wantDiags, gotDiags)
			assert.Equal(t, want.AsAny(), got.AsAny())
		})
	}
}

// The classic SDK sends a bytes field's text as it is, so a bytes field takes only the
// text that sdk-go sends: canonical standard base64 that isn't empty.
func TestNormalizeMessageChecksBase64(t *testing.T) {
	m := &Mapping{Schemas: map[string]*Schema{
		"test/v1.Message": {Fields: map[string]*Field{
			"script": {Go: "Script", Type: JSONTypeBytes},
		}},
	}}
	cases := []struct {
		name    string
		input   string
		wantErr string
	}{
		{
			name:  "canonical base64",
			input: `{"script": "ZWNobyBoaQ=="}`,
		},
		{
			name:    "plain text",
			input:   `{"script": "echo hi"}`,
			wantErr: "invalid script: must be standard base64 with padding and without line breaks",
		},
		{
			name:    "a line break",
			input:   `{"script": "ZWNobyBo\naQ=="}`,
			wantErr: "invalid script: must be standard base64 with padding and without line breaks",
		},
		{
			// sdk-go leaves out an empty bytes field.
			name:    "empty",
			input:   `{"script": ""}`,
			wantErr: "invalid script: must not be empty",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src, err := jsonloader.LoadJSON([]byte(tc.input), "(inline)")
			require.NoError(t, err)
			got, diags := normalizeMessage(m, "test/v1.Message", src)
			if tc.wantErr == "" {
				require.NoError(t, diags.Error())
				assert.Equal(t, map[string]any{"script": "ZWNobyBoaQ=="}, got.AsAny())
				return
			}
			assert.EqualError(t, diags.Error(), tc.wantErr)
			assert.Equal(t, map[string]any{}, got.AsAny())
		})
	}
}
