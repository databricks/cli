package sdkgo

import (
	"context"

	"github.com/spf13/cobra"
)

// NewCommand returns the command of group that legacy or modular builds, as
// DATABRICKS_CLI_GO_SDK selects the SDK of group (see selectModular). A command is built
// before its flags are parsed, when --debug doesn't log yet, so the command logs the
// selection once it runs. An invalid value builds the legacy command, which fails with
// selectModular's error before it sends a request. Both build one runnable command
// without subcommands, such as a generated method's, whose own hooks they set: NewCommand
// wraps its PreRunE and, for a modular command, its RunE (to render sdk-go API and
// transport errors as the CLI prints classic ones), which hooks set later would replace.
func NewCommand(
	ctx context.Context,
	group string,
	legacy, modular func() *cobra.Command,
) *cobra.Command {
	return newCommand(ctx, group, modularByDefault, legacy, modular)
}

func newCommand(
	ctx context.Context,
	group string,
	defaults map[string]bool,
	legacy, modular func() *cobra.Command,
) *cobra.Command {
	isModular, selectErr := selectModular(ctx, group, defaults)
	build := legacy
	if selectErr == nil && isModular {
		build = modular
	}
	cmd := build()

	// cobra runs PreRun only when PreRunE is unset, so the hook below runs either.
	preRunE, preRun := cmd.PreRunE, cmd.PreRun
	cmd.PreRun = nil
	cmd.PreRunE = func(cmd *cobra.Command, args []string) error {
		if selectErr != nil {
			return selectErr
		}
		logSelection(cmd.Context(), group, isModular)
		if preRunE != nil {
			return preRunE(cmd, args)
		}
		if preRun != nil {
			preRun(cmd, args)
		}
		return nil
	}
	if selectErr == nil && isModular && cmd.RunE != nil {
		runE := cmd.RunE
		cmd.RunE = func(cmd *cobra.Command, args []string) error {
			cmd.SetContext(withDecodeErrorSlot(cmd.Context()))
			return formatCommandError(cmd.Context(), runE(cmd, args))
		}
	}
	return cmd
}
