// Copied from cmd/bundle/deploy.go and adapted for pipelines use.
// Consider if changes made here should be made to the bundle counterpart as well.
package pipelines

import (
	"fmt"
	"maps"
	"slices"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config/mutator"
	"github.com/databricks/cli/cmd/bundle/utils"
	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/spf13/cobra"
)

func deployCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "deploy",
		Short: "Deploy pipelines",
		Long:  `Deploy pipelines by uploading all files defined in the project to the target workspace, and creating or updating the pipelines defined in the workspace.`,
		Args:  root.NoArgs,
	}

	var force bool
	var forceLock bool
	var failOnActiveRuns bool
	var autoApprove bool
	var verbose bool
	var quiet int
	cmd.Flags().BoolVar(&force, "force", false, "Force-override Git branch validation and overwrite remote modifications of dashboards, Genie agents and the last deployment.")
	cmd.Flags().BoolVar(&forceLock, "force-lock", false, "Force acquisition of deployment lock.")
	cmd.Flags().BoolVar(&failOnActiveRuns, "fail-on-active-runs", false, "Fail if there are running pipelines in the deployment.")
	cmd.Flags().BoolVar(&autoApprove, "auto-approve", false, "Skip interactive approvals that might be required for deployment.")
	cmd.Flags().BoolVar(&verbose, "verbose", false, "Enable verbose output.")
	cmd.Flags().CountVarP(&quiet, "quiet", "q", "Reduce output: -q prints only the summary, -qq prints only warnings and errors.")
	// Verbose flag currently only affects file sync output, it's used by the vscode extension
	cmd.Flags().MarkHidden("verbose")

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		b, err := utils.ProcessBundle(cmd, utils.ProcessOptions{
			InitFunc: func(b *bundle.Bundle) {
				b.Config.Bundle.Force = force
				utils.SetForceLock(cmd, b, forceLock)
				b.AutoApprove = autoApprove
				b.Quiet = bundle.QuietLevel(quiet)

				if cmd.Flag("fail-on-active-runs").Changed {
					b.Config.Bundle.Deployment.FailOnActiveRuns = new(failOnActiveRuns)
				}
			},
			Verbose:         verbose,
			SkipInitContext: false,
			AlwaysPull:      true,
			FastValidate:    true,
			Build:           true,
			Deploy:          true,
			IsPipelinesCLI:  true,
		})
		if err != nil {
			return err
		}
		ctx := cmd.Context()

		// --quiet suppresses the per-resource lines, matching bundle deploy.
		if b.Quiet >= bundle.QuietSummary {
			return nil
		}

		bundle.ApplyContext(ctx, b, mutator.InitializeURLs())
		if logdiag.HasError(ctx) {
			return root.ErrAlreadyPrinted
		}

		for _, group := range b.Config.Resources.AllResources() {
			for _, resourceKey := range slices.Sorted(maps.Keys(group.Resources)) {
				resource := group.Resources[resourceKey]
				// Skip unsupported resources and unavailable URLs; otherwise we'd print
				// "View your <resource> here:" with a blank URL.
				url, supported := resource.GetURL()
				if !supported || url == "" {
					continue
				}
				cmdio.LogString(ctx, fmt.Sprintf("View your %s %s here: %s", resource.ResourceDescription().SingularName, resourceKey, url))
			}
		}

		return nil
	}
	return cmd
}
