package installer

import (
	"context"
	"os"
	"slices"

	"github.com/databricks/cli/libs/aitools/agents"
	"github.com/databricks/cli/libs/log"
)

// InstalledTools returns "<agent>_<version>" tokens for every coding tool that
// has the Databricks plugin installed, sorted. The version is taken from the
// agent's own plugin cache (ground truth, catches installs made directly through
// the agent), falling back to the version recorded in the CLI install state when
// the plugin is not found on disk. An agent with no resolvable version is
// omitted rather than reported without one. That includes an agent without a
// plugin cache reader (Codex) whose record has no version because its last
// update ran from a marketplace copy that could not be refreshed; use
// InstalledPluginAgents to ask whether a plugin is installed at all.
func InstalledTools(ctx context.Context) []string {
	recorded := recordedPluginVersions(ctx)

	var tools []string
	for _, a := range agents.Registry {
		if a.Plugin == nil {
			continue
		}
		version, _ := a.DatabricksPluginVersion(ctx)
		if version == "" {
			version = recorded[a.Name]
		}
		if version != "" {
			tools = append(tools, a.Name+"_"+version)
		}
	}
	slices.Sort(tools)
	return tools
}

// InstalledPluginAgents returns the names of the coding tools that have the
// Databricks plugin installed, sorted: found in the agent's own plugin cache or
// recorded in the CLI install state, whether or not a version is known.
func InstalledPluginAgents(ctx context.Context) []string {
	recorded := recordedPluginVersions(ctx)

	var names []string
	for _, a := range agents.Registry {
		if a.Plugin == nil {
			continue
		}
		_, inCache := a.DatabricksPluginVersion(ctx)
		_, inState := recorded[a.Name]
		if inCache || inState {
			names = append(names, a.Name)
		}
	}
	slices.Sort(names)
	return names
}

// UnrecordedPlugin is a databricks plugin that an agent's own records show as
// installed where the CLI runs, while the CLI install state of its scope records
// no plugin for the agent: one installed with the agent's own CLI, such as
// `claude plugin install databricks@claude-plugins-official`.
type UnrecordedPlugin struct {
	Agent *agents.Agent
	// Scope is the CLI scope the install belongs to: ScopeProject for a
	// record that applies only inside the project (Claude Code's project and
	// local scopes), ScopeGlobal for a machine-wide one.
	Scope string
	// Version is the plugin version in the agent's records, or "" when they
	// hold none (Codex and Copilot record no version).
	Version string
}

// UnrecordedPlugins returns the databricks plugins that the agents' own records
// show and that the CLI install state of their scope does not record a plugin
// for, in agents.Registry order, with an agent's global install before its project
// one. For an agent whose plugin manifest the CLI reads (Claude Code), a record
// counts only when it applies in the working directory: a machine-wide one, or
// a project or local one for the project that contains it. For the others
// (Codex, Copilot), a plugin their own config records counts, in the global
// scope (they install plugins for the user only) and without a version.
// Records that cannot be read count as no plugin.
func UnrecordedPlugins(ctx context.Context) []UnrecordedPlugin {
	recorded := recordedPluginScopes(ctx)
	// An unknown working directory counts only machine-wide records.
	cwd := ""
	if wd, err := os.Getwd(); err == nil {
		cwd = wd
	}

	var out []UnrecordedPlugin
	for _, a := range agents.Registry {
		if a.Plugin == nil {
			continue
		}
		if a.HasPluginManifestReader() {
			versions, err := a.DatabricksPluginVersionsIn(ctx, cwd)
			if err != nil {
				log.Debugf(ctx, "Could not read the %s plugin records: %v", a.DisplayName, err)
				continue
			}
			for _, v := range versions {
				scope := ScopeGlobal
				if v.Project {
					scope = ScopeProject
				}
				if recorded[agentScope{a.Name, scope}] {
					continue
				}
				out = append(out, UnrecordedPlugin{Agent: a, Scope: scope, Version: v.Version})
			}
			continue
		}
		if recorded[agentScope{a.Name, ScopeGlobal}] {
			continue
		}
		found, err := a.DatabricksPluginConfigured(ctx)
		if err != nil {
			log.Debugf(ctx, "Could not read the %s plugin records: %v", a.DisplayName, err)
			continue
		}
		if found {
			out = append(out, UnrecordedPlugin{Agent: a, Scope: ScopeGlobal})
		}
	}
	return out
}

// agentScope is an agent name and a CLI install scope.
type agentScope struct {
	agent string
	scope string
}

// recordedPluginScopes returns the agents and scopes whose CLI install state
// records a databricks plugin, with or without a version.
func recordedPluginScopes(ctx context.Context) map[agentScope]bool {
	recorded := map[agentScope]bool{}
	for _, scope := range []string{ScopeGlobal, ScopeProject} {
		dir, err := skillsDir(ctx, scope)
		if err != nil {
			continue
		}
		state, err := LoadState(dir)
		if err != nil {
			log.Debugf(ctx, "Could not load AI Tools install state in %s: %v", dir, err)
			continue
		}
		if state == nil {
			continue
		}
		for name := range state.Plugins {
			recorded[agentScope{name, scope}] = true
		}
	}
	return recorded
}

// recordedPluginVersions maps agent name to the databricks plugin version
// recorded in the CLI install state, merged across global and project scope.
// An agent whose record has no version maps to "". When both scopes record a
// version, the project scope wins (it is the more specific,
// closer-to-the-invocation install); a scope without a version never replaces
// one with a version.
func recordedPluginVersions(ctx context.Context) map[string]string {
	versions := map[string]string{}
	// Load global first, then project, so project overwrites on conflict.
	for _, scope := range []string{ScopeGlobal, ScopeProject} {
		dir, err := skillsDir(ctx, scope)
		if err != nil {
			continue
		}
		state, err := LoadState(dir)
		if err != nil {
			log.Debugf(ctx, "Could not load AI Tools install state in %s: %v", dir, err)
			continue
		}
		if state == nil {
			continue
		}
		for name, rec := range state.Plugins {
			if _, seen := versions[name]; !seen || rec.Version != "" {
				versions[name] = rec.Version
			}
		}
	}
	return versions
}
