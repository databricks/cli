package installer

import (
	"context"

	"github.com/databricks/cli/libs/aitools/agents"
	"github.com/databricks/databricks-sdk-go/useragent"
)

// aiToolsUserAgentKey is the user-agent key for the Databricks AI Tools
// dimension. Each installed tool contributes an "<key>/<tool>_<version>" pair.
const aiToolsUserAgentKey = "aitools"

// aiDevKitUserAgentKey is the user-agent key for the ai-dev-kit toolkit
// (github.com/databricks-solutions/ai-dev-kit). Its skills have been subsumed
// into databricks-agent-skills, but we track ai-dev-kit installs separately.
const aiDevKitUserAgentKey = "aidevkit"

// callingAgentToolingUserAgentKey is the user-agent key for the Databricks AI
// tooling of the agent calling the CLI, read from that agent's own locations
// (see agents.Agent.DatabricksTooling). Paired with the SDK's agent/<name> key
// it gives a per-calling-agent install rate, which the aitools/ pairs cannot:
// they report plugins of every tool on the machine.
const callingAgentToolingUserAgentKey = "aitools-agent"

// callingAgentSkillsUserAgentKey is the user-agent key for the release of the
// raw Databricks skills the calling agent loads, sent with aitools-agent/skills
// only, so skills freshness can be measured for agents without the plugin.
// Plugin users report their release in the aitools/ pairs.
const callingAgentSkillsUserAgentKey = "aitools-skills"

// WithAiToolsInUserAgent adds one aitools/<tool>_<version> pair to the user
// agent for each coding tool that has the Databricks plugin installed, e.g.
// "aitools/claude-code_0.2.9 aitools/codex_0.2.9". Nothing is added when no tool
// has it installed. Versions come from InstalledTools (each tool's own plugin
// manifest, falling back to the CLI install state).
func WithAiToolsInUserAgent(ctx context.Context) context.Context {
	// Each tool appends one aitools/<tool>_<version> pair to the same context;
	// these accumulate, so this is not the accidental context nesting fatcontext
	// flags.
	for _, tool := range InstalledTools(ctx) {
		ctx = useragent.InContext(ctx, aiToolsUserAgentKey, tool) //nolint:fatcontext
	}
	return ctx
}

// WithAiDevKitInUserAgent adds an "aidevkit/<version>" pair to the user agent
// when the ai-dev-kit toolkit is installed (project scope preferred, else the
// global $AIDEVKIT_HOME/~/.ai-dev-kit marker), e.g. "aidevkit/1.2.3". Nothing is
// added when it is not installed. An installed marker with an unreadable version
// emits "aidevkit/unknown" so adoption is still counted.
func WithAiDevKitInUserAgent(ctx context.Context) context.Context {
	version, ok := AiDevKitVersion(ctx)
	if !ok {
		return ctx
	}
	if version == "" {
		version = "unknown"
	}
	return useragent.InContext(ctx, aiDevKitUserAgentKey, version)
}

// WithCallingAgentToolingInUserAgent adds "aitools-agent/<plugin|skills|none>"
// for the registry agent calling the CLI, and with skills also
// "aitools-skills/<release>" (see callingAgentSkillsRelease). Nothing is added
// when no agent is detected, several are, or the CLI cannot install into the
// agent.
func WithCallingAgentToolingInUserAgent(ctx context.Context) context.Context {
	a := agents.CallingAgent()
	if a == nil {
		return ctx
	}
	// Only the global state is read for the plugin record: the CLI installs
	// plugins in project scope only for agents with SupportsProjectPlugin (see
	// mapAgentScope in cmd/aitools), and those have a manifest reader. The
	// skills release is read from the state of the scope the skills matched.
	tooling := a.DatabricksTooling(ctx, func() bool { return PluginRecorded(ctx, ScopeGlobal, a.Name) })
	ctx = useragent.InContext(ctx, callingAgentToolingUserAgentKey, tooling.String())
	if tooling == agents.ToolingSkills {
		ctx = useragent.InContext(ctx, callingAgentSkillsUserAgentKey, callingAgentSkillsRelease(ctx, a))
	}
	return ctx
}

// callingAgentSkillsRelease returns the skills release, without the "v", that
// the CLI install state records where agent a loads its Databricks skills
// from: the global state for the agent's own skills directory, the project
// state of the matched project root otherwise. It is "unknown" when no state
// there records a skills release, or when none of the agent's skills there is
// one that install wrote (see HasOwnSkillsIn), for example when they were
// placed by hand next to a state written for another agent. RecordedSkillsRelease
// returns only a canonical semver, so the value is always one the user agent
// accepts.
func callingAgentSkillsRelease(ctx context.Context, a *agents.Agent) string {
	root, found := a.DatabricksSkillsRoot(ctx)
	if !found {
		return "unknown"
	}
	dir := projectSkillsDirAt(root.ProjectRoot)
	if root.Global {
		var err error
		dir, err = GlobalSkillsDir(ctx)
		if err != nil {
			return "unknown"
		}
	}
	state := loadStateForDetect(ctx, dir)
	release := RecordedSkillsRelease(state)
	if release == "" || !HasOwnSkillsIn(root.Dir, dir, state) {
		return "unknown"
	}
	return DisplaySkillsVersion(release)
}
