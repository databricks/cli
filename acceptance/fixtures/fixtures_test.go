package fixtures

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/databricks/cli/acceptance/internal"
	"github.com/databricks/cli/acceptance/internal/selection"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A source that no longer exists, after a rename, would silently stop selecting the tests
// that subscribe to the fixture.
func TestSourcesExist(t *testing.T) {
	for name, fixture := range internal.RegisteredFixtures() {
		for _, source := range fixture.Sources {
			// tools/testmask starts the cloud run for acceptance/ by its own rules, and for the
			// one source outside it by name (wheelSourcesPrefix).
			known := strings.HasPrefix(source, "acceptance/") || source == "python/databricks/"
			assert.True(t, known && strings.HasSuffix(source, "/"), "%s: source %q must be a directory under acceptance/ ending in /, or one tools/testmask names", name, source)
			info, err := os.Stat(repoPath(source))
			if assert.NoError(t, err, "%s: source %q", name, source) {
				assert.True(t, info.IsDir(), "%s: source %q is not a directory", name, source)
			}
		}
	}
}

// Under acceptance/fixtures/ and acceptance/internal/, tools/testmask starts the PR cloud run
// only for a Go file. A source file of another kind would select cloud tests that the PR
// cloud run is skipped for. Only tracked files count: those are what a PR changes.
func TestSourcesAreGo(t *testing.T) {
	for name, fixture := range internal.RegisteredFixtures() {
		for _, source := range fixture.Sources {
			if !strings.HasPrefix(source, "acceptance/") {
				continue
			}
			out, err := exec.Command("git", "-C", repoPath(""), "ls-files", "--", source).Output()
			require.NoError(t, err)
			for file := range strings.FieldsSeq(string(out)) {
				rel := strings.TrimPrefix(file, source)
				assert.True(t, strings.HasSuffix(rel, ".go") || selection.IsUnbuiltSourceFile(rel), "%s: %s is a source but not Go", name, file)
			}
		}
	}
}

func repoPath(source string) string {
	return filepath.Join("..", "..", filepath.FromSlash(source))
}
