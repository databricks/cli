package aircmd

import (
	"context"
	"fmt"
	"strconv"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/spf13/cobra"
)

// nodeChooser picks the node of a multi-node session when --node wasn't given: from a picker on a
// terminal, or node 0 otherwise. The node count comes from the session's server, so nothing here
// depends on the accelerator type.
func nodeChooser(cmd *cobra.Command) func(ctx context.Context, nodeCount int) (int, error) {
	if cmd.Flags().Changed("node") {
		return nil
	}
	return chooseNode
}

func chooseNode(ctx context.Context, nodeCount int) (int, error) {
	if !cmdio.IsPromptSupported(ctx) {
		cmdio.LogString(ctx, fmt.Sprintf("This session has %d nodes; connecting to node 0. Pass --node to connect to another.", nodeCount))
		return 0, nil
	}
	items := make([]cmdio.Tuple, nodeCount)
	for i := range nodeCount {
		items[i] = cmdio.Tuple{Name: "node " + strconv.Itoa(i), Id: strconv.Itoa(i)}
	}
	id, err := cmdio.SelectOrdered(ctx, items, fmt.Sprintf("This session has %d nodes. Connect to", nodeCount))
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(id)
}
