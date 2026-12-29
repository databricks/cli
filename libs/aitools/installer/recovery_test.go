package installer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"

	"charm.land/huh/v2"
	"github.com/databricks/cli/libs/aitools/agents"
	"github.com/databricks/cli/libs/clicompat"
	"github.com/databricks/cli/libs/telemetry/protos"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestInstallRecovery(t *testing.T) {
	engineTestEnv(t)
	t.Setenv("DATABRICKS_SKILLS_BASE_URL", "")
	t.Setenv("DATABRICKS_SKILLS_REF", "")
	tests := []struct {
		name string
		err  error
		want string
	}{
		{
			name: "release lookup rate limited",
			err:  fmt.Errorf("resolve latest skills release: %w", &FetchError{Stage: FetchStageRelease, StatusCode: http.StatusForbidden, RateLimited: true, Err: errors.New("HTTP 403 fetching latest skills release")}),
			want: "raw.githubusercontent.com rate-limited the lookup of the latest Databricks skills release. Wait a few minutes and re-run 'databricks aitools install', or skip the lookup by setting DATABRICKS_SKILLS_REF to a release tag from https://github.com/databricks/databricks-agent-skills/releases.",
		},
		{
			name: "release lookup denied without rate-limit evidence",
			err:  &FetchError{Stage: FetchStageRelease, StatusCode: http.StatusForbidden, Err: errors.New("HTTP 403 fetching latest skills release")},
			want: "Could not look up the latest Databricks skills release on raw.githubusercontent.com. Wait a few minutes and re-run 'databricks aitools install', or skip the lookup by setting DATABRICKS_SKILLS_REF to a release tag from https://github.com/databricks/databricks-agent-skills/releases.",
		},
		{
			name: "release lookup network error",
			err:  &FetchError{Stage: FetchStageRelease, Err: dnsError},
			want: "Could not look up the latest Databricks skills release on raw.githubusercontent.com. Wait a few minutes and re-run 'databricks aitools install', or skip the lookup by setting DATABRICKS_SKILLS_REF to a release tag from https://github.com/databricks/databricks-agent-skills/releases.",
		},
		{
			name: "manifest fetch server error",
			err:  &FetchError{Stage: FetchStageManifest, StatusCode: http.StatusServiceUnavailable, Err: errors.New("failed to fetch manifest: HTTP 503")},
			want: "raw.githubusercontent.com returned HTTP 503, a server-side error. Wait a few minutes and re-run 'databricks aitools install'.",
		},
		{
			name: "manifest fetch refused without rate-limit evidence",
			err:  &FetchError{Stage: FetchStageManifest, StatusCode: http.StatusForbidden, Err: errors.New("failed to fetch manifest: HTTP 403")},
			want: "raw.githubusercontent.com refused the download (HTTP 403). A proxy or access policy may block it; ask your network admin to allow raw.githubusercontent.com, then re-run 'databricks aitools install'.",
		},
		{
			name: "manifest fetch rate limited",
			err:  &FetchError{Stage: FetchStageManifest, StatusCode: http.StatusTooManyRequests, RateLimited: true, Err: errors.New("failed to fetch manifest: HTTP 429")},
			want: "raw.githubusercontent.com rate-limited the download (HTTP 429). Wait a few minutes and re-run 'databricks aitools install'.",
		},
		{
			name: "manifest is not JSON",
			err:  &FetchError{Stage: FetchStageManifest, StatusCode: http.StatusOK, Err: fmt.Errorf("failed to parse manifest: %w", &json.SyntaxError{})},
			want: "raw.githubusercontent.com answered with something that is not a skills manifest (a proxy or captive portal page, or a broken mirror). Check what this machine gets from raw.githubusercontent.com, then re-run 'databricks aitools install'.",
		},
		{
			name: "manifest names a path outside the skills directory",
			err:  fmt.Errorf("%w: skill %q lists file %q", ErrUnsafeManifestPath, "databricks-core", "../../.bashrc"),
			want: "No skill files were written. Set DATABRICKS_SKILLS_REF to an earlier release tag from " + skillsReleasesURL + " and re-run 'databricks aitools install', and report the manifest from raw.githubusercontent.com at " + cliIssuesURL + ".",
		},
		{
			name: "named skill is not portable",
			err:  &SkillError{Skill: "Databricks_Core", Reason: ReasonUnportableSkill, Detail: "cannot be installed"},
			want: "No skill files were written. Set DATABRICKS_SKILLS_REF to an earlier release tag from " + skillsReleasesURL + " and re-run 'databricks aitools install', and report the manifest from raw.githubusercontent.com at " + cliIssuesURL + ".",
		},
		{
			name: "manifest fetch without a response",
			err:  &FetchError{Stage: FetchStageManifest, Err: fmt.Errorf("failed to fetch manifest: %w", dnsError)},
			want: "Could not download Databricks skills from raw.githubusercontent.com. Check that this machine can reach it (set HTTPS_PROXY if you use a proxy), then re-run 'databricks aitools install'.",
		},
		{
			name: "body read failure after HTTP 200 is a network failure",
			err:  &FetchError{Stage: FetchStageFile, StatusCode: http.StatusOK, Err: fmt.Errorf("failed to read response: %w", io.ErrUnexpectedEOF)},
			want: "Could not download Databricks skills from raw.githubusercontent.com. Check that this machine can reach it (set HTTPS_PROXY if you use a proxy), then re-run 'databricks aitools install'.",
		},
		{
			name: "manifest missing at the cli-compat pin",
			err:  &FetchError{Stage: FetchStageManifest, StatusCode: http.StatusNotFound, Err: fmt.Errorf("skills manifest at databricks-agent-skills@v9: %w", clicompat.ErrNotFound)},
			want: "The skills release this CLI selected is missing. Set DATABRICKS_SKILLS_REF to a release tag from https://github.com/databricks/databricks-agent-skills/releases and re-run 'databricks aitools install', and report it at https://github.com/databricks/cli/issues.",
		},
		{
			name: "skill file fetch",
			err:  fmt.Errorf("failed to fetch skills/x/SKILL.md at v1: %w", &FetchError{Stage: FetchStageFile, StatusCode: http.StatusNotFound, Err: errors.New("HTTP 404")}),
			want: "raw.githubusercontent.com returned HTTP 404. Re-run 'databricks aitools install --debug' to see details, and report it at https://github.com/databricks/cli/issues.",
		},
		{
			name: "corrupt state file",
			err:  fmt.Errorf("failed to load install state: %w", &StateError{Path: filepath.FromSlash("/home/u/.databricks/aitools/skills/.state.json"), Err: errors.New("failed to parse state file")}),
			want: "Move the install state file /home/u/.databricks/aitools/skills/.state.json aside (for example, rename it to .state.json.bak), then re-run 'databricks aitools install'.",
		},
		{
			name: "unreadable state file keeps the permission step",
			err:  fmt.Errorf("failed to load install state: %w", fmt.Errorf("failed to read state file: %w", &fs.PathError{Op: "open", Path: filepath.FromSlash("/home/u/.databricks/aitools/skills/.state.json"), Err: fs.ErrPermission})),
			want: "Check that you own /home/u/.databricks/aitools/skills/.state.json and can write to it (an earlier run with sudo can leave it owned by root), then re-run 'databricks aitools install'.",
		},
		{
			name: "permission denied",
			err:  fmt.Errorf("failed to create skills directory: %w", &fs.PathError{Op: "mkdir", Path: filepath.FromSlash("/home/u/.databricks/aitools"), Err: fs.ErrPermission}),
			want: "Check that you own /home/u/.databricks/aitools and can write to it (an earlier run with sudo can leave it owned by root), then re-run 'databricks aitools install'.",
		},
		{
			name: "permission denied on a rename names its destination",
			err:  fmt.Errorf("failed to move skill into place: %w", &os.LinkError{Op: "rename", Old: filepath.FromSlash("/home/u/.tmp/x"), New: filepath.FromSlash("/home/u/.databricks/aitools/skills/x"), Err: fs.ErrPermission}),
			want: "Check that you own /home/u/.databricks/aitools/skills/x and can write to it (an earlier run with sudo can leave it owned by root), then re-run 'databricks aitools install'.",
		},
		{
			name: "permission denied without a path",
			err:  os.NewSyscallError("open", syscall.EACCES),
			want: "Check that you own the directories the install writes to and can write to them (an earlier run with sudo can leave them owned by root), then re-run 'databricks aitools install'.",
		},
		{
			name: "prompt aborted",
			err:  huh.ErrUserAborted,
			want: "To install without prompts, name the scope and agents, for example: databricks aitools install --scope=global --agents=<name>",
		},
		{
			name: "nothing selected in picker",
			err:  ErrNoAgentsSelected,
			want: "To install without prompts, name the scope and agents, for example: databricks aitools install --scope=global --agents=<name>",
		},
		{
			name: "terminal that cannot be opened is a prompt failure, not a permission problem",
			err:  WithErrorCategory(&fs.PathError{Op: "open", Path: "/dev/tty", Err: fs.ErrPermission}, protos.AitoolsErrorCategoryPromptFailed),
			want: "To install without prompts, name the scope and agents, for example: databricks aitools install --scope=global --agents=<name>",
		},
		{
			name: "skill not found",
			err:  &SkillError{Skill: "x", Reason: ReasonSkillNotFound, Detail: "not found"},
			want: "Run 'databricks aitools list' to see the available skills.",
		},
		{
			name: "experimental skill already names the flag",
			err:  &SkillError{Skill: "x", Reason: ReasonExperimentalSkill, Detail: "is experimental; use --experimental to install"},
			want: "",
		},
		{
			name: "interrupted command gets no step",
			err:  &FetchError{Stage: FetchStageManifest, Err: fmt.Errorf("failed to fetch manifest: %w", context.Canceled)},
			want: "",
		},
		{
			name: "refused downgrade already says what to do",
			err:  &RefusedError{Err: errors.New("refusing to downgrade skills from 0.3.0 to 0.2.0; ... set DATABRICKS_SKILLS_REF=v0.2.0 to select this version explicitly")},
			want: "",
		},
		{
			name: "legacy install guard already says what to do",
			err:  &RefusedError{Err: errors.New("legacy install detected without state tracking; run 'databricks aitools install' (without a skill name) first to rebuild state")},
			want: "",
		},
		{
			name: "per-agent failures carry their own steps",
			err:  &AgentErrors{Err: errors.New("Cursor: does not support project-scoped skills")},
			want: "",
		},
		{
			name: "no agent set up, each agent's step is printed above",
			err:  &AgentErrors{Err: ErrNoAgentSetUp},
			want: "",
		},
		{
			name: "dump wrote no skill",
			err:  ErrNoSkillsResolved,
			want: "No skill in this release can be installed by this CLI. Re-run 'databricks aitools install --debug' to see why each skill was skipped. To include experimental skills, add --experimental.",
		},
		{
			name: "unknown error",
			err:  errors.New("boom"),
			want: "Re-run 'databricks aitools install --debug' to see details. If it keeps failing, report it at https://github.com/databricks/cli/issues.",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, InstallRecovery(t.Context(), InstallInvocation{}, tc.err))
		})
	}
}

func TestMoveRecovery(t *testing.T) {
	engineTestEnv(t)
	dest := filepath.FromSlash("/home/u/.databricks/aitools/skills/x")
	moveErr := func(err error) error {
		return &MoveIntoPlaceError{Err: fmt.Errorf("failed to move skill into place: %w", err)}
	}
	permission := moveErr(&os.LinkError{Op: "rename", Old: filepath.FromSlash("/home/u/.tmp/x"), New: dest, Err: fs.ErrPermission})
	busy := moveErr(&os.LinkError{Op: "rename", Old: filepath.FromSlash("/home/u/.tmp/x"), New: dest, Err: syscall.EBUSY})
	inv := InstallInvocation{}

	assert.Equal(t,
		"Another program, such as antivirus or search indexing, may have had files in /home/u/.databricks/aitools/skills/x open. Wait a few seconds, then re-run "+RerunPhrase("windows", inv)+".",
		moveRecovery("windows", inv, permission))
	assert.Equal(t,
		"Another program, such as antivirus or search indexing, may have had the skill files open. Wait a few seconds, then re-run "+RerunPhrase("windows", inv)+".",
		moveRecovery("windows", inv, moveErr(errors.New("rename failed"))))
	assert.Equal(t, permissionRecovery(inv, permission), moveRecovery("linux", inv, permission))
	assert.Equal(t, filesystemRecovery(inv, busy), moveRecovery("linux", inv, busy))
	assert.Equal(t, moveRecovery(runtime.GOOS, inv, permission), InstallRecovery(t.Context(), inv, permission))
	assert.Equal(t, moveRecovery(runtime.GOOS, inv, busy), InstallRecovery(t.Context(), inv, busy))
}

func TestPluginFailureText(t *testing.T) {
	engineTestEnv(t)
	var deps Deps
	t.Setenv("PATH", t.TempDir())
	stubPluginAlreadyInstalled(&deps, false)
	claude := testPluginAgent(agents.NameClaudeCode, "Claude Code", "claude")
	claude.Plugin.Source = "anthropics/claude-plugins-official"
	claude.Plugin.Marketplace = "claude-plugins-official"
	item := AgentPlanItem{Agent: claude, Delivery: DeliveryPlugin, Scope: AgentScopeUser}
	inv := InstallInvocation{Scope: ScopeGlobal, Agents: agents.NameClaudeCode}
	const rerun = "databricks aitools install --scope=global --agents=claude-code"

	tests := []struct {
		name         string
		err          error
		wantReason   string
		wantRecovery string
	}{
		{
			name:         "cli not on path",
			err:          &BlockedError{Agent: claude.Name, Reason: ReasonCLINotOnPath, Detail: `could not resolve claude on PATH: exec: "claude": executable file not found in $PATH`},
			wantReason:   "'claude' is not on PATH",
			wantRecovery: "Install or update the Claude Code CLI so 'claude' is on PATH, then re-run '" + rerun + "'. Or install skill files instead: " + rerun + " --skills-only",
		},
		{
			name:         "install failed",
			err:          &BlockedError{Agent: claude.Name, Reason: ReasonInstallFailed, Detail: "fatal: unable to access github.com"},
			wantReason:   "'claude plugin' failed: fatal: unable to access github.com",
			wantRecovery: "Run 'claude plugin marketplace add anthropics/claude-plugins-official', then 'claude plugin marketplace update claude-plugins-official', then 'claude plugin install databricks@claude-plugins-official --scope user' to see the full error. Once they succeed, re-run '" + rerun + "' so the CLI records the plugin. Or install skill files instead: " + rerun + " --skills-only",
		},
		{
			name:         "timed out",
			err:          &BlockedError{Agent: claude.Name, Reason: ReasonCLINotOnPath, Detail: "timed out after 20s", TimedOut: true},
			wantReason:   "'claude plugin' timed out after 20s",
			wantRecovery: "Re-run '" + rerun + "' (an agent CLI's first start can be slow), or install skill files instead: " + rerun + " --skills-only",
		},
		{
			name:         "windows shim exited with an error",
			err:          &BlockedError{Agent: claude.Name, Reason: ReasonShimExitedWithError, Detail: "printed its plugin help but exited with an error (exit status 1): node: bad option; to see the error and exit code, run ..."},
			wantReason:   "'claude plugin --help' printed its plugin help but exited with an error (exit status 1): node: bad option; to see the error and exit code, run ...",
			wantRecovery: "Once it exits with 0, re-run '" + rerun + "'. Or install skill files instead: " + rerun + " --skills-only",
		},
		{
			name:         "untyped error",
			err:          errors.New("boom"),
			wantReason:   "boom",
			wantRecovery: "Re-run '" + rerun + " --debug' to see details, or install skill files instead: " + rerun + " --skills-only",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			reason, recovery := pluginFailureText(t.Context(), deps, inv, item, tc.err)
			assert.Equal(t, tc.wantReason, reason)
			assert.Equal(t, tc.wantRecovery, recovery)
		})
	}
}

func TestPluginFailureTextCLIWithoutPluginCommand(t *testing.T) {
	engineTestEnv(t)
	var deps Deps
	fakeBinsOnPath(t, "claude")
	stubPluginAlreadyInstalled(&deps, false)
	claude := testPluginAgent(agents.NameClaudeCode, "Claude Code", "claude")
	err := &BlockedError{Agent: claude.Name, Reason: ReasonCLINotOnPath, Detail: "unknown command 'plugin'"}

	reason, recovery := pluginFailureText(t.Context(), deps, InstallInvocation{Scope: ScopeGlobal}, AgentPlanItem{Agent: claude}, err)
	assert.Equal(t, "'claude plugin' is not available (unknown command 'plugin')", reason)
	// The CLI is already on PATH, so the step asks for a version with plugins.
	assert.Equal(t, "Update the Claude Code CLI to a version with the 'claude plugin' command, then re-run 'databricks aitools install --scope=global --agents=claude-code'. Or install skill files instead: databricks aitools install --scope=global --agents=claude-code --skills-only", recovery)
}

// An agent that already has the plugin is skipped under --skills-only, so the
// skill files alternative starts with removing the plugin.
func TestPluginFailureTextForAgentWithPlugin(t *testing.T) {
	engineTestEnv(t)
	var deps Deps
	fakeBinsOnPath(t, "claude")
	stubPluginAlreadyInstalled(&deps, true)
	claude := testPluginAgent(agents.NameClaudeCode, "Claude Code", "claude")
	item := AgentPlanItem{Agent: claude, Delivery: DeliveryPlugin, Scope: AgentScopeUser}
	inv := InstallInvocation{Scope: ScopeGlobal, Agents: agents.NameClaudeCode}

	_, recovery := pluginFailureText(t.Context(), deps, inv, item, errors.New("boom"))
	assert.Equal(t, "Re-run 'databricks aitools install --scope=global --agents=claude-code --debug' to see details, or install skill files instead: remove the plugin first with 'databricks aitools uninstall --scope=global --agents=claude-code', then run: databricks aitools install --scope=global --agents=claude-code --skills-only", recovery)
}

func TestPluginFailureTextKeepsTheRunsFlags(t *testing.T) {
	engineTestEnv(t)
	var deps Deps
	// The fallback after a plugin failure must not drop --experimental or
	// --output json, and must name only the failed agent.
	t.Setenv("PATH", t.TempDir())
	stubPluginAlreadyInstalled(&deps, false)
	claude := testPluginAgent(agents.NameClaudeCode, "Claude Code", "claude")
	item := AgentPlanItem{Agent: claude, Delivery: DeliveryPlugin, Scope: AgentScopeUser}
	inv := InstallInvocation{Scope: ScopeGlobal, Agents: "claude-code,codex", Experimental: true, JsonOutput: true}

	_, recovery := pluginFailureText(t.Context(), deps, inv, item, &BlockedError{Agent: claude.Name, Reason: ReasonCLINotOnPath, Detail: "not found"})
	assert.Equal(t, "Install or update the Claude Code CLI so 'claude' is on PATH, then re-run 'databricks aitools install --scope=global --agents=claude-code --experimental --output json'. Or install skill files instead: databricks aitools install --scope=global --agents=claude-code --skills-only --experimental --output json", recovery)
}

func TestRecoveryAsksToRepeatTheCommandForAValueThatCannotBePrinted(t *testing.T) {
	engineTestEnv(t)
	t.Setenv("DATABRICKS_SKILLS_BASE_URL", "")
	inv := InstallInvocation{Scope: ScopeGlobal, SkillsOnly: true, Skills: "a\nb"}
	err := &FetchError{Stage: FetchStageManifest, Err: dnsError}
	assert.Equal(t, "Could not download Databricks skills from raw.githubusercontent.com. Check that this machine can reach it (set HTTPS_PROXY if you use a proxy), then re-run your original install command.", InstallRecovery(t.Context(), inv, err))
	assert.Equal(t, "Re-run your original install command with --debug to see details. If it keeps failing, report it at https://github.com/databricks/cli/issues.", InstallRecovery(t.Context(), inv, errors.New("boom")))

	cursor := agents.ByName(agents.NameCursor)
	assert.Equal(t, "To set up Cursor in the global scope, run: your original install command with --scope=global --agents=cursor", skipRecovery(inv, AgentPlanItem{Agent: cursor, Delivery: DeliverySkip}))
}

func TestRecoveryCommandsKeepTheProjectScope(t *testing.T) {
	engineTestEnv(t)
	var deps Deps
	// A project-scoped run must not be told to run a command that defaults to
	// the global scope or to every detected agent.
	t.Setenv("PATH", t.TempDir())
	stubPluginAlreadyInstalled(&deps, false)
	claude := testPluginAgent(agents.NameClaudeCode, "Claude Code", "claude")
	item := AgentPlanItem{Agent: claude, Delivery: DeliveryPlugin, Scope: agentScopeProject}
	inv := InstallInvocation{Scope: ScopeProject}
	const want = "databricks aitools install --scope=project --agents=claude-code"

	notOnPath := &BlockedError{Agent: claude.Name, Reason: ReasonCLINotOnPath, Detail: "not found"}
	_, recovery := pluginFailureText(t.Context(), deps, inv, item, notOnPath)
	assert.Equal(t, "Install or update the Claude Code CLI so 'claude' is on PATH, then re-run '"+want+"'. Or install skill files instead: "+want+" --skills-only", recovery)
	assert.Contains(t, skillsFallbackText(inv, item), "run '"+want+"'.")
	assert.Contains(t, pluginKeptText(inv, item), "run '"+want+"'.")

	timedOut := &BlockedError{Agent: claude.Name, Reason: ReasonCLINotOnPath, Detail: "timed out after 20s", TimedOut: true}
	_, recovery = pluginFailureText(t.Context(), deps, inv, item, timedOut)
	assert.Equal(t, "Re-run '"+want+"' (an agent CLI's first start can be slow), or install skill files instead: "+want+" --skills-only", recovery)

	failed := &BlockedError{Agent: claude.Name, Reason: ReasonInstallFailed, Detail: "boom"}
	_, recovery = pluginFailureText(t.Context(), deps, inv, item, failed)
	assert.Contains(t, recovery, "'claude plugin install databricks@databricks-agent-skills --scope project'")
	assert.Contains(t, recovery, want+" --skills-only")
}

func TestRenderInstallCommandQuotesUserInput(t *testing.T) {
	engineTestEnv(t)
	tests := []struct {
		goos string
		inv  InstallInvocation
		want string
	}{
		{"linux", InstallInvocation{Path: "/tmp/out"}, "databricks aitools install --path=/tmp/out"},
		{"darwin", InstallInvocation{Path: "/tmp/my dir"}, "databricks aitools install --path='/tmp/my dir'"},
		{"linux", InstallInvocation{Path: "/tmp/it's"}, `databricks aitools install --path='/tmp/it'\''s'`},
		// Single quotes keep every POSIX shell character literal.
		{"linux", InstallInvocation{Path: "/tmp/$(id)"}, "databricks aitools install --path='/tmp/$(id)'"},
		{"linux", InstallInvocation{Path: "/tmp/a`id`!%\"b"}, "databricks aitools install --path='/tmp/a`id`!%\"b'"},
		// A Windows path is printed with forward slashes: Windows accepts them,
		// and Git Bash would drop backslashes. A trailing one needs no doubling.
		{"windows", InstallInvocation{Path: `C:\Users\me\out`}, `databricks aitools install --path=C:/Users/me/out`},
		{"windows", InstallInvocation{Path: `C:\Users\me\my out`}, `databricks aitools install --path="C:/Users/me/my out"`},
		{"windows", InstallInvocation{Path: `C:\Users\me\my out\`}, `databricks aitools install --path="C:/Users/me/my out/"`},

		// A skill name with a space stays one argument; normalized as install
		// parses the list, so "a, b" is one value too.
		{"linux", InstallInvocation{SkillsOnly: true, Skills: "databricks-jobs"}, "databricks aitools install --skills-only --skills=databricks-jobs"},
		{"linux", InstallInvocation{SkillsOnly: true, Skills: "data science, b"}, "databricks aitools install --skills-only --skills='data science,b'"},
		{"linux", InstallInvocation{SkillsOnly: true, Skills: "$(id)"}, "databricks aitools install --skills-only --skills='$(id)'"},
		{"windows", InstallInvocation{SkillsOnly: true, Skills: "data science, b"}, `databricks aitools install --skills-only --skills="data science,b"`},

		// A list of agents is one argument too: PowerShell splits at a bare comma.
		{"windows", InstallInvocation{Scope: ScopeGlobal, Agents: "claude-code,cursor", SkillsOnly: true, Skills: "a,b"}, `databricks aitools install --scope=global --agents="claude-code,cursor" --skills-only --skills="a,b"`},
		{"linux", InstallInvocation{Scope: ScopeGlobal, Agents: "claude-code,cursor"}, "databricks aitools install --scope=global --agents='claude-code,cursor'"},
		{"windows", InstallInvocation{Scope: ScopeGlobal, Agents: "cursor"}, "databricks aitools install --scope=global --agents=cursor"},

		{"linux", InstallInvocation{Scope: ScopeGlobal, Agents: "cursor", JsonOutput: true}, "databricks aitools install --scope=global --agents=cursor --output json"},
	}
	for _, tc := range tests {
		t.Run(tc.goos+" "+tc.want, func(t *testing.T) {
			got, ok := renderInstallCommand(tc.goos, tc.inv)
			assert.True(t, ok)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestRenderInstallCommandRejectsValuesThatDoNotPasteLiterally(t *testing.T) {
	engineTestEnv(t)
	tests := []struct {
		goos string
		inv  InstallInvocation
	}{
		// A line break ends the pasted command and runs what follows, in any shell.
		{"linux", InstallInvocation{SkillsOnly: true, Skills: "a\nrm -rf ~"}},
		{"darwin", InstallInvocation{Path: "/tmp/a\r\nb"}},
		{"windows", InstallInvocation{SkillsOnly: true, Skills: "a\r\ndel *"}},
		// PowerShell expands $ and ` inside double quotes, cmd.exe %VAR% and
		// !VAR!, and a double quote ends the string.
		{"windows", InstallInvocation{Path: `C:\$cache\skills`}},
		{"windows", InstallInvocation{SkillsOnly: true, Skills: "$(id)"}},
		{"windows", InstallInvocation{Path: "C:\\a`b"}},
		{"windows", InstallInvocation{Path: `C:\%TEMP%\skills`}},
		{"windows", InstallInvocation{Path: `C:\!TEMP!\skills`}},
		{"windows", InstallInvocation{Path: `C:\a"b`}},
	}
	for _, tc := range tests {
		t.Run(tc.goos+" "+tc.inv.Path+tc.inv.Skills, func(t *testing.T) {
			_, ok := renderInstallCommand(tc.goos, tc.inv)
			assert.False(t, ok)
			assert.Equal(t, "your original install command with --debug", RerunPhrase(tc.goos, tc.inv, "--debug"))
		})
	}
}

func TestSkipRecoveryForAgentWithPluginKeepsTheScope(t *testing.T) {
	engineTestEnv(t)
	claude := testPluginAgent(agents.NameClaudeCode, "Claude Code", "claude")
	inv := InstallInvocation{Scope: ScopeProject, Agents: "claude-code,cursor", SkillsOnly: true, Skills: "databricks-jobs"}
	it := AgentPlanItem{Agent: claude, Delivery: DeliverySkip, PluginRemoval: "remove the plugin first with 'databricks aitools uninstall --scope=project --agents=claude-code'"}
	assert.Equal(t, "To use skill files instead, remove the plugin first with 'databricks aitools uninstall --scope=project --agents=claude-code', then run: databricks aitools install --scope=project --agents=claude-code --skills-only --skills=databricks-jobs", skipRecovery(inv, it))
}

func TestSkipRecoveryForUserOnlyPluginKeepsTheProjectScopeForSkillFiles(t *testing.T) {
	engineTestEnv(t)
	var deps Deps
	// The Codex plugin is user-only, but Codex reads project skill files, so a
	// project install it skipped recovers with --skills-only in the same scope.
	fakeBinsOnPath(t, "codex")
	codex := agents.ByName(agents.NameCodex)
	plan := BuildPlan(t.Context(), deps, []*agents.Agent{codex}, ScopeProject, false, true)
	require.Len(t, plan, 1)
	assert.Equal(t, DeliverySkip, plan[0].Delivery)

	inv := InstallInvocation{Scope: ScopeProject, Agents: "codex", JsonOutput: true}
	assert.Equal(t, "To install skill files for Codex CLI in the project scope instead, run: databricks aitools install --scope=project --agents=codex --skills-only --output json", skipRecovery(inv, plan[0]))
}

func TestSkipRecoveryNamesOnlyTheAgentInTheGlobalScope(t *testing.T) {
	engineTestEnv(t)
	cursor := agents.ByName(agents.NameCursor)
	inv := InstallInvocation{Scope: ScopeProject, Agents: "claude-code,cursor", SkillsOnly: true, Experimental: true}
	assert.Equal(t, "To set up Cursor in the global scope, run: databricks aitools install --scope=global --agents=cursor --skills-only --experimental", skipRecovery(inv, AgentPlanItem{Agent: cursor, Delivery: DeliverySkip}))

	inv = InstallInvocation{Scope: ScopeProject, Agents: "copilot", JsonOutput: true}
	copilot := agents.ByName(agents.NameCopilot)
	assert.Equal(t, "To set up GitHub Copilot in the global scope, run: databricks aitools install --scope=global --agents=copilot --output json", skipRecovery(inv, AgentPlanItem{Agent: copilot, Delivery: DeliverySkip}))
}
