package artifacts

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func loadForExpandGlobs(t *testing.T, yaml string) *bundle.Bundle {
	root, diags := config.LoadFromBytes("databricks.yml", []byte(yaml))
	require.NoError(t, diags.Error())
	return &bundle.Bundle{Config: *root}
}

func applyExpandGlobs(t *testing.T, b *bundle.Bundle, name string) {
	ctx := logdiag.InitContext(t.Context())
	logdiag.SetCollect(ctx, true)
	bundle.ApplyContext(ctx, b, expandGlobs{name: name})
	require.Empty(t, logdiag.FlushCollected(ctx))
}

// What "bundle validate -o json --include-locations" shows of an expanded list: an
// entry made from a match has no location of its own, its source has the one of the
// pattern, and an entry that is not a pattern keeps both.
func TestExpandGlobsLocations(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"a.jar", "b.jar", "c.txt"} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), nil, 0o600))
	}
	// Single quotes: a Windows path has backslashes.
	b := loadForExpandGlobs(t, fmt.Sprintf(`
artifacts:
  jars:
    files:
      - source: '%s'
      - source: '%s'
`, filepath.Join(dir, "*.jar"), filepath.Join(dir, "c.txt")))

	applyExpandGlobs(t, b, "jars")

	assert.Equal(t, []config.ArtifactFile{
		{Source: filepath.Join(dir, "a.jar")},
		{Source: filepath.Join(dir, "b.jar")},
		{Source: filepath.Join(dir, "c.txt")},
	}, b.Config.Artifacts["jars"].Files)

	position := func(path ...any) string {
		l := b.Config.GetLocationOf(structpath.NewPath(nil, append([]any{"artifacts", "jars", "files"}, path...)...))
		return fmt.Sprintf("%s:%d:%d", l.File, l.Line, l.Column)
	}
	assert.Equal(t, ":0:0", position(0))
	assert.Equal(t, "databricks.yml:5:17", position(0, "source"))
	assert.Equal(t, ":0:0", position(1))
	assert.Equal(t, "databricks.yml:5:17", position(1, "source"))
	assert.Equal(t, "databricks.yml:6:9", position(2))
	assert.Equal(t, "databricks.yml:6:17", position(2, "source"))
}

// An artifact that has no files after the expansion has "files": [] in the JSON output.
func TestExpandGlobsNoFiles(t *testing.T) {
	b := loadForExpandGlobs(t, `
artifacts:
  built:
    build: make
`)

	applyExpandGlobs(t, b, "built")

	tree, err := b.Config.OutputTree(&b.Config)
	require.NoError(t, err)
	out, err := json.Marshal(tree)
	require.NoError(t, err)
	assert.JSONEq(t, `{"artifacts": {"built": {"build": "make", "files": []}}}`, string(out))
}
