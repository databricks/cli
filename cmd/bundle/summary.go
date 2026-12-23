package bundle

import (
	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config/mutator"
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

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		if err := checkIncludeReferences(cmd, includeReferences); err != nil {
			return err
		}

		b, err := utils.ProcessBundle(cmd, utils.ProcessOptions{
			ReadState:         true,
			AlwaysPull:        forcePull,
			IncludeLocations:  includeLocations,
			IncludeReferences: includeReferences,
			InitIDs:           true,
			// Let users inspect a bundle that pins the removed Terraform engine, or one
			// with a "*", "." or "[" resource key (its ID is needed to bind it again under a new key).
			InitFunc: func(b *bundle.Bundle) {
				b.AllowTerraformEngineConfig = true
				b.AllowStarInResourceKey = true
			},
		})
		if err != nil {
			return err
		}
		bundle.ApplyContext(cmd.Context(), b, mutator.InitializeURLs())
		if logdiag.HasError(cmd.Context()) {
			return root.ErrAlreadyPrinted
		}
		err = showSummary(cmd, b, includeLocations)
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

func showSummary(cmd *cobra.Command, b *bundle.Bundle, includeLocations bool) error {
	if root.OutputType(cmd) == flags.OutputText {
		return render.RenderSummary(cmd.Context(), cmd.OutOrStdout(), b)
	}
	if root.OutputType(cmd) == flags.OutputJSON {
		return renderConfigJSON(cmd, b, true, includeLocations)
	}
	return nil
}
