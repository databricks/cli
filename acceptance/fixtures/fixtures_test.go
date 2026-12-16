package fixtures

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/databricks/cli/acceptance/internal/selection"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A source that no longer exists, after a rename, would silently stop selecting the tests
// that subscribe to the fixture.
func TestSourcesExist(t *testing.T) {
	for name, fixture := range All {
		for _, source := range fixture.Sources {
			assert.True(t, strings.HasPrefix(source, "acceptance/"), "%s: source %q must be under acceptance/", name, source)
			info, err := os.Stat(repoPath(source))
			if assert.NoError(t, err, "%s: source %q", name, source) {
				assert.Equal(t, strings.HasSuffix(source, "/"), info.IsDir(), "%s: source %q must end in / if and only if it is a directory", name, source)
			}
		}
	}
}

// tools/testmask starts the PR cloud run for a change under acceptance/fixtures/, but under
// acceptance/internal/ only for a Go file. A source file of another kind there would select
// cloud tests that the PR cloud run is skipped for.
func TestInternalSourcesAreGo(t *testing.T) {
	for name, fixture := range All {
		for _, source := range fixture.Sources {
			if !strings.HasPrefix(source, "acceptance/internal/") || !strings.HasSuffix(source, "/") {
				continue
			}
			err := filepath.WalkDir(repoPath(source), func(path string, d fs.DirEntry, err error) error {
				if err != nil || d.IsDir() {
					return err
				}
				rel, err := filepath.Rel(repoPath(source), path)
				if err != nil {
					return err
				}
				rel = filepath.ToSlash(rel)
				assert.True(t, strings.HasSuffix(rel, ".go") || selection.IsUnbuiltSourceFile(rel), "%s: %s%s is a source but not Go", name, source, rel)
				return nil
			})
			require.NoError(t, err)
		}
	}
}

func repoPath(source string) string {
	return filepath.Join("..", "..", filepath.FromSlash(source))
}
