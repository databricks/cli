package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/databricks/cli/cmd"
	"github.com/databricks/cli/cmd/aitools"
	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/aitools/agents"
	"github.com/databricks/cli/libs/aitools/autoinstall"
	"github.com/databricks/cli/libs/aitools/autoupdate"
	"github.com/databricks/cli/libs/process"
	"github.com/databricks/cli/libs/versioncheck"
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

	updater := autoupdate.New(aitools.NewOnboarding(), autoupdate.Options{})
	// `auth login` and the pre-run agent hint cannot import cmd/aitools or
	// autoupdate, so their transitional hooks stay wired here until follow-up
	// PRs remove them.
	autoinstall.InstallsFor = func(c *cobra.Command, agentName string) bool {
		return updater.InstallsFor(c.Context(), isAutoUpdateExempt(c), agentName)
	}
	autoinstall.AskAtLogin = func(c *cobra.Command, profile string) {
		if ctx, a := updater.AskAtLogin(c.Context(), isAutoUpdateExempt(c), profile); a.Asked {
			c.SetContext(ctx)
		}
	}

	ctx := context.Background()
	err := cmd.New(ctx,
		root.WithAfterCommand(func(ctx context.Context, c *cobra.Command) os.Signal {
			if isAutoUpdateExempt(c) {
				return nil
			}
			if sig := autoupdate.LoginInterrupt(ctx); sig != nil {
				return sig
			}
			sigCtx, stop := process.NotifyInterrupt(ctx, process.InterruptSignals()...)
			_ = updater.Run(sigCtx)
			return stop()
		}),
	).Execute(ctx, os.Args[1:])
	if exit, ok := errors.AsType[*root.SignalExit](err); ok {
		process.Raise(exit.Signal)
		return
	}
	if err != nil {
		os.Exit(root.ExitStatus(err))
	}
}

// isAutoUpdateExempt reports whether cmd never triggers automatic updates:
// version, help, shell completion, credential helpers, and the aitools subtree.
func isAutoUpdateExempt(c *cobra.Command) bool {
	if versioncheck.IsExemptCommand(c) || agents.IsCredentialHelperCommand(c) {
		return true
	}
	for cur := c; cur != nil; cur = cur.Parent() {
		if cur.Name() == "aitools" {
			return true
		}
	}
	return false
}
