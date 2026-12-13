package bundle

import (
	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/render"
	"github.com/databricks/cli/cmd/bundle/utils"
	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/spf13/cobra"
)

func newSummaryCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "summary",
		Short: "Summarize resources deployed by this bundle",
		Long: `Summarize resources deployed by this bundle with their workspace URLs.
Useful after deployment to see what was created and where to find it.`,
		Args: root.NoArgs,
	}

	var forcePull bool
	var includeLocations bool
	var includeReferences bool
	cmd.Flags().BoolVar(&forcePull, "force-pull", false, "Skip local cache and load the state from the remote workspace")
	cmd.Flags().BoolVar(&includeLocations, "include-locations", false, "Include location information in the output")
	cmd.Flags().MarkHidden("include-locations")
	cmd.Flags().BoolVar(&includeReferences, "include-references", false, "Include information about ${...} references in the JSON output")
	cmd.Flags().MarkHidden("include-references")
	root.SupportHTMLOutput(cmd)

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		if err := checkIncludeReferences(cmd, includeReferences); err != nil {
			return err
		}

		// The page draws references as arrows and shows where things are defined.
		html := root.OutputType(cmd) == flags.OutputHTML

		b, err := utils.ProcessBundle(cmd, utils.ProcessOptions{
			ReadState:         true,
			AlwaysPull:        forcePull,
			IncludeLocations:  includeLocations || html,
			IncludeReferences: includeReferences || html,
			InitIDs:           true,
			// Let users inspect a bundle that pins the removed Terraform engine, or one
			// with a "*" resource key (its ID is needed to bind it again under a new key).
			InitFunc: func(b *bundle.Bundle) {
				b.AllowTerraformEngineConfig = true
				b.AllowStarInResourceKey = true
			},
		})
		if err != nil {
			return err
		}
		err = showSummary(cmd, b)
		if err != nil {
			return err
		}

		if logdiag.HasError(cmd.Context()) {
			return root.ErrAlreadyPrinted
		}

		return nil
	}

	return cmd
}

func showSummary(cmd *cobra.Command, b *bundle.Bundle) error {
	switch root.OutputType(cmd) {
	case flags.OutputText:
		return render.RenderSummary(cmd.Context(), cmd.OutOrStdout(), b)
	case flags.OutputJSON:
		return renderJsonOutput(cmd, b)
	case flags.OutputHTML:
		return renderHTMLOutput(cmd, b, nil)
	}
	return nil
}
