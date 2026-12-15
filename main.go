package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/databricks/cli/cmd"
	"github.com/databricks/cli/cmd/aitools"
	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/aitools/installer"
	"github.com/databricks/cli/libs/process"
	"github.com/spf13/cobra"

	// Registers a disk-cached HostMetadataResolver factory on the SDK so every
	// *config.Config the CLI constructs reuses the cached /.well-known lookup.
	_ "github.com/databricks/cli/libs/hostmetadata"
)

func main() {
	// Configure DATABRICKS_CLI_PATH only if our caller intends to use this specific version of this binary.
	// Otherwise, if it is equal to its basename, processes can find it in $PATH.
	// This runs in main rather than in a package init so that importing CLI
	// packages (e.g. from test binaries or generators) does not mutate the
	// process environment.
	arg0 := os.Args[0]
	if arg0 != filepath.Base(arg0) {
		os.Setenv("DATABRICKS_CLI_PATH", arg0)
	}

	// Wire the post-command auto-updater (which only main.go may construct, so
	// in-process tests never run it) and the `auth login` question (so cmd/auth
	// does not import cmd/aitools) as TreeOptions here.
	ctx := context.Background()
	err := cmd.New(ctx,
		root.WithAfterCommand(func(ctx context.Context, c *cobra.Command) os.Signal {
			if aitools.IsAutoUpdateExempt(c) {
				return nil
			}
			// Ctrl+C, a request to terminate or the terminal closing stops the
			// run where it is, and the root command then ends the CLI by the
			// signal, once it uploaded the telemetry. Non-signal failures are
			// logged at debug level and reported to telemetry by Run.
			sigCtx, stop := process.NotifyInterrupt(ctx, process.InterruptSignals()...)
			_ = installer.AutoUpdater{}.Run(sigCtx)
			return stop()
		}),
		root.WithAfterLogin(aitools.AskAtLogin),
	).Execute(ctx, os.Args[1:])
	if exit, ok := errors.AsType[*root.SignalExit](err); ok {
		process.Raise(exit.Signal)
		return
	}
	if err != nil {
		os.Exit(root.ExitStatus(err))
	}
}
