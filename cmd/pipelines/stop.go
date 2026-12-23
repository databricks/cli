package pipelines

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/databricks/cli/bundle"

	"github.com/databricks/cli/bundle/resources"
	"github.com/databricks/cli/bundle/run"
	"github.com/databricks/cli/cmd/bundle/utils"
	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/exitcode"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/spf13/cobra"
)

// resolveStopArgument resolves the pipeline key to stop
// If there is only one pipeline in the project, KEY is optional and the pipeline will be auto-selected.
// Otherwise, the user will be prompted to select a runnable resource.
func resolveStopArgument(ctx context.Context, b *bundle.Bundle, args []string) (string, error) {
	if len(args) == 1 {
		return args[0], nil
	}

	if key := autoSelectSinglePipeline(b); key != "" {
		return key, nil
	}

	if cmdio.IsPromptSupported(ctx) {
		return promptResource(ctx, b, run.IsRunnable)
	}

	return "", exitcode.AsUsage(errors.New("expected a KEY of the pipeline to stop"))
}

type StopCommandOpts struct {
	// SkipInitContext skips logdiag.InitContext, and can be used if it's already initialized
	// since stop command is reused
	SkipInitContext bool
}

func StopCommand(opts StopCommandOpts) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "stop [KEY]",
		Short: "Stop a pipeline",
		Long: `Stop the pipeline if it's running, identified by KEY.
KEY is the unique name of the pipeline to stop, as defined in its YAML file.
If there is only one pipeline in the project, KEY is optional and the pipeline will be auto-selected.`,
		Args: root.MaximumNArgs(1),
	}

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		var key string
		b, err := utils.ProcessBundle(cmd, utils.ProcessOptions{
			ErrorOnEmptyState: true,
			EmptyStateFunc: func(ctx context.Context, b *bundle.Bundle) error {
				_, err := resources.Lookup(b, key, run.IsRunnable)
				return err
			},
			SkipInitContext: opts.SkipInitContext,
			PostInitFunc: func(ctx context.Context, b *bundle.Bundle) error {
				var err error
				key, err = resolveStopArgument(ctx, b, args)
				return err
			},
		})
		if err != nil {
			return err
		}
		ctx := cmd.Context()

		runner, err := keyToRunner(b, key)
		if err != nil {
			return err
		}

		cmdio.LogString(ctx, fmt.Sprintf("Stopping %s...", key))
		err = runner.Cancel(ctx)
		if err != nil {
			return err
		}

		cmdio.LogString(ctx, key+" has been stopped.")
		return nil
	}

	// TODO: This autocomplete functionality was copied from cmd/bundle/run.go and is not working properly.
	cmd.ValidArgsFunction = func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		b := root.MustConfigureBundle(cmd)
		if logdiag.HasError(cmd.Context()) {
			return nil, cobra.ShellCompDirectiveError
		}

		// No completion in the context of a bundle.
		// Source and destination paths are taken from bundle configuration.
		if b == nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}

		if len(args) == 0 {
			completions := resources.Completions(b, run.IsRunnable)
			return slices.Collect(maps.Keys(completions)), cobra.ShellCompDirectiveNoFileComp
		} else {
			// If we know the resource to stop, we can complete additional positional arguments.
			runner, err := keyToRunner(b, args[0])
			if err != nil {
				return nil, cobra.ShellCompDirectiveError
			}
			return runner.CompleteArgs(args[1:], toComplete)
		}
	}

	return cmd
}
