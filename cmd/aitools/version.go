package aitools

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/databricks/cli/libs/aitools/agents"
	"github.com/databricks/cli/libs/aitools/installer"
	"github.com/databricks/cli/libs/aitools/mcp"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/telemetry/protos"
	"github.com/spf13/cobra"
)

func NewVersionCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "version",
		Short: "Show installed skills and plugins version",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()

			globalDir, err := installer.GlobalSkillsDir(ctx)
			if err != nil {
				return err
			}
			globalState, err := installer.LoadState(globalDir)
			if err != nil {
				return fmt.Errorf("failed to load global install state: %w", err)
			}

			// Try loading project state (may fail if not in a project, that's ok).
			// In the home directory, both scopes share one directory; attribute
			// the state file by its recorded scope.
			var projectState *installer.InstallState
			projectDir, projErr := installer.ProjectSkillsDir(ctx)
			if projErr == nil {
				if mcp.SamePath(globalDir, projectDir) {
					globalState, projectState = splitSharedState(globalState)
				} else {
					projectState, err = installer.LoadState(projectDir)
					if err != nil {
						return fmt.Errorf("failed to load project install state: %w", err)
					}
				}
			}

			external := installer.UnrecordedPlugins(ctx)

			if globalState == nil && projectState == nil && len(external) == 0 {
				cmdio.LogString(ctx, "No Databricks skills or plugins installed.")
				cmdio.LogString(ctx, "")
				cmdio.LogString(ctx, "Run 'databricks aitools install' to get started.")
				return nil
			}

			cmdio.LogString(ctx, "Databricks skills and plugins:")

			// Always label the scope (global / project) for both skills and
			// plugins so it is unambiguous where each thing is installed.
			if globalState != nil {
				if len(globalState.Skills) > 0 {
					printVersionLine(ctx, "Skills (global)", globalState, latestSkillsRef(ctx, installer.ScopeGlobal))
				}
				printPluginLines(ctx, globalState, "global")
			}

			if projectState != nil {
				if len(projectState.Skills) > 0 {
					printVersionLine(ctx, "Skills (project)", projectState, latestSkillsRef(ctx, installer.ScopeProject))
				}
				printPluginLines(ctx, projectState, "project")
			}

			printUnrecordedPluginLines(ctx, external)

			return nil
		},
	}

	return instrumentCommand(cmd, protos.AitoolsCommandVersion)
}

// latestSkillsRef returns the release that update would install in scope, or ""
// when it cannot be resolved. The fallback release is not the latest one, so an
// unresolved latest release shows no update line.
func latestSkillsRef(ctx context.Context, scope string) string {
	rel, err := installer.ResolveInstalledRelease(ctx, scope)
	switch {
	case err != nil:
		log.Debugf(ctx, "could not resolve skills version: %v", err)
		return ""
	case rel.LookupErr != nil:
		log.Debugf(ctx, "could not resolve the latest skills release: %v", rel.LookupErr)
		return ""
	}
	return rel.Ref
}

// printPluginLines prints one line per plugin recorded in the scope's state,
// labeled with the scope so it is clear where the plugin is installed. For an
// agent with a manifest reader, the version is the one the agent's own
// manifest records (see manifestPluginVersion).
func printPluginLines(ctx context.Context, state *installer.InstallState, scope string) {
	for _, name := range slices.Sorted(maps.Keys(state.Plugins)) {
		rec := state.Plugins[name]
		scopeLabel := scope
		if rec.Scope != "" {
			scopeLabel += ", " + rec.Scope + " scope"
		}
		shown := installer.VersionToken(rec.Version)
		if a := agents.ByName(name); a != nil && a.HasPluginManifestReader() {
			version, found, err := installer.ManifestPluginVersion(ctx, a, scope, rec)
			switch {
			case err != nil:
				log.Debugf(ctx, "could not read the %s plugin manifest: %v", a.DisplayName, err)
				shown = installer.VersionToken("")
			case !found:
				shown = installer.NotInAgentText(a)
			default:
				shown = installer.VersionToken(version)
			}
		}
		cmdio.LogString(ctx, fmt.Sprintf("  Plugin (%s, %s): %s", installer.AgentDisplayName(name), scopeLabel, shown))
	}
}

// printUnrecordedPluginLines prints one line per plugin installed with the
// agent's own CLI, which no install state records, labeled with its scope.
func printUnrecordedPluginLines(ctx context.Context, plugins []installer.UnrecordedPlugin) {
	for _, p := range plugins {
		cmdio.LogString(ctx, fmt.Sprintf("  Plugin (%s, %s, installed outside aitools): %s", p.Agent.DisplayName, p.Scope, installer.VersionToken(p.Version)))
	}
}

// printVersionLine prints a single version line for a scope.
func printVersionLine(ctx context.Context, label string, state *installer.InstallState, latestRef string) {
	version := installer.VersionToken(installer.DisplaySkillsVersion(state.Release))
	skillNoun := "skills"
	if len(state.Skills) == 1 {
		skillNoun = "skill"
	}

	if latestRef == "" {
		cmdio.LogString(ctx, fmt.Sprintf("  %s: %s (%d %s)", label, version, len(state.Skills), skillNoun))
		cmdio.LogString(ctx, "  Last updated: "+state.LastUpdated.Format("2006-01-02"))
		return
	}

	if latestRef == state.Release {
		cmdio.LogString(ctx, fmt.Sprintf("  %s: %s (%d %s, up to date)", label, version, len(state.Skills), skillNoun))
		cmdio.LogString(ctx, "  Last updated: "+state.LastUpdated.Format("2006-01-02"))
	} else {
		latestVersion := installer.VersionToken(installer.DisplaySkillsVersion(latestRef))
		cmdio.LogString(ctx, fmt.Sprintf("  %s: %s (%d %s)", label, version, len(state.Skills), skillNoun))
		cmdio.LogString(ctx, "  Update available: "+latestVersion)
		cmdio.LogString(ctx, "  Last updated: "+state.LastUpdated.Format("2006-01-02"))
		cmdio.LogString(ctx, "")
		cmdio.LogString(ctx, "Run 'databricks aitools update' to update.")
	}
}
