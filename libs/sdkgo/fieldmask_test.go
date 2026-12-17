package sdkgo

import (
	"testing"

	"github.com/databricks/sdk-go/core/types"
	"github.com/spf13/pflag"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// widget is a message of sdk-go, whose fieldmask tags name its fields' paths.
type widget struct {
	DisplayName *string `fieldmask:"display_name"`
	Description *string `fieldmask:"description"`
}

func TestSetFieldMask(t *testing.T) {
	testCases := []struct {
		name  string
		paths string
		want  string
	}{
		{
			name:  "one path",
			paths: "display_name",
			want:  "display_name",
		},
		{
			name:  "paths that sdk-go sorts and deduplicates",
			paths: "display_name,description,display_name",
			want:  "description,display_name",
		},
		{
			name:  "the wildcard",
			paths: "*",
			want:  "*",
		},
		{
			name:  "no paths",
			paths: "",
			want:  "",
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			var mask *types.FieldMask[widget]
			require.NoError(t, SetFieldMask(&mask, tc.paths))
			require.NotNil(t, mask)
			assert.Equal(t, tc.want, mask.String())
		})
	}
}

func TestSetFieldMaskFailsOnAnInvalidPath(t *testing.T) {
	testCases := []struct {
		name  string
		paths string
		err   string
	}{
		{
			name:  "a path that isn't a field",
			paths: "display_name,owner",
			err:   `invalid field mask path "owner": field "owner" does not exist`,
		},
		{
			name:  "a space after a comma",
			paths: "display_name, description",
			err:   `invalid field mask path " description": field " description" does not exist`,
		},
		{
			name:  "an empty path",
			paths: "display_name,",
			err:   `invalid field mask path "": path is empty`,
		},
		{
			name:  "the wildcard beside another path",
			paths: "*,description",
			err:   `invalid field mask: path "*" cannot be combined with other paths`,
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			var mask *types.FieldMask[widget]
			assert.EqualError(t, SetFieldMask(&mask, tc.paths), tc.err)
			assert.Nil(t, mask)
		})
	}
}

func TestFieldMaskVar(t *testing.T) {
	var mask *types.FieldMask[widget]
	fs := pflag.NewFlagSet("test", pflag.ContinueOnError)
	FieldMaskVar(fs, &mask, "update-mask", "The fields to update.")
	f := fs.Lookup("update-mask")
	assert.Equal(t, "string", f.Value.Type())
	assert.Empty(t, f.DefValue)

	require.NoError(t, fs.Parse([]string{"--update-mask", "display_name,description"}))
	require.NotNil(t, mask)
	assert.Equal(t, "description,display_name", mask.String())
	assert.Equal(t, "description,display_name", f.Value.String())

	// The classic SDK leaves out an empty string flag.
	require.NoError(t, fs.Set("update-mask", ""))
	assert.Nil(t, mask)
	assert.Empty(t, f.Value.String())

	err := fs.Parse([]string{"--update-mask", "owner"})
	assert.EqualError(t, err, `invalid argument "owner" for "--update-mask" flag: `+
		`invalid field mask path "owner": field "owner" does not exist`)
}
