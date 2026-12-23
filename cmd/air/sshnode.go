package aircmd

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/log"
	"github.com/spf13/cobra"
)

// nodeChooser picks the node of a multi-node session when --node wasn't given: from a picker on a
// terminal, or node 0 otherwise. A remote command after -- never gets the picker, so a script that
// runs in a terminal doesn't stop at it. The node count comes from the session's server, so nothing
// here depends on the accelerator type.
func nodeChooser(cmd *cobra.Command, args []string) func(ctx context.Context, nodeCount int) (int, error) {
	if cmd.Flags().Changed("node") {
		return nil
	}
	if len(args) > 0 {
		return nodeZero
	}
	return chooseNode
}

// chooseNode asks for the node on a terminal. The picker needs no timeout of its own: it opens
// only on a multi-node session, whose server has no idle shutdown (the launcher keeps it up until
// the session's time limit), so the session can't end while the picker waits.
func chooseNode(ctx context.Context, nodeCount int) (int, error) {
	if !cmdio.IsPromptSupported(ctx) {
		return nodeZero(ctx, nodeCount)
	}
	// The picker opens only once the session is up, which can take many minutes: a key pressed
	// while waiting must not pick a node or filter the list.
	if err := cmdio.DiscardInput(ctx); err != nil {
		log.Debugf(ctx, "Failed to discard pending input: %v", err)
	}
	names := make([]string, nodeCount)
	for i := range nodeCount {
		names[i] = "node " + strconv.Itoa(i)
	}
	return cmdio.RunSelect(ctx, cmdio.SelectOptions{
		Label:        fmt.Sprintf("This session has %d nodes. Connect to", nodeCount),
		Items:        names,
		HideSelected: true,
	})
}

// nodeZero connects to node 0 and says, on stderr, how to pick another.
func nodeZero(ctx context.Context, nodeCount int) (int, error) {
	cmdio.LogString(ctx, fmt.Sprintf("This session has %d nodes; connecting to node 0. Pass --node to connect to another.", nodeCount))
	return 0, nil
}

// interrupted reports whether err ended a session that nobody connected to because the user
// interrupted it: a Ctrl-C, or a Ctrl-C at a prompt such as the node picker, which leaves ctx
// live. Either way nobody connected, so a new session's run is canceled as for any interrupt.
func interrupted(ctx context.Context, err error) bool {
	return ctx.Err() != nil || errors.Is(err, cmdio.ErrCtrlC)
}
