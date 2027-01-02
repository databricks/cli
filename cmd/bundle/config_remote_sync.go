package bundle

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"runtime"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/configsync"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/phases"
	"github.com/databricks/cli/bundle/statemgmt"
	"github.com/databricks/cli/cmd/bundle/utils"
	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/databricks/cli/libs/telemetry"
	"github.com/databricks/cli/libs/telemetry/protos"
	"github.com/spf13/cobra"
)

func newConfigRemoteSyncCommand() *cobra.Command {
	var save bool
	var selectIDs []string

	cmd := &cobra.Command{
		Use:   "config-remote-sync",
		Short: "[EXPERIMENTAL] Sync remote resource changes to bundle configuration",
		Long: `[EXPERIMENTAL] Compares deployed state with current remote state and generates updated configuration files.

When --save is specified, writes updated YAML files to disk.
Otherwise, outputs diff without modifying files.

IMPORTANT: This is an experimental feature and is subject to change. Windows is not yet supported.

Examples:
  # Show diff without saving
  databricks bundle config-remote-sync

  # Show diff and save to files
  databricks bundle config-remote-sync --save

  # Restrict the sync to a single resource by its type and deployed resource ID
  databricks bundle config-remote-sync --select-ids jobs:123456789 --save`,
		Hidden: true, // Used by DABs in the Workspace only
	}

	cmd.Flags().BoolVar(&save, "save", false, "Write updated config files to disk")
	cmd.Flags().StringSliceVar(&selectIDs, "select-ids", nil, "Sync only the given resources, each as <type>:<id> (e.g. jobs:123456789). Can be repeated or comma-separated.")

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		if runtime.GOOS == "windows" {
			return errors.New("config-remote-sync command is not supported on Windows")
		}

		stats := configsync.Stats{Save: save}

		// Emit telemetry on every exit path, including failures inside
		// ProcessBundleRet before PostStateFunc runs. Skip when no auth config
		// was resolved: without it the upload at the end of the command
		// lifecycle has no workspace to send to.
		defer func() {
			if cmdctx.HasConfigUsed(cmd.Context()) {
				stats.LogTelemetry(cmd.Context())
			}
		}()

		// Populated by PostStateFunc on success; rendered after the run so an
		// error raised anywhere in ProcessBundleRet takes the same output path.
		var (
			files          []configsync.FileChange
			changes        configsync.Changes
			skippedChanges []configsync.SkippedChange
		)

		var unresolvedLibraries, builtLibraries []dyn.Path
		b, _, err := utils.ProcessBundleRet(cmd, utils.ProcessOptions{
			ReadState:  true,
			AlwaysPull: true,
			InitFunc: func(b *bundle.Bundle) {
				b.SkipLocalFileValidation = true
			},
			// The sync builds the bundle itself, so a build error does not fail it.
			PostInitFunc: func(ctx context.Context, b *bundle.Bundle) error {
				var err error
				unresolvedLibraries, builtLibraries, err = buildForSync(ctx, b)
				return err
			},
			PostStateFunc: func(ctx context.Context, b *bundle.Bundle, stateDesc *statemgmt.StateDesc) error {
				stats.Engine = stateDesc.Engine
				stats.CollectStateStats(stateDesc, b.DeploymentBundle.StateDB.VersionID)

				// ProcessBundleRet has already opened the direct state for reading.
				deployBundle := &b.DeploymentBundle

				// The payload reports a policy that cannot be read (skippedChanges), so the
				// planner's warning about it would only repeat that on stderr.
				deployBundle.SkipClusterPolicyWarnings = true
				plan, err := deployBundle.CalculatePlan(ctx, b.WorkspaceClient(ctx), &b.Config, nil)
				if err != nil {
					stats.ErrorCategory = protos.BundleConfigRemoteSyncErrorCategoryDetectChangesFailed
					// Planning logs each resource's error and returns a generic one; report the first instead.
					if logdiag.HasError(ctx) {
						err = errors.New(logdiag.GetFirstErrorSummary(ctx))
					}
					return fmt.Errorf("failed to detect changes: %w", err)
				}

				detected, extractSkipped, err := configsync.ExtractChanges(ctx, b, plan)
				if err != nil {
					stats.ErrorCategory = protos.BundleConfigRemoteSyncErrorCategoryDetectChangesFailed
					return fmt.Errorf("failed to extract changes: %w", err)
				}
				configsync.DropRebuiltLibraries(b, plan, detected, builtLibraries)

				// Record the ids present in state and the ids requested: on failure
				// they are what classifies the miss.
				stats.CollectStateIDs(slices.Collect(maps.Keys(configsync.IndexDeployedResources(&deployBundle.StateDB))))

				var notInConfig []configsync.SkippedChange
				if len(selectIDs) > 0 {
					stats.CollectSelectedIDs(selectIDs)
					// Filter after planning, never before: the plan must cover every
					// resource so ${resources.*} references resolve; only the emitted
					// changes are restricted to the selected resources.
					selected, err := configsync.ResolveResourceSelectors(ctx, &deployBundle.StateDB, selectIDs)
					if err != nil {
						// Reported as skipped in JSON output, so it must not count as a load failure.
						if errors.Is(err, configsync.ErrNoMatchingSelector) {
							stats.ErrorCategory = protos.BundleConfigRemoteSyncErrorCategoryNoMatchingSelector
						}
						return err
					}
					// A selected resource planned as a delete was renamed or removed in the
					// config, so its remote changes have nowhere to be written back. It is
					// skipped until the next deploy; the other selected resources still sync.
					var inConfig []string
					for _, key := range selected {
						if plan.Plan[key].Action == deployplan.Delete {
							notInConfig = append(notInConfig, configsync.SkippedChange{ResourceKey: key, Reason: configsync.SkipReasonResourceNotInConfig})
						} else {
							inConfig = append(inConfig, key)
						}
					}
					selected = inConfig
					if len(notInConfig) > 0 {
						stats.ErrorCategory = protos.BundleConfigRemoteSyncErrorCategoryResourceNotInConfig
					}
					detected = configsync.FilterChanges(detected, selected)
					extractSkipped = slices.DeleteFunc(extractSkipped, func(skip configsync.SkippedChange) bool {
						return !slices.Contains(selected, skip.ResourceKey)
					})
				}

				// Counted after the selector filter, like the file and skip counters.
				stats.CollectChangeStats(ctx, detected)

				detected, policySkipped, err := configsync.FilterClusterPolicyValues(ctx, b, plan, deployBundle.ClusterPolicies, detected)
				if err != nil {
					stats.ErrorCategory = protos.BundleConfigRemoteSyncErrorCategoryDetectChangesFailed
					return fmt.Errorf("failed to extract changes: %w", err)
				}

				// Loaded once and shared: ResolveChanges uses it to skip changes whose
				// parent is a variable reference and to find fields a mutator cleared,
				// RestoreVariableReferences to restore refs.
				preResolved, unselected := configsync.LoadPreResolvedConfig(ctx, b)

				fieldChanges, resolveSkipped, skipped, err := configsync.ResolveChanges(ctx, b, detected, preResolved, unresolvedLibraries)
				if err != nil {
					stats.ErrorCategory = protos.BundleConfigRemoteSyncErrorCategoryResolveFailed
					return fmt.Errorf("failed to resolve field changes: %w", err)
				}
				stats.SkippedChangesCount = int64(skipped)
				stats.CollectSkippedResources(policySkipped)

				if err := configsync.RestoreVariableReferences(ctx, b, fieldChanges, preResolved, unselected, &stats.Restore); err != nil {
					log.Warnf(ctx, "variable restoration skipped: %v", err)
				}

				applied, err := configsync.ApplyChangesToYAML(ctx, b, fieldChanges)
				if err != nil {
					stats.ErrorCategory = protos.BundleConfigRemoteSyncErrorCategoryYamlApplyFailed
					return fmt.Errorf("failed to generate YAML files: %w", err)
				}
				stats.FilesChangedCount = int64(len(applied))

				if save {
					if err := configsync.SaveFiles(ctx, b, applied); err != nil {
						stats.ErrorCategory = protos.BundleConfigRemoteSyncErrorCategorySaveFailed
						return fmt.Errorf("failed to save files: %w", err)
					}
					stats.FilesWrittenCount = int64(len(applied))
				}

				files = applied
				changes = detected
				skippedChanges = slices.Concat(notInConfig, policySkipped, extractSkipped, resolveSkipped)
				return nil
			},
		})
		if b != nil {
			stats.InGitRepo = b.InGitRepo
		}
		target := cmp.Or(cmd.Flag("target").Value.String(), cmd.Flag("environment").Value.String())
		cmd.SetContext(configsync.WithProfileAuth(cmd.Context(), b, cmd.Flag("profile").Value.String(), target))

		// The diagnostics are already on stderr; record the first one instead of the sentinel.
		if errors.Is(err, root.ErrAlreadyPrinted) {
			summary := logdiag.GetFirstErrorSummary(cmd.Context())
			stats.ErrorMessage = telemetry.ScrubErrorMessage(summary, bundle.SelectedFileName(cmd.Context(), b))
			// The caller selected resources deployed to a target the config no longer has:
			// it was renamed or removed since the last deploy, so like a removed resource
			// there is nothing to sync into until the next deploy. The state is read only
			// once the target loads, so a mistyped or never-deployed target is reported as
			// skipped too; a malformed selector still fails.
			if len(selectIDs) > 0 && configsync.ValidateResourceSelectors(selectIDs) == nil && logdiag.GetFirstErrorID(cmd.Context()) == diag.NoSuchTarget {
				stats.ErrorCategory = protos.BundleConfigRemoteSyncErrorCategoryTargetNotInConfig
				err = &printedError{summary: summary}
			}
		}

		if err != nil && stats.ErrorMessage == "" {
			// WriteResult records it too, but without the bundle to redact the selected file's name.
			stats.ErrorMessage = telemetry.ScrubErrorMessage(err.Error(), bundle.SelectedFileName(cmd.Context(), b))
		}
		return configsync.WriteResult(cmd.OutOrStdout(), root.OutputType(cmd) == flags.OutputJSON, &stats, files, changes, skippedChanges, err)
	}

	return cmd
}

// printedError reports a diagnostic already printed to stderr: JSON output carries its
// summary instead of the sentinel, and the root command still does not print it again.
type printedError struct{ summary string }

func (e *printedError) Error() string { return e.summary }

func (e *printedError) Unwrap() error { return root.ErrAlreadyPrinted }

// buildForSync runs the build, which points local libraries such as ./dist/*.whl at their
// deployed paths, the ones the plan compares with the remote. A sync often runs where an
// artifact's build tool or prebuilt files are missing, so a failed build is logged as
// warnings and undone, and the library fields left with a local path are returned as
// unresolved for ResolveChanges to skip. After a successful build they are returned as
// built, for DropRebuiltLibraries.
func buildForSync(ctx context.Context, b *bundle.Bundle) (unresolved, built []dyn.Path, err error) {
	buildCtx := logdiag.IsolatedContext(ctx)
	logdiag.SetCollect(buildCtx, true)
	before := b.Config.Value()
	local := configsync.LocalLibraryFields(b)
	phases.Build(buildCtx, b)
	diags := logdiag.FlushCollected(buildCtx)

	// Two bundles keep failing with the build's own errors: the wheel wrapper rewrites wheel
	// tasks only in a successful build, so the plan would write the deployed wrapper
	// notebook over the wheel task, and a ${artifacts.*} reference in a resource is
	// resolved only by the build, so the plan cannot be computed without it.
	failed := diags.HasError()
	fatal := failed && (b.Config.Experimental != nil && config.IsExplicitlyEnabled(b.Config.Experimental.PythonWheelWrapper) ||
		refersToArtifacts(before))
	for _, d := range diags {
		if !fatal && d.Severity == diag.Error {
			d.Severity = diag.Warning
		}
		logdiag.LogDiag(ctx, d)
	}
	if !failed {
		return nil, local, nil
	}
	if fatal {
		return nil, nil, root.ErrAlreadyPrinted
	}

	err = b.Config.Mutate(func(dyn.Value) (dyn.Value, error) {
		return before, nil
	})
	if err != nil {
		return nil, nil, err
	}
	return local, nil, nil
}

func refersToArtifacts(v dyn.Value) bool {
	found := false
	_ = dyn.WalkReadOnly(v.Get("resources"), func(_ dyn.Path, v dyn.Value) error {
		s, ok := v.AsString()
		found = found || ok && strings.Contains(s, "${artifacts.")
		return nil
	})
	return found
}
