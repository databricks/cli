package root

import (
	"bytes"
	"testing"

	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/fakeworkspace"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The mode's name is checked where the mode is fixed, so that a command with an unusable
// value runs nothing: no bundle is loaded and no preinit script runs.
func TestExecuteRefusesInvalidFakeWorkspaceNameBeforeRunning(t *testing.T) {
	stderr := &bytes.Buffer{}
	ran := false
	cmd := &cobra.Command{
		Use:           "test",
		SilenceUsage:  true,
		SilenceErrors: true,
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			ran = true
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			ran = true
			return nil
		},
	}
	cmd.SetErr(stderr)

	ctx := env.Set(t.Context(), fakeworkspace.EnvVar, "not a name")
	err := execute(ctx, cmd, nil)
	require.Error(t, err)
	assert.False(t, ran, "the command ran with an invalid fake workspace name")
	assert.Equal(t, "Error: "+fakeworkspace.EnvVar+": invalid name \"not a name\": use letters, digits, '.', '_' and '-'\n", stderr.String())
	assert.NotZero(t, ExitStatus(err))
}

func TestExecuteRunsWithValidFakeWorkspaceName(t *testing.T) {
	ran := false
	cmd := &cobra.Command{
		Use: "test",
		RunE: func(cmd *cobra.Command, args []string) error {
			ran = true
			return nil
		},
	}
	ctx := env.Set(t.Context(), fakeworkspace.EnvVar, "")
	require.NoError(t, execute(ctx, cmd, nil))
	assert.True(t, ran)
}
