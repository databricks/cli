package acceptance_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A background job that holds the trace fd after its script exits must not hang the run, and
// must be reported also when the script fails, as tests expect some to.
func TestRunWithLogStopsReadingOutputOfLeftoverProcess(t *testing.T) {
	saved := scriptOutputWaitDelay
	scriptOutputWaitDelay = 200 * time.Millisecond
	t.Cleanup(func() { scriptOutputWaitDelay = saved })

	for _, tc := range []struct {
		name     string
		exitCode int
	}{
		{"script succeeds", 0},
		{"script fails", 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := os.Create(filepath.Join(t.TempDir(), "output.txt"))
			require.NoError(t, err)
			defer out.Close()

			script := fmt.Sprintf("exec 9>&2; sleep 10 >/dev/null 2>&1 & echo done; exit %d", tc.exitCode)
			cmd := exec.CommandContext(t.Context(), "bash", "-c", script)
			start := time.Now()
			_, leaked, err := runWithLog(t, cmd, out, false, time.Minute)

			assert.True(t, leaked)
			assert.Less(t, time.Since(start), 5*time.Second)
			if tc.exitCode == 0 {
				assert.NoError(t, err)
			} else {
				var exitErr *exec.ExitError
				require.ErrorAs(t, err, &exitErr)
				assert.Equal(t, tc.exitCode, exitErr.ExitCode())
			}
			assert.Equal(t, "done\n", readFile(t, out.Name()))
		})
	}
}

func TestRunWithLogReadsOutputUntilScriptEnds(t *testing.T) {
	out, err := os.Create(filepath.Join(t.TempDir(), "output.txt"))
	require.NoError(t, err)
	defer out.Close()

	cmd := exec.CommandContext(t.Context(), "bash", "-c", "echo one; (sleep 0.2; echo two) & wait")
	_, leaked, err := runWithLog(t, cmd, out, false, time.Minute)

	assert.False(t, leaked)
	assert.NoError(t, err)
	assert.Equal(t, "one\ntwo\n", readFile(t, out.Name()))
}

func readFile(t *testing.T, path string) string {
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	return string(data)
}
