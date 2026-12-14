package execv

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A command that cannot be found is never handed off: Execv returns its error
// to the caller, whose own code still runs, so the hand-off function does not.
func TestExecvLookupFailureSkipsBeforeHandOff(t *testing.T) {
	ran := false
	ctx := WithBeforeHandOff(t.Context(), func() { ran = true })
	err := Execv(ctx, Options{Args: []string{"databricks-cli-test-no-such-command"}})
	require.ErrorContains(t, err, "databricks-cli-test-no-such-command")
	assert.False(t, ran)
}
