package agents

import (
	"context"
	"os"
	"path/filepath"

	"github.com/databricks/cli/libs/folders"
	"github.com/databricks/databricks-sdk-go/useragent"
)

// providerAliases maps the SDK agent products (useragent.AgentProvider values)
// whose names differ from the registry name. Every other product is looked up
// by its own name.
// https://github.com/databricks/databricks-sdk-go/blob/main/useragent/agent.go
var providerAliases = map[string]string{
	"copilot-cli": NameCopilot,
	"gemini-cli":  NameGemini,
}

// AgentForProvider returns the registry agent for an SDK agent product
// (useragent.AgentProvider value), or nil when the product has no registry
// entry, is "multiple", or is empty.
func AgentForProvider(provider string) *Agent {
	if name, ok := providerAliases[provider]; ok {
		provider = name
	}
	return ByName(provider)
}

// CallingAgent returns the registry agent driving the CLI, or nil when no
// agent is detected, several are, or the agent is one the CLI cannot install
// into.
func CallingAgent() *Agent {
	return AgentForProvider(useragent.AgentProvider())
}

// Tooling is what Databricks AI tooling an agent has in its own location.
type Tooling int

const (
	ToolingNone Tooling = iota
	ToolingSkills
	ToolingPlugin
)

// String returns the value reported in the aitools-agent User-Agent segment.
func (t Tooling) String() string {
	switch t {
	case ToolingPlugin:
		return "plugin"
	case ToolingSkills:
		return "skills"
	default:
		return "none"
	}
}

// DatabricksTooling reports the Databricks plugin or skills in this agent's own
// locations; a manifest or skills directory that cannot be read counts as not
// installed. Claude Code's manifest is
// authoritative because `claude plugin uninstall` leaves a stale CLI install
// record. For Codex and Copilot the plugin is the one their own config records
// (see DatabricksPluginConfigured), which follows the agent's home (CODEX_HOME,
// COPILOT_HOME) and covers one installed with the agent's own CLI. The CLI
// install record (pluginRecorded) is machine-wide, not tied to that home, so a
// fresh or isolated agent home would inherit another home's install from it; it
// is consulted only when the agent's own records cannot be read, so that an
// unknown answer does not prompt for an install the agent may already have. The
// shared skills store is not consulted: it cannot attribute skills.
// The install hint uses it too, so Claude Code is hinted exactly when it loads
// no Databricks tooling.
func (a *Agent) DatabricksTooling(ctx context.Context, pluginRecorded func() bool) Tooling {
	cwd := workingDir()
	switch {
	case a.pluginInstalls != nil:
		if active, _ := a.DatabricksPluginActiveIn(ctx, cwd); active {
			return ToolingPlugin
		}
	case a.Plugin != nil:
		if a.PluginConfiguredOrRecorded(ctx, pluginRecorded) {
			return ToolingPlugin
		}
	}
	if _, found := a.databricksSkillsRoot(ctx, cwd); found {
		return ToolingSkills
	}
	return ToolingNone
}

// SkillsRoot is where an agent loads Databricks skills from.
type SkillsRoot struct {
	// Global is true when the skills are in the agent's own skills directory
	// (SkillsDir).
	Global bool
	// ProjectRoot is, when Global is false, the directory whose project skills
	// directory (ProjectSkillsDir) has them. It is resolved (see resolvePath).
	ProjectRoot string
	// Dir is the agent's skills directory that has them: SkillsDir, or
	// ProjectSkillsDir of ProjectRoot.
	Dir string
}

// DatabricksSkillsRoot reports where DatabricksTooling finds this agent's
// Databricks skills, and false when it finds none. The agent's own skills
// directory comes first, then the nearest of the working directory and its
// parents up to the repository root (see projectDirs).
func (a *Agent) DatabricksSkillsRoot(ctx context.Context) (SkillsRoot, bool) {
	return a.databricksSkillsRoot(ctx, workingDir())
}

// databricksSkillsRoot is DatabricksSkillsRoot for a resolved cwd; "" skips the
// project lookup.
func (a *Agent) databricksSkillsRoot(ctx context.Context, cwd string) (SkillsRoot, bool) {
	if dir, err := a.SkillsDir(ctx); err == nil && HasDatabricksSkillsIn(dir) {
		return SkillsRoot{Global: true, Dir: dir}, true
	}
	if a.SupportsProjectSkills && cwd != "" {
		for _, dir := range projectDirs(cwd) {
			if skillsDir := a.ProjectSkillsDir(dir); HasDatabricksSkillsIn(skillsDir) {
				return SkillsRoot{ProjectRoot: dir, Dir: skillsDir}, true
			}
		}
	}
	return SkillsRoot{}, false
}

// workingDir returns the resolved working directory (see resolvePath), or ""
// when it is unknown, which skips the project lookups.
func workingDir() string {
	wd, err := os.Getwd()
	if err != nil {
		return ""
	}
	return resolvePath(wd)
}

// PluginConfiguredOrRecorded reports whether an agent without a plugin manifest
// reader has the plugin: the one its own config records, or, only when that
// config cannot be read, the one the CLI install state records.
func (a *Agent) PluginConfiguredOrRecorded(ctx context.Context, pluginRecorded func() bool) bool {
	configured, err := a.DatabricksPluginConfigured(ctx)
	return configured || (err != nil && pluginRecorded())
}

// noRecordedPlugin is the pluginRecorded argument to DatabricksTooling for
// callers that don't consult the CLI install record.
func noRecordedPlugin() bool { return false }

// projectDirs returns cwd and each of its parents up to the repository root,
// the nearest directory holding .git (a file in a git worktree, so the walk
// stops at the worktree root). Claude Code loads project skills the same way,
// so an agent started at the repository root still has them when the CLI runs
// in a subdirectory: https://code.claude.com/docs/en/skills ("in every parent
// directory up to the repository root"; up to the worktree root in a linked
// worktree). Outside a repository only cwd is returned. cwd must be
// resolved (see resolvePath), so a working directory reached through a symlink
// walks the parents of the directory it points to.
func projectDirs(cwd string) []string {
	dirs := []string{cwd}
	root, err := folders.FindDirWithLeaf(cwd, ".git")
	if err != nil {
		return dirs
	}
	for dir := cwd; dir != root; {
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
		dirs = append(dirs, dir)
	}
	return dirs
}
