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
	// keepModified is not a flag: auto-install sets it (see
	// installer.UpdateOptions.KeepModified). It also keeps the raw skills of
	// agents that have, or could get, the plugin, and refuses a downgrade
	// (installer.UpdateOptions.NoDowngrade). It runs no agent CLI, so the
	// recorded plugins are not updated: the run has to fit installTimeout,
	// and one plugin update alone can take longer. The login question says
	// so, and points to `databricks aitools update` (see consentCard).
	keepModified bool
	// autoInstall is set by auto-install when calling runUpdate; it targets
	// the global directory regardless of cwd.
	autoInstall bool
}

// runUpdate is the body of `databricks aitools update`. Auto-install runs it
// too, to update an existing installation.
func runUpdate(ctx context.Context, f updateFlags) error {
	// Auto-install runs this outside an aitools command, so it sets up the
	// lookup memo itself.
	ctx = skills.WithLatestReleaseMemo(ctx)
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

	var scopes []string
	if f.autoInstall {
		// Auto-install manages only the global directory regardless of cwd.
		scopes = []string{installer.ScopeGlobal}
	} else {
		scopes, err = resolveScopeForUpdate(ctx, projectFlag, globalFlag, globalDir, projectDir, externalScopes)
		if err != nil {
			return err
		}
	}
	// The scope enum has no "both"; a run over both scopes reports none.
	if len(scopes) == 1 {
		funnel.setScope(scopes[0])
	}

	installed := agents.DetectInstalled(ctx)
	src := &installer.GitHubManifestSource{}
	skillNames := splitAndTrim(f.skills)

	// A failed or skipped plugin update, or a check whose manifest could
	// not be fetched, is only a warning, unless every attempt failed and
	// nothing else ran. A plugin record for an agent this CLI does not know
	// is not an attempt: no command can act on it.
	// firstErr is the first failure of any kind; firstAttemptErr the first
	// one of an attempt (a record of an unknown agent is not one).
	var firstErr, firstAttemptErr error
	updatedAnything := false

	for _, scope := range scopes {
		if len(scopes) > 1 {
			cmdio.LogString(ctx, fmt.Sprintf("Updating %s skills...", scope))
		}

		dir := globalDir
		if scope == installer.ScopeProject {
			dir = projectDir
		}
		state, err := installer.LoadState(dir)
		if err != nil {
			return err
		}
		// A scope with something installed fetches releases and runs agent
		// CLIs, so the run waits for the telemetry auth. Without state the
		// run only reports that nothing (or a legacy install) is there.
		if state != nil {
			waitForTelemetryAuth(ctx)
		}

		// The plugin version recorded on update tracks the skills release,
		// resolved against this scope's release as the skills update resolves
		// it. When the latest release cannot be resolved, the plugins still
		// update from the agent's marketplace and keep the version their
		// records hold. refErr is set only when no release can be named at
		// all; plugin updates are then skipped and the skills are still
		// reconciled.
		// The update of auto-install updates no plugin and migrates none, so
		// it needs no release.
		var rel installer.Release
		var refErr error
		if !f.keepModified {
			rel, refErr = updateResolveReleaseFn(ctx, scope)
		}
		ref := rel.Ref
		if rel.LookupErr != nil {
			log.Debugf(ctx, "Keeping the recorded plugin versions: %v", rel.LookupErr)
			ref = ""
		}

		if f.check && refErr == nil && state != nil && len(state.Plugins) > 0 {
			printPluginCheckResults(ctx, scope, state, installer.DisplaySkillsVersion(ref))
			updatedAnything = true
		}
		// The plugins installed outside aitools in this scope.
		scopeExternal := slices.DeleteFunc(slices.Clone(external), func(p installer.UnrecordedPlugin) bool {
			return p.Scope != scope
		})
		printUnrecordedPluginCheckResults(ctx, scopeExternal)

		// With keepModified (auto-install), raw skills are not migrated to
		// the plugin: the migration removes them without checking whether
		// the user modified them, and the agent would load the plugin's
		// copies instead.
		var migrationCandidates []pluginMigrationCandidate
		if !f.keepModified {
			migrationCandidates, err = pluginMigrationCandidatesForScope(ctx, scope, state)
			if err != nil {
				return err
			}
		}
		if f.check {
			printPluginMigrationCheckResults(ctx, migrationCandidates)
		}

		// Without a ref the recorded plugins are skipped (with --check,
		// not checked).
		if refErr != nil && state != nil && hasKnownPluginRecord(state) {
			firstAttemptErr = cmp.Or(firstAttemptErr, refErr)
			firstErr = cmp.Or(firstErr, refErr)
		}

		// The release the migration left to the skills reconcile below.
		var pendingRelease string

		// Update plugin agents through their own CLI (check mode and
		// auto-install skip this).
		if !f.check && !f.keepModified && refErr == nil {
			pluginUpdates, err := updatePluginsFn(ctx, scope, ref)
			if err != nil {
				return err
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
				cmdio.LogString(ctx, fmt.Sprintf("  %s  databricks plugin %s", pu.Agent, versionToken(pu.Version)))
			}

			// The skills reconcile below records the release once every skill is in
			// (see installer.UpdateSkills), so the migration leaves it, unless no skill
			// is recorded and no reconcile follows.
			releaseRef := ref
			if state != nil && len(state.Skills) > 0 {
				releaseRef = ""
			}
			migrated, err := migrateLegacyRawSkillsToPlugins(ctx, scope, ref, releaseRef, migrationCandidates)
			if err != nil {
				return err
			}
			if migrated {
				updatedAnything = true
				if releaseRef == "" {
					pendingRelease = ref
				}
				state, err = installer.LoadState(dir)
				if err != nil {
					return err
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
				Check:   f.check,
				Force:   f.force,
				NoNew:   f.noNew,
				NoPrune: f.noPrune,
				Scope:   scope,

				KeepModified: f.keepModified,
				NoDowngrade:  f.keepModified,
			}
			opts.Skills = skillNames

			targetAgents := installed
			if scope == installer.ScopeProject {
				cwd, err := os.Getwd()
				if err != nil {
					return err
				}
				targetAgents = projectUpdateAgents(installed, cwd, dir, state)
			}

			fileAgents, manifestPlugins := excludePluginAgents(ctx, scope, targetAgents, state)
			// The first install of auto-install gives no skill files to an
			// agent that has the plugin, and records no plugin for it (see
			// planTools), so an update leaves such an agent out too, unless
			// the agent already has skill files of ours.
			fileAgents, keptPlugins, err := excludeUnrecordedPluginAgents(ctx, scope, fileAgents, state)
			if err != nil {
				return err
			}
			// Raw skills an earlier install gave an agent that now has the
			// plugin would show every skill twice, so remove them as
			// install does when it keeps the plugin. Auto-install leaves
			// them, as it does not migrate them either.
			if !f.check && !f.keepModified {
				for _, a := range manifestPlugins {
					if err := updateCleanupLegacyFn(ctx, a, scope); err != nil {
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
				// No reconcile records the release the migration left to
				// it, and every agent left has the plugin of that release.
				if pendingRelease != "" {
					state.Release = pendingRelease
					if err := installer.SaveState(dir, state); err != nil {
						return err
					}
				}
				continue
			}

			result, err := updateSkillsFn(ctx, src, fileAgents, opts)
			// A check that reported a plugin installed outside aitools in
			// this scope has something installed to report.
			if len(scopeExternal) > 0 && errors.Is(err, installer.ErrNothingInstalled) {
				continue
			}
			if err != nil {
				return err
			}
			if result != nil && result.CheckErr != nil {
				firstAttemptErr = cmp.Or(firstAttemptErr, result.CheckErr)
				firstErr = cmp.Or(firstErr, result.CheckErr)
			} else {
				updatedAnything = true
			}
			// A check that could not fetch the manifest has nothing to report.
			if result != nil && result.CheckErr == nil && (f.check || len(result.Updated) > 0 || len(result.Added) > 0 || len(result.Removed) > 0 || len(result.SkippedHandPlaced) > 0) {
				text := installer.FormatUpdateResult(result, f.check)
				if text != "No changes." || len(migrationCandidates) == 0 {
					cmdio.LogString(ctx, text)
				}
			}
		}
	}
	if firstErr != nil && !updatedAnything {
		if firstAttemptErr == nil {
			// Only unknown-agent records: warned about above, but not a run
			// that failed to do what it could.
			funnel.finishWith(ctx, protos.AitoolsCommandOutcomeFailure, classifyInstallError(firstErr))
			return nil
		}
		if f.check {
			return fmt.Errorf("nothing was checked: %w", firstAttemptErr)
		}
		return fmt.Errorf("nothing was updated: %w", firstAttemptErr)
	}
	return nil
}

func pluginMigrationCandidatesForScope(ctx context.Context, scope string, state *installer.InstallState) ([]pluginMigrationCandidate, error) {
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
		nativeScope, ok, _ := mapAgentScope(agent, scope)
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
		hasRawSkills, err := hasManagedRawSkillsForAgentFn(ctx, agent, scope)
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

// migrateLegacyRawSkillsToPlugins installs the plugin of release ref for each
// candidate and records releaseRef as the installed skills release (see
// installer.RecordPluginInstalls).
func migrateLegacyRawSkillsToPlugins(ctx context.Context, scope, ref, releaseRef string, candidates []pluginMigrationCandidate) (bool, error) {
	if len(candidates) == 0 {
		return false, nil
	}

	records := map[string]installer.PluginRecord{}
	migrated := make([]pluginMigrationResult, 0, len(candidates))
	for _, candidate := range candidates {
		agent := candidate.agent
		cmdio.LogString(ctx, fmt.Sprintf("Installing databricks plugin for %s...", agent.DisplayName))
		rec, err := updateInstallPluginForAgentFn(ctx, agent, candidate.nativeScope, ref)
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
	if err := updateRecordPluginInstallsFn(ctx, scope, records, releaseRef); err != nil {
		return false, err
	}
	for _, result := range migrated {
		if err := updateCleanupLegacyFn(ctx, result.agent, scope); err != nil {
			log.Debugf(ctx, "Legacy skill cleanup for %s failed: %v", result.agent.DisplayName, err)
		}
		cmdio.LogString(ctx, fmt.Sprintf("  %s  databricks plugin %s", result.agent.DisplayName, versionToken(result.record.Version)))
	}
	return true, nil
}

// printUnrecordedPluginCheckResults prints one check line per plugin installed
// with the agent's own CLI, which no install state records.
func printUnrecordedPluginCheckResults(ctx context.Context, plugins []installer.UnrecordedPlugin) {
	for _, p := range plugins {
		cmdio.LogString(ctx, fmt.Sprintf("  %s  databricks plugin %s (installed outside aitools)", p.Agent.DisplayName, versionToken(p.Version)))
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
		cmdio.LogString(ctx, fmt.Sprintf("  %s  databricks plugin %s (%s)", agentDisplayName(name), versionToken(rec.Version), pluginUpdateStatus(rec.Version, latest)))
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
		return fmt.Sprintf("%s (%s)", versionToken(version), pluginUpdateStatus(version, latest))
	}
	var status string
	switch {
	case latest == "":
		status = "latest release unknown"
	case version != "" && version == latest:
		status = "up to date"
	default:
		status = fmt.Sprintf("latest skills release %s; the %s marketplace decides which version %s installs", versionToken(latest), marketplace, a.DisplayName)
	}
	return fmt.Sprintf("%s (%s)", versionToken(version), status)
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

// excludePluginAgents splits off agents that have the plugin in this scope, so
// the file-skills reconcile never drops duplicate skill files onto a plugin
// agent. That is an agent the CLI recorded a plugin install for, or one whose
// own records show a plugin serving the scope (see agentRecordsPlugin) while its
// CLI is missing: install keeps such a plugin, without recording it. With
// the CLI on PATH, raw skills next to the plugin are the user's choice (an
// install --skills-only from before it skipped an agent with the plugin, or
// one run before the plugin was added), so they are refreshed as before.
// manifestPlugins lists the agents excluded for their own records.
func excludePluginAgents(ctx context.Context, scope string, installed []*agents.Agent, state *installer.InstallState) (fileAgents, manifestPlugins []*agents.Agent) {
	fileAgents = make([]*agents.Agent, 0, len(installed))
	for _, a := range installed {
		if state != nil {
			if _, isPlugin := state.Plugins[a.Name]; isPlugin {
				continue
			}
		}
		if !a.HasBinary(ctx) && agentRecordsPlugin(ctx, a, scope) {
			manifestPlugins = append(manifestPlugins, a)
			continue
		}
		fileAgents = append(fileAgents, a)
	}
	return fileAgents, manifestPlugins
}

// excludeUnrecordedPluginAgents splits off the agents that have the plugin in
// this scope (see pluginAlreadyInstalled) and no skill files of ours, so that
// an update writes no skill files next to a plugin. An agent with skill files
// of ours keeps them up to date, and so does an agent the user put on raw
// skills (install --skills-only), even when an edited skill means none of its
// skill files count as ours. kept lists the agents split off.
func excludeUnrecordedPluginAgents(ctx context.Context, scope string, fileAgents []*agents.Agent, state *installer.InstallState) (rest, kept []*agents.Agent, err error) {
	rest = make([]*agents.Agent, 0, len(fileAgents))
	for _, a := range fileAgents {
		skillsOnly := state != nil && slices.Contains(state.SkillsOnlyAgents, a.Name)
		if a.Plugin != nil && !skillsOnly && pluginAlreadyInstalledFn(ctx, a, scope) {
			hasRawSkills, err := hasManagedRawSkillsForAgentFn(ctx, a, scope)
			if err != nil {
				return nil, nil, err
			}
			if !hasRawSkills {
				kept = append(kept, a)
				continue
			}
		}
		rest = append(rest, a)
	}
	return rest, kept, nil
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
