package zerobus

import (
	"context"

	"github.com/databricks/cli/cmd/root"
	"github.com/spf13/cobra"
)

// GroupID is the root help group for Zerobus commands.
const GroupID = "ingestion"

// Spec declares the Zerobus command group.
var Spec = root.CommandSpec{
	Use:     "zerobus",
	Short:   "Write data to Unity Catalog tables with Zerobus",
	GroupID: GroupID,
	Build:   buildGroup,
}

func buildGroup(ctx context.Context, cmd *cobra.Command) {
	cmd.RunE = root.ReportUnknownSubcommand
	cmd.AddCommand(root.NewCommand(ctx, ingestSpec))
}
