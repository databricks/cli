package bundle

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/deploy/snapshot"
	"github.com/databricks/cli/bundle/deployplan/plantext"
	"github.com/databricks/cli/bundle/phases"
	"github.com/databricks/cli/cmd/bundle/utils"
	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

func newPlanCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "plan",
		Short: "Show deployment plan",
		Long: `Show the deployment plan for the current bundle configuration.

This command builds the bundle and displays the actions which will be done on resources that would be deployed, without making any changes.
It is useful for previewing changes before running 'bundle deploy'.`,
		Args: root.NoArgs,
	}

	var force bool
	var quiet int
	var verbose bool
	var clusterId string
	var selectResources []string
	cmd.Flags().BoolVar(&force, "force", false, "Force-override Git branch validation.")
	cmd.Flags().BoolVarP(&verbose, "verbose", "v", false, "Also print the changes the plan skips, and why the plan takes each action.")
	cmd.Flags().CountVarP(&quiet, "quiet", "q", "Reduce output: -q prints one line per resource, -qq prints only the summary, -qqq prints nothing on success.")
	cmd.Flags().StringVar(&clusterId, "compute-id", "", "Override cluster in the deployment with the given compute ID.")
	cmd.Flags().StringVarP(&clusterId, "cluster-id", "c", "", "Override cluster in the deployment with the given cluster ID.")
	cmd.Flags().MarkDeprecated("compute-id", "use --cluster-id instead")
	cmd.Flags().StringSliceVar(&selectResources, "select", nil, "Plan only the specified resource (e.g. 'my_job' or 'jobs.my_job') or the resources matching a pattern (e.g. 'jobs.*' or 'etl_*'). Can be repeated or comma-separated.")

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		if verbose && quiet > 0 {
			return errors.New("--verbose and --quiet cannot be used together")
		}
		opts := utils.ProcessOptions{
			AlwaysPull:      true,
			FastValidate:    true,
			Build:           true,
			PreDeployChecks: true,
			InitFunc: func(b *bundle.Bundle) {
				b.Config.Bundle.Force = force
				b.Select = selectResources

				if cmd.Flag("compute-id").Changed {
					b.Config.Bundle.ClusterId = clusterId
				}

				if cmd.Flag("cluster-id").Changed {
					b.Config.Bundle.ClusterId = clusterId
				}
			},
		}

		b, _, err := utils.ProcessBundleRet(cmd, opts)
		if err != nil {
			return err
		}
		ctx := cmd.Context()

		if b.IsImmutableFolder() {
			bundle.ApplyContext(ctx, b, snapshot.PlanUpload(snapshot.PlanUploadOptions{Clean: true}))
			if logdiag.HasError(ctx) {
				return root.ErrAlreadyPrinted
			}
		}
		plan := phases.RunPlan(ctx, b)
		if logdiag.HasError(ctx) {
			return root.ErrAlreadyPrinted
		}

		counts := plan.CountActions()

		out := cmd.OutOrStdout()

		switch root.OutputType(cmd) {
		case flags.OutputText:
			// Each -q drops one more part: the fields (-q), the resource lines
			// (-qq), then the summary line (-qqq).
			if quiet < 2 {
				opts := plantext.Options{Detail: plantext.Fields, Width: terminalWidth(out)}
				switch {
				case quiet == 1:
					opts.Detail = plantext.Resources
				case verbose:
					opts.Detail = plantext.SkippedFields
				}
				shown, err := plantext.Render(ctx, out, plan, opts)
				if err != nil {
					return err
				}
				if shown {
					fmt.Fprintln(out)
				}
			}
			if quiet >= 3 {
				break
			}
			// Note, this string should not be changed, "bundle deployment migrate" depends on this format:
			fmt.Fprintf(out, "Plan: %d to add, %d to change, %d to delete, %d unchanged", counts.Create, counts.Change, counts.Delete, counts.Unchanged)
			if len(selectResources) > 0 {
				fmt.Fprintf(out, ", %d not selected", plan.NotSelected)
			}
			fmt.Fprintln(out)
		case flags.OutputJSON:
			buf, err := json.MarshalIndent(plan, "", "  ")
			if err != nil {
				return err
			}
			fmt.Fprintln(out, string(buf))
			if logdiag.HasError(ctx) {
				return root.ErrAlreadyPrinted
			}
			return nil
		}

		if logdiag.HasError(ctx) {
			return root.ErrAlreadyPrinted
		}

		return nil
	}

	return cmd
}

// terminalWidth returns the width of the terminal out writes to, or
// plantext.DefaultWidth when out is not a terminal, so that piped output and
// CI logs do not depend on the machine. It follows detectWidth in
// cmd/pipelines/show_render.go.
func terminalWidth(out io.Writer) int {
	f, ok := out.(*os.File)
	if !ok || !cmdio.IsOutputTTY(f) {
		return plantext.DefaultWidth
	}
	width, _, err := term.GetSize(int(f.Fd()))
	if err != nil || width <= 0 {
		return plantext.DefaultWidth
	}
	return width
}
