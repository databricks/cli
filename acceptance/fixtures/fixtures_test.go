package fixtures

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// A source that no longer exists, after a rename, would silently stop selecting the tests
// that subscribe to the fixture.
func TestSourcesExist(t *testing.T) {
	for name, fixture := range All {
		for _, source := range fixture.Sources {
			assert.True(t, strings.HasPrefix(source, "acceptance/") && strings.HasSuffix(source, "/"), "%s: source %q must be a directory under acceptance/, ending in /", name, source)
			info, err := os.Stat(filepath.Join("..", "..", filepath.FromSlash(source)))
			if assert.NoError(t, err, "%s: source %q", name, source) {
				assert.True(t, info.IsDir(), "%s: source %q is not a directory", name, source)
			}
		}
	}
}
