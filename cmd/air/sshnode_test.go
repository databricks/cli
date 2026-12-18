package aircmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/cmdio/cmdiotest"
	"github.com/databricks/cli/libs/termemu"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestChooseNodePicksFromThePicker(t *testing.T) {
	tm := cmdiotest.StartOnPipeterm(t, func(ctx context.Context) (int, error) {
		return chooseNode(ctx, 3)
	})
	tm.WaitForScreen("This session has 3 nodes. Connect to")
	tm.Type(termemu.KeyDown + termemu.KeyDown + termemu.KeyEnter)
	node, err := tm.Result()
	require.NoError(t, err)
	assert.Equal(t, 2, node)
}

// Without a terminal there is no picker: node 0, and how to pick another.
func TestChooseNodeWithoutATerminalConnectsToNodeZero(t *testing.T) {
	var stdout, stderr bytes.Buffer
	ctx := cmdio.InContext(t.Context(), cmdio.NewTestIOWith(strings.NewReader(""), &stdout, &stderr, cmdio.TestOptions{}))
	node, err := chooseNode(ctx, 3)
	require.NoError(t, err)
	assert.Equal(t, 0, node)
	assert.Contains(t, stdout.String()+stderr.String(), "This session has 3 nodes; connecting to node 0. Pass --node to connect to another.")
}

func TestNodeChooserOnlyWithoutNodeFlag(t *testing.T) {
	cmd := &cobra.Command{}
	cmd.Flags().Int("node", 0, "")
	assert.NotNil(t, nodeChooser(cmd))
	require.NoError(t, cmd.Flags().Set("node", "1"))
	assert.Nil(t, nodeChooser(cmd))
}

// A Ctrl-C at the picker ends only the prompt: ctx stays live, and it is still an interrupt.
func TestInterrupted(t *testing.T) {
	assert.True(t, interrupted(t.Context(), fmt.Errorf("connect: %w", cmdio.ErrCtrlC)))
	assert.False(t, interrupted(t.Context(), errors.New("failed")))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	assert.True(t, interrupted(ctx, errors.New("failed")))
}
