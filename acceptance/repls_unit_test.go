package acceptance_test

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/databricks/cli/libs/testdiff"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// -norepl must leave ACC_REPLS empty, because ptytest reads that file and would
// otherwise apply the replacements to the screen.
func TestWriteReplsFileNoRepl(t *testing.T) {
	repls := []testdiff.Replacement{{Old: regexp.MustCompile(`abc`), New: "[X]"}}
	path := filepath.Join(t.TempDir(), ReplsEnvVar)

	assert.Equal(t, 1, writeReplsFile(t, path, repls, false))
	b, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Contains(t, string(b), `"[X]"`)

	assert.Equal(t, 0, writeReplsFile(t, path, repls, true))
	b, err = os.ReadFile(path)
	require.NoError(t, err)
	assert.Empty(t, b)
}
