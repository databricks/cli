package aircmd

import (
	"github.com/databricks/cli/cmd/air/recap2026"
	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/spf13/cobra"
)

func newRecap2026Command() *cobra.Command {
	var statsFile string
	cmd := &cobra.Command{
		Use:   "recap2026",
		Args:  root.NoArgs,
		Short: "Create your 2026 AI Runtime recap",
		Long: `Generate your 2026 AI Runtime recap as shareable PNG cards and save them
to a new folder in your workspace home, including an overview of the cards.
Add --open to open the workspace folder in your browser. No workload is submitted.`,
		Example: `  # See your 2026 on AI Runtime as shareable cards
  databricks air recap2026`,
	}
	recap2026.AddFlags(cmd, &statsFile)
	cmd.PreRunE = func(cmd *cobra.Command, args []string) error {
		if err := root.MustWorkspaceClient(cmd, args); err != nil {
			return renderWorkspaceClientError(cmd.Context(), cmd, err)
		}
		return nil
	}
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		ctx := cmd.Context()
		return recap2026.Run(ctx, cmd, cmdctx.WorkspaceClient(ctx), statsFile, runClock())
	}
	return cmd
}
