package aitools

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"charm.land/huh/v2"
	"github.com/databricks/cli/libs/aitools/agents"
	"github.com/databricks/cli/libs/aitools/installer"
	"github.com/databricks/cli/libs/aitools/mcp"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/telemetry/protos"
	"github.com/spf13/cobra"
)

// Agent-native plugin scopes. These are distinct from installer.ScopeGlobal /
// installer.ScopeProject, which name the on-disk skills directories; these name
// the scope token an agent's plugin CLI understands.
const (
	agentScopeUser    = "user"
	agentScopeProject = "project"
)

// mapAgentScope maps the CLI scope (global/project) to an agent's own plugin
// scope. CLI global maps to the agent's user scope. CLI project maps to the
// agent's project scope only when its plugin supports it (Claude today); other
// agents are skipped with a reason rather than silently falling back to user
// scope (the Copilot and Codex plugins are user-scope only).
func mapAgentScope(a *agents.Agent, cliScope string) (scope string, ok bool, reason string) {
	if cliScope == installer.ScopeProject {
		if a.SupportsProjectPlugin {
			return agentScopeProject, true, ""
		}
		return "", false, "the plugin is user-only; project-scoped plugins are not supported"
	}
	return agentScopeUser, true, ""
}

// promptScopeSelection is a package-level var so tests can replace it with a mock.
var promptScopeSelection = defaultPromptScopeSelection

// promptUpdateScopeSelection is a package-level var for the update scope prompt (3 options: global/project/both).
var promptUpdateScopeSelection = defaultPromptUpdateScopeSelection

// promptUninstallScopeSelection is a package-level var for the uninstall scope prompt (2 options: global/project).
var promptUninstallScopeSelection = defaultPromptUninstallScopeSelection

// resolveScope validates --project and --global flags and returns the scope.
func resolveScope(project, global bool) (string, error) {
	if project && global {
		return "", errors.New("cannot use --global and --project together")
	}
	if project {
		return installer.ScopeProject, nil
	}
	return installer.ScopeGlobal, nil
}

// resolveScopeWithPrompt resolves the scope when neither --project nor
// --global is set: interactive mode shows a prompt (default: global),
// non-interactive mode uses global.
func resolveScopeWithPrompt(ctx context.Context, interactive bool) (string, error) {
	if interactive {
		return promptScopeSelection(ctx)
	}
	return installer.ScopeGlobal, nil
}

func isHomeScopeCollision(ctx context.Context) (bool, error) {
	homeDir, err := env.UserHomeDir(ctx)
	if err != nil {
		return false, err
	}
	cwd, err := os.Getwd()
	if err != nil {
		return false, err
	}
	if mcp.SamePath(cwd, homeDir) {
		return true, nil
	}
	globalPath := filepath.Join(homeDir, ".databricks", "aitools", "skills")
	projectPath := filepath.Join(cwd, ".databricks", "aitools", "skills")
	return sameTargetPath(globalPath, projectPath), nil
}

func defaultPromptScopeSelection(ctx context.Context) (string, error) {
	homeDir, err := env.UserHomeDir(ctx)
	if err != nil {
		return "", err
	}
	globalPath := filepath.Join(homeDir, ".databricks", "aitools", "skills")

	cwd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	projectPath := filepath.Join(cwd, ".databricks", "aitools", "skills")
	// In the home directory (or when any parent under cwd symlinks to the
	// global skills tree), the project skills directory resolves to the global
	// one, so a project scope would not be distinct.
	if mcp.SamePath(cwd, homeDir) || sameTargetPath(globalPath, projectPath) {
		return installer.ScopeGlobal, nil
	}

	globalLabel := "User global (" + globalPath + "/)\n    Available to you across all projects."
	projectLabel := "Project (" + projectPath + "/)\n    Checked into the repo, shared with everyone on the project."

	var scope string
	err = cmdio.RunHuhField(ctx, huh.NewSelect[string]().
		Title("Where should skills be installed?").
		Options(
			huh.NewOption(globalLabel, installer.ScopeGlobal),
			huh.NewOption(projectLabel, installer.ScopeProject),
		).
		Value(&scope))
	if err != nil {
		return "", promptError(err)
	}

	return scope, nil
}

const scopeBoth = "both"

// markScopeBoolsDeprecated hides --project and --global from help and emits a
// stderr warning pointing at --scope when they're used. The booleans are kept
// so existing scripts and the experimental backward-compat aliases keep
// working through the next release.
func markScopeBoolsDeprecated(cmd *cobra.Command) {
	cmd.Flags().Lookup("project").Deprecated = "use --scope=project"
	cmd.Flags().Lookup("project").Hidden = true
	cmd.Flags().Lookup("global").Deprecated = "use --scope=global"
	cmd.Flags().Lookup("global").Hidden = true
}

// parseScopeFlag translates --scope into the equivalent --project/--global bool pair.
// Returns (projectFlag, globalFlag, nil) unchanged when --scope is empty so the
// deprecated booleans can keep flowing through the existing resolveScope* helpers
// (including update's supported `--project --global` "both scopes" path). Errors
// if --scope is combined with --project or --global. When allowBoth is false,
// --scope=both is rejected up front so install and uninstall don't have to
// special-case it.
//
// Note: install/list/uninstall reject the legacy `--project --global` combination
// at their own RunE / resolveScope layer; update intentionally accepts it as the
// "both scopes" path until those flags are removed.
func parseScopeFlag(scopeFlag string, projectFlag, globalFlag, allowBoth bool) (proj, glob bool, err error) {
	if scopeFlag == "" {
		return projectFlag, globalFlag, nil
	}
	if projectFlag || globalFlag {
		return false, false, errors.New("cannot use --scope with --project or --global; --project and --global are deprecated aliases for --scope")
	}
	switch scopeFlag {
	case installer.ScopeProject:
		return true, false, nil
	case installer.ScopeGlobal:
		return false, true, nil
	case scopeBoth:
		if !allowBoth {
			return false, false, errors.New("--scope=both is not supported for this command; use 'project' or 'global'")
		}
		return true, true, nil
	default:
		if allowBoth {
			return false, false, fmt.Errorf("invalid --scope %q: must be one of project, global, both", scopeFlag)
		}
		return false, false, fmt.Errorf("invalid --scope %q: must be one of project, global", scopeFlag)
	}
}

// sameTargetPath reports whether a and b resolve to the same directory even
// when trailing directories do not exist yet, by walking up matching path
// components until both ancestors exist.
func sameTargetPath(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	for {
		infoA, errA := os.Stat(a)
		infoB, errB := os.Stat(b)
		if errA == nil && errB == nil {
			return os.SameFile(infoA, infoB)
		}
		if filepath.Base(a) != filepath.Base(b) {
			return false
		}
		parentA, parentB := filepath.Dir(a), filepath.Dir(b)
		if parentA == a || parentB == b {
			return false
		}
		a, b = parentA, parentB
	}
}

// splitSharedState splits a state loaded from a directory shared by global and
// project scopes: it belongs to project only when state.Scope is ScopeProject,
// and to global otherwise (including legacy state files without Scope).
func splitSharedState(state *installer.InstallState) (globalState, projectState *installer.InstallState) {
	if state == nil {
		return nil, nil
	}
	if state.Scope == installer.ScopeProject {
		return nil, state
	}
	return state, nil
}

// detectInstalledScopes checks which scopes have a .state.json file present.
// When the project and global directories resolve to the same directory (such
// as running from the home directory), the single state file counts only under
// the scope recorded in it (defaulting to global for legacy state files).
func detectInstalledScopes(globalDir, projectDir string) (global, project bool, err error) {
	globalState, err := installer.LoadState(globalDir)
	if err != nil {
		return false, false, err
	}

	if mcp.SamePath(globalDir, projectDir) {
		g, p := splitSharedState(globalState)
		return g != nil, p != nil, nil
	}

	projectState, err := installer.LoadState(projectDir)
	if err != nil {
		return false, false, err
	}

	return globalState != nil, projectState != nil, nil
}

// explicitScope returns the single scope the flags parsed by parseScopeFlag
// select, or "" when they select both or none.
func explicitScope(projectFlag, globalFlag bool) string {
	switch {
	case projectFlag && !globalFlag:
		return installer.ScopeProject
	case globalFlag && !projectFlag:
		return installer.ScopeGlobal
	default:
		return ""
	}
}

// resolveScopeForUpdate resolves scopes for the update command.
// Returns one or more scopes to update. When both flags are set, global always passes through
// (for legacy install detection) and project is checked via state.
//
// unrecordedScopes are the scopes of the plugins a check reports that no
// install state records (see installer.UnrecordedPlugins). The install state
// picks the scopes; only when no scope has install state do the unrecorded
// ones count as installed.
func resolveScopeForUpdate(ctx context.Context, projectFlag, globalFlag bool, globalDir, projectDir string, unrecordedScopes []string) ([]string, error) {
	hasGlobal, hasProject, err := detectInstalledScopes(globalDir, projectDir)
	if err != nil {
		return nil, err
	}
	if !hasGlobal && !hasProject {
		hasGlobal = slices.Contains(unrecordedScopes, installer.ScopeGlobal)
		hasProject = slices.Contains(unrecordedScopes, installer.ScopeProject)
		// A check reports the unrecorded plugins of both scopes; there is
		// no update to choose a scope for.
		if hasGlobal && hasProject && !projectFlag && !globalFlag {
			return []string{installer.ScopeGlobal, installer.ScopeProject}, nil
		}
	}

	if projectFlag && globalFlag {
		var scopes []string
		if hasGlobal {
			scopes = append(scopes, installer.ScopeGlobal)
		}
		if hasProject {
			scopes = append(scopes, installer.ScopeProject)
		}
		if len(scopes) == 0 {
			// Neither installed. Fall through to global for legacy detection.
			return []string{installer.ScopeGlobal}, nil
		}
		return scopes, nil
	}
	if projectFlag {
		return checkExplicitProjectScope("update", projectDir, hasGlobal, hasProject)
	}
	if globalFlag {
		return checkExplicitGlobalScope("update", globalDir, projectDir, hasGlobal, hasProject)
	}

	// No flags: auto-detect.
	switch {
	case hasGlobal && hasProject:
		if !promptsSupported(ctx) {
			logSkippedPromptNote(ctx)
			return nil, withCategory(errors.New("skills are installed in both global and project scopes; use --scope=global, --scope=project, or --scope=both to specify which to update"), protos.AitoolsErrorCategoryInvalidFlags)
		}
		scopes, err := promptUpdateScopeSelection(ctx)
		if err != nil {
			return nil, err
		}
		return scopes, nil

	case hasGlobal:
		return []string{installer.ScopeGlobal}, nil

	case hasProject:
		return []string{installer.ScopeProject}, nil

	default:
		// Fall through to global scope so the installer layer can detect
		// legacy installs (skills on disk without .state.json) and provide
		// appropriate migration guidance.
		return []string{installer.ScopeGlobal}, nil
	}
}

// resolveScopeForUninstall resolves the scope for the uninstall command.
// Unlike update, uninstall never allows "both" scopes at once.
func resolveScopeForUninstall(ctx context.Context, projectFlag, globalFlag bool, globalDir, projectDir string) (string, error) {
	if projectFlag && globalFlag {
		return "", withCategory(errors.New("cannot uninstall both scopes at once; run uninstall separately with --scope=global and --scope=project"), protos.AitoolsErrorCategoryInvalidFlags)
	}

	hasGlobal, hasProject, err := detectInstalledScopes(globalDir, projectDir)
	if err != nil {
		return "", err
	}

	if projectFlag {
		scopes, err := checkExplicitProjectScope("uninstall", projectDir, hasGlobal, hasProject)
		if err != nil {
			return "", err
		}
		return scopes[0], nil
	}
	if globalFlag {
		scopes, err := checkExplicitGlobalScope("uninstall", globalDir, projectDir, hasGlobal, hasProject)
		if err != nil {
			return "", err
		}
		return scopes[0], nil
	}

	// No flags: auto-detect.
	switch {
	case hasGlobal && hasProject:
		if !promptsSupported(ctx) {
			logSkippedPromptNote(ctx)
			return "", withCategory(errors.New("skills are installed in both global and project scopes; use --scope=global or --scope=project to specify which to uninstall"), protos.AitoolsErrorCategoryInvalidFlags)
		}
		scope, err := promptUninstallScopeSelection(ctx)
		if err != nil {
			return "", err
		}
		return scope, nil

	case hasGlobal:
		return installer.ScopeGlobal, nil

	case hasProject:
		return installer.ScopeProject, nil

	default:
		// Fall through to global scope so the installer layer can detect
		// legacy installs (skills on disk without .state.json) and provide
		// appropriate migration guidance.
		return installer.ScopeGlobal, nil
	}
}

// checkExplicitGlobalScope rejects --scope=global when globalDir and
// projectDir share one project-recorded state, while preserving the passthrough
// for legacy installs without .state.json.
func checkExplicitGlobalScope(verb, globalDir, projectDir string, hasGlobal, hasProject bool) ([]string, error) {
	if mcp.SamePath(globalDir, projectDir) && !hasGlobal && hasProject {
		return nil, scopeNotInstalledError(installer.ScopeGlobal, verb, projectDir, hasGlobal, hasProject)
	}
	// Always pass through to the installer layer, which handles legacy installs.
	return []string{installer.ScopeGlobal}, nil
}

// checkExplicitProjectScope validates that the project scope has an installation.
// Returns a helpful error with CWD guidance and cross-scope hints.
// The verb parameter (e.g. "update", "uninstall") is used in cross-scope hint messages.
func checkExplicitProjectScope(verb, projectDir string, hasGlobal, hasProject bool) ([]string, error) {
	if !hasProject {
		return nil, scopeNotInstalledError(installer.ScopeProject, verb, projectDir, hasGlobal, hasProject)
	}
	return []string{installer.ScopeProject}, nil
}

// scopeNotInstalledError builds a detailed error for when the requested scope has no installation.
// Includes cross-scope hints when the other scope is installed.
// The verb parameter (e.g. "update", "uninstall") is used in cross-scope hint messages.
func scopeNotInstalledError(scope, verb, projectDir string, hasGlobal, hasProject bool) error {
	var msg string
	if scope == installer.ScopeProject {
		expectedPath := filepath.ToSlash(projectDir)
		msg = fmt.Sprintf(
			"no project-scoped skills found in the current directory.\n\n"+
				"Project-scoped skills are detected based on your working directory.\n"+
				"Make sure you are in the project root where you originally ran\n"+
				"'databricks aitools install --scope=project'.\n\n"+
				"Expected location: %s/", expectedPath)
	} else {
		msg = "no globally-scoped skills installed. Run 'databricks aitools install --scope=global' to install"
	}

	hint := crossScopeHint(scope, verb, hasGlobal, hasProject)
	if hint != "" {
		msg += "\n\n" + hint
	}

	return &nothingInstalledInScopeError{msg: msg}
}

// nothingInstalledInScopeError carries scopeNotInstalledError's message and
// matches installer.ErrNothingInstalled, so telemetry records the run as
// NOTHING_TO_DO like the installer's own "nothing installed" error.
type nothingInstalledInScopeError struct{ msg string }

func (e *nothingInstalledInScopeError) Error() string { return e.msg }
func (e *nothingInstalledInScopeError) Unwrap() error { return installer.ErrNothingInstalled }

// crossScopeHint returns a hint string if the opposite scope has an installation.
// The verb parameter (e.g. "update", "uninstall") controls the action in the hint message.
func crossScopeHint(requestedScope, verb string, hasGlobal, hasProject bool) string {
	if requestedScope == installer.ScopeProject && hasGlobal {
		return fmt.Sprintf("Global skills are installed. Run with --scope=global to %s those.", verb)
	}
	if requestedScope == installer.ScopeGlobal && hasProject {
		return fmt.Sprintf("Project-scoped skills are installed. Run with --scope=project to %s those.", verb)
	}
	return ""
}

func defaultPromptUpdateScopeSelection(ctx context.Context) ([]string, error) {
	homeDir, err := env.UserHomeDir(ctx)
	if err != nil {
		return nil, err
	}
	globalPath := filepath.Join(homeDir, ".databricks", "aitools", "skills")

	cwd, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	projectPath := filepath.Join(cwd, ".databricks", "aitools", "skills")

	globalLabel := "Global (" + globalPath + "/)"
	projectLabel := "Project (" + projectPath + "/)"
	bothLabel := "Both global and project"

	var scope string
	err = cmdio.RunHuhField(ctx, huh.NewSelect[string]().
		Title("Which installation should be updated?").
		Options(
			huh.NewOption(globalLabel, installer.ScopeGlobal),
			huh.NewOption(projectLabel, installer.ScopeProject),
			huh.NewOption(bothLabel, scopeBoth),
		).
		Value(&scope))
	if err != nil {
		return nil, promptError(err)
	}

	if scope == scopeBoth {
		return []string{installer.ScopeGlobal, installer.ScopeProject}, nil
	}
	return []string{scope}, nil
}

func defaultPromptUninstallScopeSelection(ctx context.Context) (string, error) {
	homeDir, err := env.UserHomeDir(ctx)
	if err != nil {
		return "", err
	}
	globalPath := filepath.Join(homeDir, ".databricks", "aitools", "skills")

	cwd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	projectPath := filepath.Join(cwd, ".databricks", "aitools", "skills")

	globalLabel := "Global (" + globalPath + "/)"
	projectLabel := "Project (" + projectPath + "/)"

	var scope string
	err = cmdio.RunHuhField(ctx, huh.NewSelect[string]().
		Title("Which installation should be uninstalled?").
		Options(
			huh.NewOption(globalLabel, installer.ScopeGlobal),
			huh.NewOption(projectLabel, installer.ScopeProject),
		).
		Value(&scope))
	if err != nil {
		return "", promptError(err)
	}

	return scope, nil
}
