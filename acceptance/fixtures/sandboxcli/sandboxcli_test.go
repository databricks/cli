package sandboxcli

import (
	"io"
	"testing"

	"github.com/databricks/cli/acceptance/internal"
	"github.com/stretchr/testify/require"
)

func TestRejectsUnsupportedCLISelections(t *testing.T) {
	for _, env := range []string{
		"CMD_SERVER_URL=http://server.test",
		"ACC_CLIPATH=databricks",
		"ACC_USEVERSION=1.8.0",
	} {
		t.Run(env, func(t *testing.T) {
			fx := &internal.FixtureContext{Env: []string{env}, Output: io.Discard}
			_, err := run(t.Context(), fx)
			require.ErrorContains(t, err, "generated sandbox commands require a source build")
		})
	}
}
