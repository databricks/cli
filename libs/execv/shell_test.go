package execv

import (
	"os"
	osexec "os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/databricks/cli/internal/testutil"
	"github.com/databricks/cli/libs/exec"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestShell_Windows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("skipping windows test")
	}

	cmdExePath, err := osexec.LookPath("cmd.exe")
	require.NoError(t, err)

	// Cleanup environment so that other shells like bash and sh are not used.
	testutil.NullEnvironment(t)

	// Configure PATH so that only cmd.exe shows up.
	binDir := t.TempDir()
	testutil.CopyFile(t, cmdExePath, filepath.Join(binDir, "cmd.exe"))
	t.Setenv("PATH", binDir)

	tests := []struct {
		name     string
		content  string
		exitCode int
	}{
		{name: "success", content: "echo hello", exitCode: 0},
		{name: "non-zero exit", content: "exit 127", exitCode: 127},
		{name: "command error", content: "not-a-command", exitCode: 1},
	}

	for _, test := range tests {
		dir := t.TempDir()
		t.Setenv("TMP", dir)

		prep, err := exec.PrepareShellCommand(test.content)
		require.NoError(t, err)

		// Verify that the temporary file is created.
		files, err := os.ReadDir(dir)
		require.NoError(t, err)
		assert.Len(t, files, 1)
		assert.Regexp(t, "cli-exec.*\\.cmd", files[0].Name())

		exitCode := -1
		opts := Options{
			Args:    prep.Args,
			Env:     []string{},
			Dir:     dir,
			cleanup: prep.CleanupFn,
			windowsExit: func(status int) {
				exitCode = status
			},
		}

		// Execute the script.
		handedOff := false
		ctx := WithBeforeHandOff(t.Context(), func() { handedOff = true })
		err = Execv(ctx, opts)
		require.NoError(t, err)
		assert.True(t, handedOff)

		// Verify that the temporary file is cleaned up after execution.
		files, err = os.ReadDir(dir)
		require.NoError(t, err)
		assert.Empty(t, files)

		// Verify that CLI would exit with the correct exit code.
		assert.Equal(t, test.exitCode, exitCode)
	}
}
