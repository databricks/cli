package aitools

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"

	"github.com/databricks/cli/libs/aitools/agents"
	"github.com/databricks/cli/libs/aitools/installer"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/skills"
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

type pluginMigrationCandidate struct {
	agent       *agents.Agent
	nativeScope string
}

type pluginMigrationResult struct {
	agent  *agents.Agent
	record installer.PluginRecord
}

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

	summary, err := runUpdater(ctx, updater{
		scopes:   scopes,
		skills:   installer.SplitAndTrim(f.skills),
		check:    f.check,
		force:    f.force,
		noNew:    f.noNew,
		noPrune:  f.noPrune,
		external: external,
		src:      &installer.GitHubManifestSource{},
		deps:     updateDeps(),
	})
	// A scope with something installed fetches releases and runs agent CLIs,
	// so the run waits for the telemetry auth. Without state the run only
	// reports that nothing (or a legacy install) is there.
	if summary.foundInstall {
		waitForTelemetryAuth(ctx)
	}
	if summary.unknownAgentErr != nil {
		// Only records of agents this CLI does not know failed: they were
		// warned about, but the run did not fail to do what it could.
		funnel.finishWith(ctx, protos.AitoolsCommandOutcomeFailure, installer.ClassifyInstallError(summary.unknownAgentErr))
	}
	return err
}

// updateDeps returns the operations of an update: those of installDeps, with
// the plugin installs of a migration through the seams of update.
func updateDeps() installer.Deps {
	deps := installDeps()
	deps.InstallPlugin = updateInstallPluginForAgentFn
	deps.RecordPlugins = updateRecordPluginInstallsFn
	deps.CleanupLegacy = updateCleanupLegacyFn
	return deps
}

// updater updates the Databricks AI tools of scopes: the plugins through
// their agent's CLI, then the skill files.
type updater struct {
	scopes                       []string
	skills                       []string
	check, force, noNew, noPrune bool
	// skillsOnly updates only the skill files of the agents without the
	// plugin: it resolves no release, runs no agent CLI, and leaves the files
	// of the plugin agents alone.
	skillsOnly bool
	// keepModified and noDowngrade are those of installer.UpdateOptions.
	keepModified, noDowngrade bool
	// external are the plugins installed with the agent's own CLI, which a
	// check reports.
	external []installer.UnrecordedPlugin
	src      installer.ManifestSource
	deps     installer.Deps
}

// updateSummary is what an update did.
type updateSummary struct {
	// foundInstall is set when a scope had install state.
	foundInstall bool
	// unknownAgentErr is the first failure of a run whose only failures were
	// plugin records of agents this CLI does not know: the run did not fail.
	unknownAgentErr error
}

// runUpdater runs u. A global update that writes holds the run lock, and fails
// at once with installer.ErrRunLocked while another process holds it. A failed
// or skipped plugin update, or a check whose manifest could not be fetched, is
// only a warning, unless every attempt failed and nothing else ran.
func runUpdater(ctx context.Context, u updater) (updateSummary, error) {
	ctx = skills.WithLatestReleaseMemo(ctx)
	var sum updateSummary
	globalDir, err := installer.GlobalSkillsDir(ctx)
	if err != nil {
		return sum, err
	}
	projectDir, err := installer.ProjectSkillsDir(ctx)
	if err != nil {
		return sum, err
	}
	installed := agents.DetectInstalled(ctx)

	// A plugin record for an agent this CLI does not know is not an attempt:
	// no command can act on it. firstErr is the first failure of any kind;
	// firstAttemptErr the first one of an attempt.
	var firstErr, firstAttemptErr error
	updatedAnything := false

	for _, scope := range u.scopes {
		if len(u.scopes) > 1 {
			cmdio.LogString(ctx, fmt.Sprintf("Updating %s skills...", scope))
		}

		dir := globalDir
		if scope == installer.ScopeProject {
			dir = projectDir
		} else if !u.check {
			// Never update while an automatic run installs or updates the same
			// tools. A check writes nothing, so it does not wait for one.
			unlock, err := installer.LockRun(ctx)
			if err != nil {
				return sum, err
			}
			defer unlock()
		}
		state, err := installer.LoadState(dir)
		if err != nil {
			return sum, err
		}
		sum.foundInstall = sum.foundInstall || state != nil

		// The plugins installed outside aitools in this scope.
		scopeExternal := slices.DeleteFunc(slices.Clone(u.external), func(p installer.UnrecordedPlugin) bool {
			return p.Scope != scope
		})
		var migrationCandidates []pluginMigrationCandidate
		if !u.skillsOnly {
			// The plugin version recorded on update tracks the skills release,
			// resolved against this scope's release as the skills update
			// resolves it. When the latest release cannot be resolved, the
			// plugins still update from the agent's marketplace and keep the
			// version their records hold. refErr is set only when no release
			// can be named at all; plugin updates are then skipped and the
			// skills are still reconciled.
			rel, refErr := u.deps.ResolveRelease(ctx, scope)
			ref := rel.Ref
			if rel.LookupErr != nil {
				log.Debugf(ctx, "Keeping the recorded plugin versions: %v", rel.LookupErr)
				ref = ""
			}

			if u.check && refErr == nil && state != nil && len(state.Plugins) > 0 {
				printPluginCheckResults(ctx, scope, state, installer.DisplaySkillsVersion(ref))
				updatedAnything = true
			}
			printUnrecordedPluginCheckResults(ctx, scopeExternal)

			migrationCandidates, err = pluginMigrationCandidatesForScope(ctx, u.deps, scope, state)
			if err != nil {
				return sum, err
			}
			if u.check {
				printPluginMigrationCheckResults(ctx, migrationCandidates)
			}

			// Without a ref the recorded plugins are skipped (with --check,
			// not checked).
			if refErr != nil && state != nil && hasKnownPluginRecord(state) {
				firstAttemptErr = cmp.Or(firstAttemptErr, refErr)
				firstErr = cmp.Or(firstErr, refErr)
			}

			// Update plugin agents through their own CLI (check mode skips this).
			if !u.check && refErr == nil {
				pluginUpdates, err := u.deps.UpdatePlugins(ctx, scope, ref)
				if err != nil {
					return sum, err
				}
				for _, pu := range pluginUpdates {
					if pu.Err != nil {
						if !errors.Is(pu.Err, installer.ErrUnknownAgent) {
							firstAttemptErr = cmp.Or(firstAttemptErr, pu.Err)
						}
						firstErr = cmp.Or(firstErr, pu.Err)
						continue
					}
					updatedAnything = true
					cmdio.LogString(ctx, fmt.Sprintf("  %s  databricks plugin %s", pu.Agent, installer.VersionToken(pu.Version)))
				}

				migrated, err := migrateLegacyRawSkillsToPlugins(ctx, u.deps, scope, ref, migrationCandidates)
				if err != nil {
					return sum, err
				}
				if migrated {
					updatedAnything = true
					state, err = installer.LoadState(dir)
					if err != nil {
						return sum, err
					}
				}
			}
		}

		// Without install state the reconcile below only reports that
		// nothing, or in the global scope a legacy install, is there. A
		// project scope whose check reported a plugin installed outside
		// aitools has nothing more to report: it has no legacy install.
		if state == nil && scope == installer.ScopeProject && len(scopeExternal) > 0 {
			continue
		}

		// Reconcile file skills for non-plugin agents. Skip entirely for a
		// pure-plugin install (no file skills to maintain); keep calling for
		// no-state installs so the "no skills or plugins installed" guidance still fires.
		if state == nil || len(state.Skills) > 0 {
			opts := installer.UpdateOptions{
				Check:        u.check,
				Force:        u.force,
				NoNew:        u.noNew,
				NoPrune:      u.noPrune,
				Scope:        scope,
				Skills:       u.skills,
				KeepModified: u.keepModified,
				NoDowngrade:  u.noDowngrade,
			}

			targetAgents := installed
			if scope == installer.ScopeProject {
				cwd, err := os.Getwd()
				if err != nil {
					return sum, err
				}
				targetAgents = projectUpdateAgents(installed, cwd, dir, state)
			}

			fileAgents, manifestPlugins := installer.ExcludePluginAgents(ctx, scope, targetAgents, state)
			// A first install gives no skill files to an agent that has the
			// plugin, and records no plugin for it (see installer.PlanGlobal),
			// so an update leaves such an agent out too, unless the agent
			// already has skill files of ours.
			fileAgents, keptPlugins, err := installer.ExcludeUnrecordedPluginAgents(ctx, scope, fileAgents, state, installer.PluginProbe{
				PluginInstalled:     u.deps.PluginInstalled,
				HasManagedRawSkills: u.deps.HasManagedRawSkills,
			})
			if err != nil {
				return sum, err
			}
			// Raw skills an earlier install gave an agent that now has the
			// plugin would show every skill twice, so remove them as
			// install does when it keeps the plugin.
			if !u.check && !u.skillsOnly {
				for _, a := range manifestPlugins {
					if err := u.deps.CleanupLegacy(ctx, a, scope); err != nil {
						log.Debugf(ctx, "Legacy skill cleanup for %s failed: %v", a.DisplayName, err)
					}
				}
			}
			// The plugin agents left no agent that can take file skills in
			// this scope, so there is nothing to reconcile. Without this, a
			// project whose only project-capable agent has the plugin would
			// fail the update with "no agents support project-scoped skills".
			// Without install state the reconcile still runs, for the
			// "no skills or plugins installed" and legacy-install guidance.
			if state != nil && len(manifestPlugins)+len(keptPlugins) > 0 && !slices.ContainsFunc(fileAgents, func(a *agents.Agent) bool {
				return scope != installer.ScopeProject || a.SupportsProjectSkills
			}) {
				continue
			}

			result, err := u.deps.UpdateSkills(ctx, u.src, fileAgents, opts)
			// A check that reported a plugin installed outside aitools in
			// this scope has something installed to report.
			if len(scopeExternal) > 0 && errors.Is(err, installer.ErrNothingInstalled) {
				continue
			}
			if err != nil {
				return sum, err
			}
			if result != nil && result.CheckErr != nil {
				firstAttemptErr = cmp.Or(firstAttemptErr, result.CheckErr)
				firstErr = cmp.Or(firstErr, result.CheckErr)
			} else {
				updatedAnything = true
			}
			// A check that could not fetch the manifest has nothing to report.
			if result != nil && result.CheckErr == nil && (u.check || len(result.Updated) > 0 || len(result.Added) > 0 || len(result.Removed) > 0 || len(result.SkippedHandPlaced) > 0) {
				text := installer.FormatUpdateResult(result, u.check)
				if text != "No changes." || len(migrationCandidates) == 0 {
					cmdio.LogString(ctx, text)
				}
			}
		}
	}
	if firstErr != nil && !updatedAnything {
		if firstAttemptErr == nil {
			sum.unknownAgentErr = firstErr
			return sum, nil
		}
		if u.check {
			return sum, fmt.Errorf("nothing was checked: %w", firstAttemptErr)
		}
		return sum, fmt.Errorf("nothing was updated: %w", firstAttemptErr)
	}
	return sum, nil
}

func pluginMigrationCandidatesForScope(ctx context.Context, deps installer.Deps, scope string, state *installer.InstallState) ([]pluginMigrationCandidate, error) {
	var candidates []pluginMigrationCandidate
	for _, agent := range agents.Registry {
		if agent.Plugin == nil {
			continue
		}
		if state != nil {
			if _, alreadyPlugin := state.Plugins[agent.Name]; alreadyPlugin {
				continue
			}
			// The user chose raw skills over the plugin (install --skills-only).
			if slices.Contains(state.SkillsOnlyAgents, agent.Name) {
				continue
			}
		}
		nativeScope, ok, _ := installer.MapAgentScope(agent, scope)
		if !ok {
			continue
		}
		// Match install's behavior: an agent whose CLI is not on PATH keeps its
		// raw skills, which update refreshes, until the CLI is there to install
		// the plugin with. An agent with the CLI attempts migration and reports
		// a skip if it fails, rather than silently staying on raw skills forever.
		if !agent.HasBinary(ctx) {
			continue
		}
		hasRawSkills, err := deps.HasManagedRawSkills(ctx, agent, scope)
		if err != nil {
			return nil, err
		}
		if !hasRawSkills {
			continue
		}
		candidates = append(candidates, pluginMigrationCandidate{agent: agent, nativeScope: nativeScope})
	}
	return candidates, nil
}

func printPluginMigrationCheckResults(ctx context.Context, candidates []pluginMigrationCandidate) {
	for _, candidate := range candidates {
		cmdio.LogString(ctx, fmt.Sprintf("  %s  would migrate raw skills to databricks plugin", candidate.agent.DisplayName))
	}
}

func migrateLegacyRawSkillsToPlugins(ctx context.Context, deps installer.Deps, scope, ref string, candidates []pluginMigrationCandidate) (bool, error) {
	if len(candidates) == 0 {
		return false, nil
	}

	records := map[string]installer.PluginRecord{}
	migrated := make([]pluginMigrationResult, 0, len(candidates))
	for _, candidate := range candidates {
		agent := candidate.agent
		cmdio.LogString(ctx, fmt.Sprintf("Installing databricks plugin for %s...", agent.DisplayName))
		rec, err := deps.InstallPlugin(ctx, agent, candidate.nativeScope, ref)
		if err != nil {
			cmdio.LogString(ctx, cmdio.Yellow(ctx, fmt.Sprintf("Skipped %s: %v", agent.DisplayName, err)))
			continue
		}
		records[agent.Name] = rec
		migrated = append(migrated, pluginMigrationResult{agent: agent, record: rec})
	}
	if len(records) == 0 {
		return false, nil
	}
	if err := deps.RecordPlugins(ctx, scope, records, ref); err != nil {
		return false, err
	}
	for _, result := range migrated {
		if err := deps.CleanupLegacy(ctx, result.agent, scope); err != nil {
			log.Debugf(ctx, "Legacy skill cleanup for %s failed: %v", result.agent.DisplayName, err)
		}
		cmdio.LogString(ctx, fmt.Sprintf("  %s  databricks plugin %s", result.agent.DisplayName, installer.VersionToken(result.record.Version)))
	}
	return true, nil
}

// printUnrecordedPluginCheckResults prints one check line per plugin installed
// with the agent's own CLI, which no install state records.
func printUnrecordedPluginCheckResults(ctx context.Context, plugins []installer.UnrecordedPlugin) {
	for _, p := range plugins {
		cmdio.LogString(ctx, fmt.Sprintf("  %s  databricks plugin %s (installed outside aitools)", p.Agent.DisplayName, installer.VersionToken(p.Version)))
	}
}

// printPluginCheckResults prints each recorded plugin's version and how it
// compares with the latest skills release. For an agent with a manifest
// reader, the version is the one the agent's own manifest records for scope
// (see manifestPluginVersion). A shared marketplace we do not own decides which
// version the agent installs, and 'aitools update' cannot get past it, so a
// version other than latest from it is not reported as an update.
func printPluginCheckResults(ctx context.Context, scope string, state *installer.InstallState, latest string) {
	for _, name := range slices.Sorted(maps.Keys(state.Plugins)) {
		rec := state.Plugins[name]
		if a := agents.ByName(name); a != nil && a.HasPluginManifestReader() {
			cmdio.LogString(ctx, fmt.Sprintf("  %s  databricks plugin %s", a.DisplayName, manifestPluginCheckResult(ctx, a, scope, rec, latest)))
			continue
		}
		cmdio.LogString(ctx, fmt.Sprintf("  %s  databricks plugin %s (%s)", agentDisplayName(name), installer.VersionToken(rec.Version), pluginUpdateStatus(rec.Version, latest)))
	}
}

// pluginUpdateStatus is how a plugin version compares with the latest skills
// release, for a marketplace that 'aitools update' can move to it.
func pluginUpdateStatus(version, latest string) string {
	switch {
	case version == "":
		return "update may be available"
	case latest == "":
		return "latest release unknown"
	case version != latest:
		return "update available"
	}
	return "up to date"
}

// manifestPluginCheckResult is the check result for a plugin of an agent with a
// manifest reader: the version the agent's manifest records and its status
// against the latest skills release. The status says the marketplace decides
// the version only for the agent's shared marketplace (see
// agents.PluginSpec.Shared), which 'aitools update' cannot move; a record from
// our own marketplace gets the status of any other plugin.
func manifestPluginCheckResult(ctx context.Context, a *agents.Agent, scope string, rec installer.PluginRecord, latest string) string {
	version, found, err := manifestPluginVersion(ctx, a, scope, rec)
	switch {
	case err != nil:
		log.Debugf(ctx, "could not read the %s plugin manifest: %v", a.DisplayName, err)
		version = ""
	case !found:
		return notInAgentText(a)
	}
	marketplace := installer.RecordedMarketplace(a, rec)
	if !a.Plugin.Shared || marketplace != a.Plugin.Marketplace {
		return fmt.Sprintf("%s (%s)", installer.VersionToken(version), pluginUpdateStatus(version, latest))
	}
	var status string
	switch {
	case latest == "":
		status = "latest release unknown"
	case version != "" && version == latest:
		status = "up to date"
	default:
		status = fmt.Sprintf("latest skills release %s; the %s marketplace decides which version %s installs", installer.VersionToken(latest), marketplace, a.DisplayName)
	}
	return fmt.Sprintf("%s (%s)", installer.VersionToken(version), status)
}

// projectUpdateAgents returns the agents a project-scope update reconciles skill
// files for: the agents detected on the machine and the agents that have
// databricks skills in the project. A default project install skips a plugin
// agent whose plugin is user-only (Codex), so its project skill files come only
// from an explicit --skills-only install. Such an agent is kept only when that
// install recorded it in state.SkillsOnlyAgents or its project skills dir holds
// skills the CLI wrote from baseDir; otherwise update would add skill files no
// install gave it, next to a user-level plugin that already serves every skill.
// Codex's .agents/skills is shared with other tools, so a databricks skill there
// is not proof on its own. Agents without project skills (Copilot) stay in the
// list, so UpdateSkills names them when it skips them.
func projectUpdateAgents(installed []*agents.Agent, cwd, baseDir string, state *installer.InstallState) []*agents.Agent {
	return slices.DeleteFunc(mergeAgents(installed, agents.DetectProjectInstalled(cwd)), func(a *agents.Agent) bool {
		if a.Plugin == nil || a.SupportsProjectPlugin || !a.SupportsProjectSkills {
			return false
		}
		if state != nil && slices.Contains(state.SkillsOnlyAgents, a.Name) {
			return false
		}
		return !installer.HasOwnSkillsIn(a.ProjectSkillsDir(cwd), baseDir, state)
	})
}

// mergeAgents concatenates two agent lists, skipping duplicate names.
func mergeAgents(installed, project []*agents.Agent) []*agents.Agent {
	seen := make(map[string]bool, len(installed))
	merged := make([]*agents.Agent, 0, len(installed)+len(project))
	for _, a := range installed {
		seen[a.Name] = true
		merged = append(merged, a)
	}
	for _, a := range project {
		if !seen[a.Name] {
			merged = append(merged, a)
		}
	}
	return merged
}

// hasKnownPluginRecord reports whether state records a plugin for an agent this
// CLI knows, so that skipping the recorded plugins is a failed attempt.
func hasKnownPluginRecord(state *installer.InstallState) bool {
	for name := range state.Plugins {
		if agents.ByName(name) != nil {
			return true
		}
	}
	return false
}
