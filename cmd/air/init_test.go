package aircmd

import (
	"bytes"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/dbr"
	"github.com/databricks/cli/libs/flags"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestIsTransientCloneFailure(t *testing.T) {
	for message, want := range map[string]bool{
		"fatal: unable to access 'https://host/repo/': Could not resolve host: host":                    true,
		"fatal: unable to access 'https://host/repo/': Failed to connect to host: Connection timed out": true,
		"fatal: unable to access 'https://host/repo/': Failed to connect to host: Connection refused":   true,
		"fatal: Remote branch mian not found in upstream origin":                                        false,
		"fatal: repository 'https://host/repo/tree/main/dir/' not found":                                false,
		`exec: "git": executable file not found in $PATH`:                                               false,
	} {
		assert.Equal(t, want, isTransientCloneFailure(errors.New(message)), message)
	}
}

func TestInitWithoutWorkspaceCredentials(t *testing.T) {
	t.Setenv("DATABRICKS_HOST", "")
	t.Setenv("DATABRICKS_TOKEN", "")
	t.Setenv("DATABRICKS_CONFIG_PROFILE", "")
	t.Setenv("DATABRICKS_CONFIG_FILE", filepath.Join(t.TempDir(), "missing"))
	t.Setenv("DATABRICKS_CLI_DISABLE_TELEMETRY", "1")

	var stdout, stderr bytes.Buffer
	ctx := dbr.MockRuntime(t.Context(), dbr.Environment{IsDbr: true})
	ctx = cmdio.InContext(ctx, cmdio.NewTestIO(strings.NewReader(""), &stdout, &stderr))
	cmd := newInitCommand()
	cmd.SetContext(ctx)
	var output flags.Output
	cmd.Flags().VarP(&output, "output", "o", "")
	dir := t.TempDir()
	require.NoError(t, cmd.Flags().Set("output-dir", dir))
	require.NoError(t, cmd.PreRunE(cmd, nil))
	require.NoError(t, cmd.RunE(cmd, nil))
	for _, name := range []string{"README.md", "main.py", "workload.yaml"} {
		require.FileExists(t, filepath.Join(dir, "python-quickstart", name))
	}
}
