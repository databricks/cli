// Package validatebitmap checks that a config's bundle bitmap decodes, in Go and in Python, to
// what "bundle bitmap" prints.
package validatebitmap

import (
	"github.com/databricks/cli/acceptance/bundle/invariant"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func init() {
	invariant.Register("validate_bitmap", run)
}

// run checks that every config validates, and that its bitmap survives encoding: the CLI decoder
// and the databricks-bundles Python decoder (text and JSON each) reproduce what the bitmap
// command prints before encoding. Nothing is deployed, so the harness destroys nothing.
func run(v invariant.Variant) {
	v.MustCLI("bundle", "validate")
	v.MustCLI("bundle", "validate", "-o", "json")

	bitmapText := v.MustCLI("bundle", "bitmap", "bitmap", "-o", "text")
	// Every config names its bundle; this guards against comparing two empty decodes.
	assert.Contains(v.T(), bitmapText, "P   bundle.name")

	bitmapJSON := v.MustCLI("bundle", "bitmap", "bitmap", "-o", "json")
	bitmapEncoded := v.MustCLI("bundle", "bitmap", "bitmap")

	decodedText := v.MustCLIWithStdin(bitmapEncoded, "bundle", "bitmap", "decode")
	decodedJSON := v.MustCLIWithStdin(bitmapEncoded, "bundle", "bitmap", "decode", "-o", "json")

	assert.Equal(v.T(), bitmapText, decodedText)
	assert.Equal(v.T(), bitmapJSON, decodedJSON)

	pyText, pyJSON, err := v.DecodeBitmapWithPython(bitmapEncoded)
	require.NoError(v.T(), err)
	assert.Equal(v.T(), bitmapText, pyText)
	assert.Equal(v.T(), bitmapJSON, pyJSON)
}
