package installer

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"

	"github.com/databricks/cli/libs/aitools/agents"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/skills"
)

type pluginMigrationCandidate struct {
	Agent       *agents.Agent
	NativeScope string
}

type pluginMigrationResult struct {
	Agent  *agents.Agent
	Record PluginRecord
}

// Updater updates the Databricks AI tools of one or more scopes: the plugins
// through their agent's CLI, then the skill files. `databricks aitools update`
// and the automatic install use it.
type Updater struct {
	// Scopes are the scopes to update, in order. Empty updates nothing.
	Scopes []string
	// Skills are the only skills to update; empty updates every skill.
	Skills []string
	// Check, Force, NoNew and NoPrune are those of UpdateOptions.
	Check, Force, NoNew, NoPrune bool
	// SkillsOnly skips everything that needs the release or an agent CLI:
	// the release lookup, plugin check and updates, migrating raw skills to
	// the plugin, and removing raw skills next to a plugin. External is
	// ignored. Skill files are reconciled as without it.
	SkillsOnly bool
	// KeepModified and NoDowngrade are those of UpdateOptions.
	KeepModified, NoDowngrade bool
	// External are the plugins installed with the agent's own CLI, which a
	// check reports.
	External []UnrecordedPlugin
	// Source is where the skills come from; nil is the GitHub releases.
	Source ManifestSource
	// Deps are the operations that act on the machine; a nil operation is
	// the real one.
	Deps Deps
}

// UpdateSummary is what an update did.
type UpdateSummary struct {
	// FoundInstall is set when a scope had install state.
	FoundInstall bool
	// UnknownAgentErr is the first failure of a run whose only failures were
	// plugin records of agents this CLI does not know: the run did not fail.
	UnknownAgentErr error
}

// Run updates the scopes of u. A global update that writes holds the run
// lock, and fails at once with ErrRunLocked while another process holds it.
// A failed or skipped plugin update, or a check whose manifest could not be
// fetched, is only a warning, unless every attempt failed and nothing else
// ran.
func (u Updater) Run(ctx context.Context) (UpdateSummary, error) {
	return u.update(ctx, false)
}

// update runs u. locked says the caller holds the run lock.
func (u Updater) update(ctx context.Context, locked bool) (UpdateSummary, error) {
	u.Deps = u.Deps.withDefaults()
	if u.Source == nil {
		u.Source = &GitHubManifestSource{}
	}
	ctx = skills.WithLatestReleaseMemo(ctx)
	var sum UpdateSummary
	installed := agents.DetectInstalled(ctx)

	// A plugin record for an agent this CLI does not know is not an attempt:
	// no command can act on it. firstErr is the first failure of any kind;
	// firstAttemptErr the first one of an attempt.
	var firstErr, firstAttemptErr error
	updatedAnything := false

	for _, scope := range u.Scopes {
		if len(u.Scopes) > 1 {
			cmdio.LogString(ctx, fmt.Sprintf("Updating %s skills...", scope))
		}

		dir, err := skillsDir(ctx, scope)
		if err != nil {
			return sum, err
		}
		if scope == ScopeGlobal && !u.Check && !locked {
			// Never update while an automatic run installs or updates the same
			// tools. A check writes nothing, so it does not wait for one.
			unlock, err := LockRun(ctx)
			if err != nil {
				return sum, err
			}
			defer unlock()
		}
		state, err := LoadState(dir)
		if err != nil {
			return sum, err
		}
		sum.FoundInstall = sum.FoundInstall || state != nil

		// The plugins installed outside aitools in this scope.
		scopeExternal := slices.DeleteFunc(slices.Clone(u.External), func(p UnrecordedPlugin) bool {
			return p.Scope != scope
		})
		// With SkillsOnly (auto-install), raw skills are not migrated to the
		// plugin: the migration removes them without checking whether the user
		// modified them, and the agent would load the plugin's copies instead.
		var migrationCandidates []pluginMigrationCandidate
		if !u.SkillsOnly {
			// The plugin version recorded on update tracks the skills release,
			// resolved against this scope's release as the skills update
			// resolves it. When the latest release cannot be resolved, the
			// plugins still update from the agent's marketplace and keep the
			// version their records hold. refErr is set only when no release
			// can be named at all; plugin updates are then skipped and the
			// skills are still reconciled.
			rel, refErr := u.Deps.ResolveRelease(ctx, scope)
			ref := rel.Ref
			if rel.LookupErr != nil {
				log.Debugf(ctx, "Keeping the recorded plugin versions: %v", rel.LookupErr)
				ref = ""
			}

			if u.Check && refErr == nil && state != nil && len(state.Plugins) > 0 {
				printPluginCheckResults(ctx, scope, state, DisplaySkillsVersion(ref))
				updatedAnything = true
			}
			printUnrecordedPluginCheckResults(ctx, scopeExternal)

			migrationCandidates, err = pluginMigrationCandidatesForScope(ctx, u.Deps, scope, state)
			if err != nil {
				return sum, err
			}
			if u.Check {
				printPluginMigrationCheckResults(ctx, migrationCandidates)
			}

			// Without a ref the recorded plugins are skipped (with --check,
			// not checked).
			if refErr != nil && state != nil && hasKnownPluginRecord(state) {
				firstAttemptErr = cmp.Or(firstAttemptErr, refErr)
				firstErr = cmp.Or(firstErr, refErr)
			}

			// Update plugin agents through their own CLI (check mode skips this).
			if !u.Check && refErr == nil {
				pluginUpdates, err := u.Deps.UpdatePlugins(ctx, scope, ref)
				if err != nil {
					return sum, err
				}
				for _, pu := range pluginUpdates {
					if pu.Err != nil {
						if !errors.Is(pu.Err, ErrUnknownAgent) {
							firstAttemptErr = cmp.Or(firstAttemptErr, pu.Err)
						}
						firstErr = cmp.Or(firstErr, pu.Err)
						continue
					}
					updatedAnything = true
					cmdio.LogString(ctx, fmt.Sprintf("  %s  databricks plugin %s", pu.Agent, VersionToken(pu.Version)))
				}

				migrated, err := migrateLegacyRawSkillsToPlugins(ctx, u.Deps, scope, ref, migrationCandidates)
				if err != nil {
					return sum, err
				}
				if migrated {
					updatedAnything = true
					state, err = LoadState(dir)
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
		if state == nil && scope == ScopeProject && len(scopeExternal) > 0 {
			continue
		}

		// Reconcile file skills for non-plugin agents. Skip entirely for a
		// pure-plugin install (no file skills to maintain); keep calling for
		// no-state installs so the "no skills or plugins installed" guidance still fires.
		if state == nil || len(state.Skills) > 0 {
			opts := UpdateOptions{
				Check:        u.Check,
				Force:        u.Force,
				NoNew:        u.NoNew,
				NoPrune:      u.NoPrune,
				Scope:        scope,
				Skills:       u.Skills,
				KeepModified: u.KeepModified,
				NoDowngrade:  u.NoDowngrade,
			}

			targetAgents := installed
			if scope == ScopeProject {
				cwd, err := os.Getwd()
				if err != nil {
					return sum, err
				}
				targetAgents = projectUpdateAgents(installed, cwd, dir, state)
			}

			fileAgents, manifestPlugins := excludePluginAgents(ctx, scope, targetAgents, state)
			// The first install of auto-install gives no skill files to an
			// agent that has the plugin, and records no plugin for it (see
			// PlanGlobal), so an update leaves such an agent out too, unless
			// the agent already has skill files of ours.
			fileAgents, keptPlugins, err := excludeUnrecordedPluginAgents(ctx, u.Deps, scope, fileAgents, state)
			if err != nil {
				return sum, err
			}
			// Raw skills an earlier install gave an agent that now has the
			// plugin would show every skill twice, so remove them as
			// install does when it keeps the plugin. Auto-install leaves
			// them, as it does not migrate them either.
			if !u.Check && !u.SkillsOnly {
				for _, a := range manifestPlugins {
					if err := u.Deps.CleanupLegacy(ctx, a, scope); err != nil {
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
				return scope != ScopeProject || a.SupportsProjectSkills
			}) {
				continue
			}

			result, err := u.Deps.UpdateSkills(ctx, u.Source, fileAgents, opts)
			// A check that reported a plugin installed outside aitools in
			// this scope has something installed to report.
			if len(scopeExternal) > 0 && errors.Is(err, ErrNothingInstalled) {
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
			if result != nil && result.CheckErr == nil && (u.Check || len(result.Updated) > 0 || len(result.Added) > 0 || len(result.Removed) > 0 || len(result.SkippedHandPlaced) > 0) {
				text := FormatUpdateResult(result, u.Check)
				if text != "No changes." || len(migrationCandidates) == 0 {
					cmdio.LogString(ctx, text)
				}
			}
		}
	}
	if firstErr != nil && !updatedAnything {
		if firstAttemptErr == nil {
			sum.UnknownAgentErr = firstErr
			return sum, nil
		}
		if u.Check {
			return sum, fmt.Errorf("nothing was checked: %w", firstAttemptErr)
		}
		return sum, fmt.Errorf("nothing was updated: %w", firstAttemptErr)
	}
	return sum, nil
}

func pluginMigrationCandidatesForScope(ctx context.Context, deps Deps, scope string, state *InstallState) ([]pluginMigrationCandidate, error) {
	deps = deps.withDefaults()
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
		hasRawSkills, err := deps.HasManagedRawSkills(ctx, agent, scope)
		if err != nil {
			return nil, err
		}
		if !hasRawSkills {
			continue
		}
		candidates = append(candidates, pluginMigrationCandidate{Agent: agent, NativeScope: nativeScope})
	}
	return candidates, nil
}

func printPluginMigrationCheckResults(ctx context.Context, candidates []pluginMigrationCandidate) {
	for _, candidate := range candidates {
		cmdio.LogString(ctx, fmt.Sprintf("  %s  would migrate raw skills to databricks plugin", candidate.Agent.DisplayName))
	}
}

func migrateLegacyRawSkillsToPlugins(ctx context.Context, deps Deps, scope, ref string, candidates []pluginMigrationCandidate) (bool, error) {
	deps = deps.withDefaults()
	if len(candidates) == 0 {
		return false, nil
	}

	records := map[string]PluginRecord{}
	migrated := make([]pluginMigrationResult, 0, len(candidates))
	for _, candidate := range candidates {
		agent := candidate.Agent
		cmdio.LogString(ctx, fmt.Sprintf("Installing databricks plugin for %s...", agent.DisplayName))
		rec, err := deps.InstallPlugin(ctx, agent, candidate.NativeScope, ref)
		if err != nil {
			cmdio.LogString(ctx, cmdio.Yellow(ctx, fmt.Sprintf("Skipped %s: %v", agent.DisplayName, err)))
			continue
		}
		records[agent.Name] = rec
		migrated = append(migrated, pluginMigrationResult{Agent: agent, Record: rec})
	}
	if len(records) == 0 {
		return false, nil
	}
	if err := deps.RecordPlugins(ctx, scope, records, ref); err != nil {
		return false, err
	}
	for _, result := range migrated {
		if err := deps.CleanupLegacy(ctx, result.Agent, scope); err != nil {
			log.Debugf(ctx, "Legacy skill cleanup for %s failed: %v", result.Agent.DisplayName, err)
		}
		cmdio.LogString(ctx, fmt.Sprintf("  %s  databricks plugin %s", result.Agent.DisplayName, VersionToken(result.Record.Version)))
	}
	return true, nil
}

// printUnrecordedPluginCheckResults prints one check line per plugin installed
// with the agent's own CLI, which no install state records.
func printUnrecordedPluginCheckResults(ctx context.Context, plugins []UnrecordedPlugin) {
	for _, p := range plugins {
		cmdio.LogString(ctx, fmt.Sprintf("  %s  databricks plugin %s (installed outside aitools)", p.Agent.DisplayName, VersionToken(p.Version)))
	}
}

// printPluginCheckResults prints each recorded plugin's version and how it
// compares with the latest skills release. For an agent with a manifest
// reader, the version is the one the agent's own manifest records for scope
// (see manifestPluginVersion). A shared marketplace we do not own decides which
// version the agent installs, and 'aitools update' cannot get past it, so a
// version other than latest from it is not reported as an update.
func printPluginCheckResults(ctx context.Context, scope string, state *InstallState, latest string) {
	for _, name := range slices.Sorted(maps.Keys(state.Plugins)) {
		rec := state.Plugins[name]
		if a := agents.ByName(name); a != nil && a.HasPluginManifestReader() {
			cmdio.LogString(ctx, fmt.Sprintf("  %s  databricks plugin %s", a.DisplayName, manifestPluginCheckResult(ctx, a, scope, rec, latest)))
			continue
		}
		cmdio.LogString(ctx, fmt.Sprintf("  %s  databricks plugin %s (%s)", AgentDisplayName(name), VersionToken(rec.Version), pluginUpdateStatus(rec.Version, latest)))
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
func manifestPluginCheckResult(ctx context.Context, a *agents.Agent, scope string, rec PluginRecord, latest string) string {
	version, found, err := ManifestPluginVersion(ctx, a, scope, rec)
	switch {
	case err != nil:
		log.Debugf(ctx, "could not read the %s plugin manifest: %v", a.DisplayName, err)
		version = ""
	case !found:
		return NotInAgentText(a)
	}
	marketplace := RecordedMarketplace(a, rec)
	if !a.Plugin.Shared || marketplace != a.Plugin.Marketplace {
		return fmt.Sprintf("%s (%s)", VersionToken(version), pluginUpdateStatus(version, latest))
	}
	var status string
	switch {
	case latest == "":
		status = "latest release unknown"
	case version != "" && version == latest:
		status = "up to date"
	default:
		status = fmt.Sprintf("latest skills release %s; the %s marketplace decides which version %s installs", VersionToken(latest), marketplace, a.DisplayName)
	}
	return fmt.Sprintf("%s (%s)", VersionToken(version), status)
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
func projectUpdateAgents(installed []*agents.Agent, cwd, baseDir string, state *InstallState) []*agents.Agent {
	return slices.DeleteFunc(mergeAgents(installed, agents.DetectProjectInstalled(cwd)), func(a *agents.Agent) bool {
		if a.Plugin == nil || a.SupportsProjectPlugin || !a.SupportsProjectSkills {
			return false
		}
		if state != nil && slices.Contains(state.SkillsOnlyAgents, a.Name) {
			return false
		}
		return !HasOwnSkillsIn(a.ProjectSkillsDir(cwd), baseDir, state)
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
func hasKnownPluginRecord(state *InstallState) bool {
	for name := range state.Plugins {
		if agents.ByName(name) != nil {
			return true
		}
	}
	return false
}
