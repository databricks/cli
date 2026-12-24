package interp

import (
	"flag"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var updateFields = flag.Bool("update", false, "rewrite bundle/spec/gen_fields.json")

// TestFieldsJSONIsCurrent fails when gen_fields.json, which lint.py and render.py read, no longer
// says what the spec and the config types say. Rewrite it with ./task generate-spec.
func TestFieldsJSONIsCurrent(t *testing.T) {
	src, err := os.ReadFile("../initialize.dspec")
	require.NoError(t, err)
	got := FieldsJSON(string(src))
	if *updateFields {
		require.NoError(t, os.WriteFile("../gen_fields.json", []byte(got), 0o644))
		return
	}
	want, err := os.ReadFile("../gen_fields.json")
	require.NoError(t, err)
	assert.Equal(t, string(want), got, "bundle/spec/gen_fields.json is stale: run ./task generate-spec")
}
