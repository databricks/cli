package aitools

import (
	"context"

	"github.com/databricks/cli/libs/aitools/agents"
	"github.com/databricks/cli/libs/aitools/installer"
	"github.com/databricks/cli/libs/telemetry/protos"
	"github.com/spf13/cobra"
)

// Package-level for testability. Tests override via update_test.go.
var updateSkillsFn = func(ctx context.Context, src installer.ManifestSource, installed []*agents.Agent, opts installer.UpdateOptions) (*installer.UpdateResult, error) {
	return installer.UpdateSkills(ctx, src, installed, opts)
}

var (
	updateResolveReleaseFn        = installer.ResolveInstalledRelease
	updatePluginsFn               = installer.UpdateInstalledPlugins
	updateInstallPluginForAgentFn = installer.InstallPluginForAgent
	updateRecordPluginInstallsFn  = installer.RecordPluginInstalls
	updateCleanupLegacyFn         = installer.RemoveLegacyRawSkills
	hasManagedRawSkillsForAgentFn = installer.HasManagedRawSkillsForAgent
	unrecordedPluginsFn           = installer.UnrecordedPlugins
)

func NewUpdateCmd() *cobra.Command {
	var f updateFlags

	cmd := &cobra.Command{
		Use:   "update",
		Short: "Update installed skills and plugins",
		Long: `Update installed Databricks skills and plugins to the latest release.

By default, updates all installed skills and auto-installs new skills
from the manifest. Use --no-new to skip new skills, or --check to
preview what would change without downloading.

The command exits with code 1 when every update or check it attempts fails.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runUpdate(cmd.Context(), f)
		},
	}

	cmd.Flags().BoolVar(&f.check, "check", false, "Show what would be updated without downloading")
	cmd.Flags().BoolVar(&f.force, "force", false, "Re-download even if versions match")
	cmd.Flags().BoolVar(&f.noNew, "no-new", false, "Don't auto-install new skills from manifest")
	cmd.Flags().BoolVar(&f.noPrune, "no-prune", false, "Keep skills that vanished from the manifest instead of removing them")
	cmd.Flags().StringVar(&f.skills, "skills", "", "Specific skills to update (comma-separated)")
	cmd.Flags().StringVar(&f.scope, "scope", "", "Update scope: project, global, or both")
	cmd.Flags().BoolVar(&f.project, "project", false, "Update project-scoped skills")
	cmd.Flags().BoolVar(&f.global, "global", false, "Update globally-scoped skills")
	markScopeBoolsDeprecated(cmd)
	return instrumentCommand(cmd, protos.AitoolsCommandUpdate)
}

// updateFlags are the flags of `databricks aitools update`.
type updateFlags struct {
	check, force, noNew, noPrune bool
	skills, scope                string
	project, global              bool
}

// runUpdate is the body of `databricks aitools update`.
func runUpdate(ctx context.Context, f updateFlags) error {
	globalDir, err := installer.GlobalSkillsDir(ctx)
	if err != nil {
		return err
	}
	projectDir, err := installer.ProjectSkillsDir(ctx)
	if err != nil {
		return err
	}

	projectFlag, globalFlag, err := parseScopeFlag(f.scope, f.project, f.global, true)
	if err != nil {
		return withCategory(err, protos.AitoolsErrorCategoryInvalidFlags)
	}
	// Record a scope flag before resolving, so a scope error still reports it.
	funnel := funnelFrom(ctx)
	funnel.setScope(explicitScope(projectFlag, globalFlag))

	// A check also reports the plugins installed with the agent's own CLI,
	// which no install state records, in the scopes it checks. Their version
	// is not compared with the latest release, so a line for one is not a
	// completed check.
	var external []installer.UnrecordedPlugin
	if f.check {
		external = unrecordedPluginsFn(ctx)
	}
	var externalScopes []string
	for _, p := range external {
		externalScopes = append(externalScopes, p.Scope)
	}

	scopes, err := resolveScopeForUpdate(ctx, projectFlag, globalFlag, globalDir, projectDir, externalScopes)
	if err != nil {
		return err
	}
	// The scope enum has no "both"; a run over both scopes reports none.
	if len(scopes) == 1 {
		funnel.setScope(scopes[0])
	}

	summary, err := installer.Updater{
		Scopes:   scopes,
		Skills:   installer.SplitAndTrim(f.skills),
		Check:    f.check,
		Force:    f.force,
		NoNew:    f.noNew,
		NoPrune:  f.noPrune,
		External: external,
		Deps:     updateDeps(),
	}.Run(ctx)
	// A scope with something installed fetches releases and runs agent CLIs,
	// so the run waits for the telemetry auth. Without state the run only
	// reports that nothing (or a legacy install) is there.
	if summary.FoundInstall {
		waitForTelemetryAuth(ctx)
	}
	if summary.UnknownAgentErr != nil {
		// Only records of agents this CLI does not know failed: they were
		// warned about, but the run did not fail to do what it could.
		funnel.finishWith(ctx, protos.AitoolsCommandOutcomeFailure, installer.ErrorCategory(summary.UnknownAgentErr))
	}
	return err
}

// updateDeps returns the operations of an update: those of installDeps, with
// the plugin install, plugin record, legacy cleanup, and release lookup
// through update's own seams.
func updateDeps() installer.Deps {
	deps := installDeps()
	deps.InstallPlugin = updateInstallPluginForAgentFn
	deps.RecordPlugins = updateRecordPluginInstallsFn
	deps.CleanupLegacy = updateCleanupLegacyFn
	deps.ResolveRelease = updateResolveReleaseFn
	return deps
}
