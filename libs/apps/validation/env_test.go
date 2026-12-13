package validation

import (
	"runtime"
	"testing"

	"github.com/databricks/cli/internal/testutil"
	"github.com/stretchr/testify/assert"
)

func TestRunValidationCommandUsesEnv(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the command is a POSIX shell test")
	}
	testutil.CleanupEnvironment(t)
	t.Setenv("VALIDATION_ENV_PROBE", "inherited")
	command := `test "$VALIDATION_ENV_PROBE" = given`

	// Without an environment the command gets this process's.
	assert.NotNil(t, runValidationCommand(t.Context(), t.TempDir(), command, nil))

	// With one it gets that, and nothing of this process's.
	assert.Nil(t, runValidationCommand(t.Context(), t.TempDir(), command, []string{"VALIDATION_ENV_PROBE=given"}))
}
