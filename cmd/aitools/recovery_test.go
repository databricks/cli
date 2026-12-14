package aitools

import (
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"syscall"
	"testing"

	"charm.land/huh/v2"
	"github.com/databricks/cli/libs/aitools/agents"
	"github.com/databricks/cli/libs/aitools/installer"
	"github.com/databricks/cli/libs/clicompat"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// dnsError is what a fetch that got no response wraps.
var dnsError = &net.OpError{Op: "dial", Net: "tcp", Err: &net.DNSError{Err: "no such host", Name: "raw.githubusercontent.com", IsNotFound: true}}

func TestNoSkillsWrittenRecoveryWithExperimental(t *testing.T) {
	// --experimental was already given, so the step does not suggest it again.
	inv := installer.InstallInvocation{Path: "dump", Experimental: true}
	assert.Equal(t, "No skill in this release can be installed by this CLI. Re-run 'databricks aitools install --path=dump --experimental --debug' to see why each skill was skipped.", installer.InstallRecovery(t.Context(), inv, installer.ErrNoSkillsResolved))
}

func TestWithRecoveryKeepsCauseAndAppendsStep(t *testing.T) {
	t.Setenv("DATABRICKS_SKILLS_BASE_URL", "")
	cause := &installer.FetchError{Stage: installer.FetchStageManifest, StatusCode: http.StatusBadGateway, Err: errors.New("failed to fetch manifest: HTTP 502")}
	err := installer.WithRecovery(t.Context(), installer.InstallInvocation{}, cause)

	assert.Equal(t, "failed to fetch manifest: HTTP 502\nraw.githubusercontent.com returned HTTP 502, a server-side error. Wait a few minutes and re-run 'databricks aitools install'", err.Error())
	_, ok := errors.AsType[*installer.FetchError](err)
	assert.True(t, ok, "classification must still see the cause")
	assert.NoError(t, installer.WithRecovery(t.Context(), installer.InstallInvocation{}, nil))
}

func TestFetchRecoveryNamesOverriddenHost(t *testing.T) {
	t.Setenv("DATABRICKS_SKILLS_BASE_URL", "https://mirror.example.test/skills")
	got := installer.InstallRecovery(t.Context(), installer.InstallInvocation{}, &installer.FetchError{Stage: installer.FetchStageManifest, Err: dnsError})
	assert.Contains(t, got, "Could not download Databricks skills from mirror.example.test.")
}

func TestReleaseLookupRecoveryNamesOverriddenHost(t *testing.T) {
	t.Setenv("DATABRICKS_SKILLS_BASE_URL", "https://mirror.example.test/skills")
	got := installer.InstallRecovery(t.Context(), installer.InstallInvocation{}, &installer.FetchError{Stage: installer.FetchStageRelease, Err: dnsError})
	assert.Contains(t, got, "Could not look up the latest Databricks skills release on mirror.example.test.")
}

func TestBuildInstallOutputIncludesRecovery(t *testing.T) {
	codex := testPluginAgent(agents.NameCodex, "Codex CLI", "codex")
	ctx := cmdio.MockDiscard(t.Context())
	inv := installer.InstallInvocation{Scope: installer.ScopeGlobal, Agents: agents.NameCodex, JsonOutput: true}
	out := buildInstallOutput(ctx, inv, installer.ScopeGlobal, []installer.AgentOutcome{{
		Agent:    codex,
		Delivery: installer.DeliveryPlugin,
		Status:   installer.OutcomeFailed,
		Message:  "codex: cli-not-on-path",
		Recovery: "Install the Codex CLI",
	}}, &installer.StateError{Path: filepath.FromSlash("/s/.state.json"), Err: errors.New("failed to parse state file")})

	require.Len(t, out.Agents, 1)
	assert.Equal(t, "Install the Codex CLI", out.Agents[0].Recovery)
	assert.Equal(t, "failed to parse state file", out.Error, "the message stays the raw cause")
	assert.Contains(t, out.Recovery, "/s/.state.json")
	assert.Contains(t, out.Recovery, "re-run 'databricks aitools install --scope=global --agents=codex --output json'", "a JSON run is told to re-run in JSON")
}

func TestRecoveryRepeatsTheRunsFlags(t *testing.T) {
	t.Setenv("DATABRICKS_SKILLS_BASE_URL", "")
	inv := installer.InstallInvocation{Scope: installer.ScopeProject, Agents: "cursor", SkillsOnly: true, Skills: "a", Experimental: true}
	got := installer.InstallRecovery(t.Context(), inv, &installer.FetchError{Stage: installer.FetchStageManifest, StatusCode: http.StatusBadGateway, Err: errors.New("HTTP 502")})
	assert.Contains(t, got, "re-run 'databricks aitools install --scope=project --agents=cursor --skills-only --skills=a --experimental'.")
}

func TestPromptRecoveryBuildsOnTheChoicesMade(t *testing.T) {
	// The scope was chosen at the prompt; the agent picker failed.
	inv := installer.InstallInvocation{Scope: installer.ScopeProject, SkillsOnly: true}
	assert.Equal(t, "To install without prompts, name the scope and agents, for example: databricks aitools install --scope=project --skills-only --agents=<name>", installer.InstallRecovery(t.Context(), inv, installer.ErrNoAgentsSelected))

	// The scope prompt failed; the agents were named by flag.
	inv = installer.InstallInvocation{Agents: agents.NameCursor}
	assert.Equal(t, "To install without prompts, name the scope and agents, for example: databricks aitools install --scope=global --agents=cursor", installer.InstallRecovery(t.Context(), inv, huh.ErrUserAborted))
}

func TestRerunPhraseDelimitsACommandThatContainsAQuote(t *testing.T) {
	assert.Equal(t, "'databricks aitools install --path=/tmp/out'", installer.RerunPhrase("linux", installer.InstallInvocation{Path: "/tmp/out"}))
	assert.Equal(t, "`databricks aitools install --path='my skills'`", installer.RerunPhrase("linux", installer.InstallInvocation{Path: "my skills"}))
	assert.Equal(t, `'databricks aitools install --path="my skills"'`, installer.RerunPhrase("windows", installer.InstallInvocation{Path: "my skills"}))
}

func TestStateRecoveryDropsNamedSkills(t *testing.T) {
	serr := &installer.StateError{Path: filepath.FromSlash("/home/u/.databricks/aitools/skills/.state.json"), Err: errors.New("failed to parse state file")}
	inv := installer.InstallInvocation{Scope: installer.ScopeGlobal, Agents: "cursor", SkillsOnly: true, Skills: "databricks-jobs"}
	assert.Equal(t, "Move the install state file /home/u/.databricks/aitools/skills/.state.json aside (for example, rename it to .state.json.bak), then re-run 'databricks aitools install --scope=global --agents=cursor --skills-only' to reinstall all skills (without the state file, an install of named skills in the global scope is refused). The state file also tracked the other agents set up in this scope; re-run their install too, for example 'databricks aitools install --scope=global'.", installer.InstallRecovery(t.Context(), inv, serr))
}

func TestStateRecoveryKeepsNamedSkillsInTheProjectScope(t *testing.T) {
	// The installer refuses a targeted install without state only in the
	// global scope, so a project-scope re-run keeps --skills.
	serr := &installer.StateError{Path: filepath.FromSlash("/repo/.databricks/aitools/skills/.state.json"), Err: errors.New("failed to parse state file")}
	inv := installer.InstallInvocation{Scope: installer.ScopeProject, Agents: "cursor", SkillsOnly: true, Skills: "databricks-jobs"}
	assert.Equal(t, "Move the install state file /repo/.databricks/aitools/skills/.state.json aside (for example, rename it to .state.json.bak), then re-run 'databricks aitools install --scope=project --agents=cursor --skills-only --skills=databricks-jobs'. The new state file records only the named skills, so the project's other skills stay untracked by update and uninstall; reinstall them too with 'databricks aitools install --scope=project --agents=cursor --skills-only'. The state file also tracked the other agents set up in this scope; re-run their install too, for example 'databricks aitools install --scope=project'.", installer.InstallRecovery(t.Context(), inv, serr))
}

func TestRecoveryNamesAnOverrideWithoutAScheme(t *testing.T) {
	// The CLI fetched what the variable says; there is no other host to name.
	t.Setenv("DATABRICKS_SKILLS_BASE_URL", "mirror.internal/skills")
	got := installer.InstallRecovery(t.Context(), installer.InstallInvocation{}, &installer.FetchError{Stage: installer.FetchStageManifest, Err: &url.Error{Op: "Get", URL: "mirror.internal/skills/v1/manifest.json", Err: dnsError}})
	assert.Contains(t, got, "Could not download Databricks skills from mirror.internal/skills.")
}

func TestRefusalDoesNotHideAJoinedFailure(t *testing.T) {
	// A refused skills install joined to a permission error on the state file:
	// the category is PERMISSION_DENIED, so the ownership step is printed.
	refused := &installer.RefusedError{Err: errors.New("refusing to downgrade skills from 0.3.0 to 0.2.0")}
	denied := fmt.Errorf("failed to save state: %w", &fs.PathError{Op: "open", Path: filepath.FromSlash("/home/u/.databricks/aitools/skills/.state.json"), Err: fs.ErrPermission})
	got := installer.InstallRecovery(t.Context(), installer.InstallInvocation{}, errors.Join(refused, denied))
	assert.Equal(t, "Check that you own /home/u/.databricks/aitools/skills/.state.json and can write to it (an earlier run with sudo can leave it owned by root), then re-run 'databricks aitools install'.", got)
}

func TestFilesystemRecoveryIsNotABugReport(t *testing.T) {
	full := fmt.Errorf("failed to write skill: %w", &fs.PathError{Op: "write", Path: filepath.FromSlash("/home/u/.claude/skills/x/SKILL.md"), Err: syscall.ENOSPC})
	assert.Equal(t, "Check that /home/u/.claude/skills/x/SKILL.md is on a writable filesystem with free space, then re-run 'databricks aitools install'.", installer.InstallRecovery(t.Context(), installer.InstallInvocation{}, full))
}

func TestPinnedRefRecoveryMentionsTheVariableOnlyWhenSet(t *testing.T) {
	t.Setenv("DATABRICKS_SKILLS_REF", "v9.9.9")
	err := &installer.FetchError{Stage: installer.FetchStageManifest, StatusCode: http.StatusNotFound, Err: fmt.Errorf("skills manifest at x@v9.9.9: %w", clicompat.ErrNotFound)}
	assert.Equal(t, "No skills release exists at the version DATABRICKS_SKILLS_REF names. Unset it, or set it to a release tag from https://github.com/databricks/databricks-agent-skills/releases, then re-run 'databricks aitools install'.", installer.InstallRecovery(t.Context(), installer.InstallInvocation{}, err))
}
