package internal

import (
	"slices"

	"github.com/databricks/cli/libs/testserver"
)

// HostEnvVars are the variables of the host's environment that would change what the CLI does or
// prints in a test, so TestAccept and TestInvariant both start without them.
var HostEnvVars = slices.Concat(
	// Unset AI-agent detection env vars so the SDK's user-agent does not
	// pick up the host's agent. Setting these to "" via test.toml is not
	// enough: the SDK (since v0.132.0) treats empty values as a truthy
	// signal because os.LookupEnv reports them as present.
	// Keep this list in sync with listKnownAgents() in
	// github.com/databricks/databricks-sdk-go/useragent/agent.go and
	// listKnownMetaHarnesses() in useragent/meta_harness.go,
	// plus the AGENT and AI_AGENT generic fallbacks and the CLI's own
	// AIDEVKIT_HOME detection override.
	[]string{
		"AGENT",
		"AI_AGENT",
		"AIDEVKIT_HOME",
		"AMP_CURRENT_THREAD_ID",
		"ANTIGRAVITY_AGENT",
		"AUGMENT_AGENT",
		"CLAUDECODE",
		"CLINE_ACTIVE",
		"CODEX_CI",
		"COPILOT_CLI",
		"CURSOR_AGENT",
		"GEMINI_CLI",
		"GOOSE_TERMINAL",
		"KIRO",
		"OMNIGENT",
		"OPENCLAW_SHELL",
		"OPENCODE",
		"PI_CODING_AGENT",
		"VSCODE_AGENT",
		"WINDSURF_AGENT",
	},

	// Claude Code sets this in the commands it runs; it enables the native
	// <claude-code-hint> line, so a host Claude Code session must not leak it.
	[]string{"CLAUDE_CODE_CHILD_SESSION"},

	// A host opt-out of the automatic installation of Databricks AI tools also
	// silences the install hint for coding agents, which many tests print.
	[]string{"DATABRICKS_AITOOLS_AUTO_INSTALL"},

	// environments setup-local follows uv's UV_PROJECT_ENVIRONMENT, so a value
	// from the host shell would move the venv the localenv tests expect.
	[]string{"UV_PROJECT_ENVIRONMENT"},

	// Agent skills set DATABRICKS_SKILLS_INVOKED (experimental skill tracking),
	// so a host value would add skill/ pairs to recorded user agents.
	[]string{"DATABRICKS_SKILLS_INVOKED"},

	// A host DATABRICKS_CLI_DISABLE_AGENT_FEATURES would hide the expected hints.
	[]string{"DATABRICKS_CLI_DISABLE_AGENT_FEATURES"},

	// DATABRICKS_NOT_AN_AGENT hides the calling agent from the CLI. A host value would drop the nudges
	// that the goldens expect, so the acceptance run starts without it.
	[]string{"DATABRICKS_NOT_AN_AGENT"},

	// DBR notebooks force color output, which the goldens assume is off.
	[]string{"CLICOLOR", "CLICOLOR_FORCE", "FORCE_COLOR"},

	// The developer's terminal and the CI provider would change what commands
	// print: termenv reads the color and terminal variables to pick a color
	// profile, Bubble Tea reads WT_SESSION and TERM_PROGRAM, and the SDK's user
	// agent and the agent hints read the CI providers (useragent/cicd.go). A test
	// that needs one sets it in test.toml, or with ptytest --env.
	[]string{
		"COLORTERM", "COLORFGBG", "NO_COLOR", "TERM_PROGRAM", "WT_SESSION",
		"GOOGLE_CLOUD_SHELL", "ConEmuANSI", "ANSICON", "ANSICON_VER",
		"CI", "GITHUB_ACTIONS", "GITLAB_CI", "JENKINS_URL", "TF_BUILD", "CIRCLECI", "TRAVIS",
		"BITBUCKET_BUILD_NUMBER", "PROJECT_ID", "BUILD_ID", "PROJECT_NUMBER", "LOCATION",
		"CODEBUILD_BUILD_ARN", "TFC_RUN_ID",
	},
)

// LocalResourceIDs maps the variables tests read the ids of the test server's built-in resources
// from to those ids. A local run sets each one the environment doesn't.
var LocalResourceIDs = map[string]string{
	"TEST_DEFAULT_WAREHOUSE_ID": testserver.TestDefaultWarehouseId,
	"TEST_DEFAULT_CLUSTER_ID":   testserver.TestDefaultClusterId,
	"TEST_INSTANCE_POOL_ID":     testserver.TestDefaultInstancePoolId,
	"TEST_SANDBOX_ID":           testserver.TestDefaultSandboxId,
}
