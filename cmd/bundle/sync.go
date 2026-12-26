package bundle

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/deploy/files"
	"github.com/databricks/cli/bundle/statemgmt"
	"github.com/databricks/cli/cmd/bundle/utils"
	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/databricks/cli/libs/sync"
	"github.com/spf13/cobra"
)

type syncFlags struct {
	interval time.Duration
	full     bool
	watch    bool
	dryRun   bool
}

// syncOptionsFromBundle returns the options to sync the bundle, writing
// progress in the output format to stdout.
func (f *syncFlags) syncOptionsFromBundle(ctx context.Context, output flags.Output, stdout io.Writer, b *bundle.Bundle) (*sync.SyncOptions, error) {
	opts, err := files.GetSyncOptions(ctx, b)
	if err != nil {
		return nil, fmt.Errorf("cannot get sync options: %w", err)
	}

	var outputFunc func(context.Context, <-chan sync.Event, io.Writer)
	switch output {
	case flags.OutputText:
		outputFunc = sync.TextOutput
	case flags.OutputJSON:
		outputFunc = sync.JsonOutput
	}
	if outputFunc != nil {
		opts.OutputHandler = func(ctx context.Context, c <-chan sync.Event) {
			outputFunc(ctx, c, stdout)
		}
	}

	opts.Full = f.full
	opts.PollInterval = f.interval
	opts.DryRun = f.dryRun
	return opts, nil
}

func newSyncCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "sync [flags]",
		Short: "Synchronize bundle tree to the workspace",
		Long: `Synchronize bundle files to Databricks workspace for development.

Use sync during development to upload local changes without full deployment:
  databricks bundle sync              # One-time sync of all files
  databricks bundle sync --watch      # Continuously watch and sync changes
  databricks bundle sync --full       # Force full sync (vs incremental)
  databricks bundle sync --dry-run    # Preview what would be synced

Sync is faster than deploy for rapid development but doesn't update job/pipeline definitions.
Use 'databricks bundle deploy' for full resource deployment.`,
		Args: root.NoArgs,
	}

	var f syncFlags
	cmd.Flags().DurationVar(&f.interval, "interval", 1*time.Second, "file system polling interval (for --watch)")
	cmd.Flags().BoolVar(&f.full, "full", false, "perform full synchronization (default is incremental)")
	cmd.Flags().BoolVar(&f.watch, "watch", false, "watch local file system for changes")
	cmd.Flags().BoolVar(&f.dryRun, "dry-run", false, "simulate sync execution without making actual changes")

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		b, err := utils.ProcessBundle(cmd, utils.ProcessOptions{})
		if err != nil {
			return err
		}
		ctx := cmd.Context()

		// Sync reads no state, so check here that the root it writes to is the deployed one.
		statemgmt.CheckLegacyStatePath(ctx, b, nil)
		if logdiag.HasError(ctx) {
			return root.ErrAlreadyPrinted
		}

		opts, err := f.syncOptionsFromBundle(ctx, root.OutputType(cmd), cmd.OutOrStdout(), b)
		if err != nil {
			return err
		}

		s, err := sync.New(ctx, *opts)
		if err != nil {
			return err
		}
		defer s.Close()

		log.Infof(ctx, "Remote file sync location: %v", opts.RemotePath)

		if opts.DryRun {
			log.Warnf(ctx, "Running in dry-run mode. No actual changes will be made.")
		}

		if f.watch {
			return s.RunContinuous(ctx)
		}

		_, err = s.RunOnce(ctx)
		return err
	}

	return cmd
}
