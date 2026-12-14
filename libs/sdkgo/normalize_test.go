package sdkgo

import (
	"testing"

	"github.com/databricks/cli/libs/dyn/convert"
	"github.com/databricks/cli/libs/dyn/jsonloader"
	"github.com/databricks/cli/libs/flags"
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

// A bytes field with a decoder takes the text that its server takes, as its flag or
// argument does, and holds the canonical base64 that sdk-go decodes to the same bytes.
func TestNormalizeMessageDecodesBase64(t *testing.T) {
	m := &Mapping{Schemas: map[string]*Schema{
		"test/v1.Message": {Fields: map[string]*Field{
			"script": {Go: "Script", Type: JSONTypeBytes, Base64: flags.DecodeJacksonBase64},
			"data":   {Go: "Data", Type: JSONTypeBytes},
		}},
	}}
	cases := []struct {
		name    string
		input   string
		want    map[string]any
		wantErr string
	}{
		{
			name:  "canonical base64",
			input: `{"script": "ZWNobyBoaQ=="}`,
			want:  map[string]any{"script": "ZWNobyBoaQ=="},
		},
		{
			name:  "a line break between groups",
			input: `{"script": "ZWNo\nbyBoaQ=="}`,
			want:  map[string]any{"script": "ZWNobyBoaQ=="},
		},
		{
			name:  "nonzero padding bits",
			input: `{"script": "ZWNobyBoaR=="}`,
			want:  map[string]any{"script": "ZWNobyBoaQ=="},
		},
		{
			name:  "a field without a decoder",
			input: `{"data": "ZWNobyBoaR=="}`,
			want:  map[string]any{"data": "ZWNobyBoaR=="},
		},
		{
			name:    "text that the decoder refuses",
			input:   `{"script": "echo hi"}`,
			want:    map[string]any{},
			wantErr: "invalid script: must be standard base64 with padding",
		},
		{
			// The field stays empty, which sdk-go leaves out of the request, since only a
			// required one must not be empty, which the command checks after --json.
			name:  "empty",
			input: `{"script": ""}`,
			want:  map[string]any{"script": ""},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src, err := jsonloader.LoadJSON([]byte(tc.input), "(inline)")
			require.NoError(t, err)
			got, diags := normalizeMessage(m, "test/v1.Message", src)
			if tc.wantErr == "" {
				assert.NoError(t, diags.Error())
			} else {
				assert.EqualError(t, diags.Error(), tc.wantErr)
			}
			assert.Equal(t, tc.want, got.AsAny())
		})
	}
}
