package artifacts

import (
	"errors"
	"io"
	"os/exec"
	"testing"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDoBuildFailureIsUserError(t *testing.T) {
	a := &config.Artifact{
		Path:         t.TempDir(),
		BuildCommand: "echo \"stream error: stream ID 7; INTERNAL_ERROR; received from peer\"\nexit 1",
	}
	ctx := cmdio.InContext(t.Context(), cmdio.NewTestIOWith(nil, io.Discard, io.Discard, cmdio.TestOptions{}))
	err := doBuild(ctx, "artifact", a)
	require.Error(t, err)
	userErr, ok := errors.AsType[logdiag.UserError](err)
	require.True(t, ok)
	assert.Equal(t, userErr.Err.Error(), err.Error())
	assert.ErrorContains(t, err, "build failed artifact")
	assert.ErrorContains(t, err, "stream error: stream ID 7; INTERNAL_ERROR; received from peer")
	_, ok = errors.AsType[*exec.ExitError](err)
	assert.True(t, ok)
}
