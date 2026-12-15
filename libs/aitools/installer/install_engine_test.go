package installer

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/libs/aitools/agents"
	"github.com/databricks/cli/libs/aitools/installer/consent"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/telemetry/protos"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBuildPlanProjectScopeSkipsUserOnlyAgent(t *testing.T) {
	engineTestEnv(t)
	var deps Deps
	fakeBinsOnPath(t, "claude", "codex")
	claude := testPluginAgent(agents.NameClaudeCode, "Claude Code", "claude")
	codex := testPluginAgent(agents.NameCodex, "Codex CLI", "codex")

	plan := BuildPlan(t.Context(), deps, []*agents.Agent{claude, codex}, ScopeProject, false, false)
	assert.Equal(t, DeliveryPlugin, plan[0].Delivery)
	assert.Equal(t, agentScopeProject, plan[0].Scope)
	assert.Equal(t, DeliverySkip, plan[1].Delivery)
	assert.Contains(t, plan[1].Reason, "user-only")
}

// An install that tries the plugin for an agent the user had put on raw skills
// ends that choice even when the plugin install fails, so update tries the
// plugin again. The choice of an agent not asked for the plugin stays.
func TestExecutePlanFailedPluginForgetsSkillsOnlyChoice(t *testing.T) {
	engineTestEnv(t)
	var deps Deps
	setupTestAgents(t)
	t.Setenv("DATABRICKS_SKILLS_REF", "v0.2.6")
	fakeBinsOnPath(t, "claude")
	deps.InstallPlugin = func(_ context.Context, a *agents.Agent, _, _ string) (PluginRecord, error) {
		return PluginRecord{}, &BlockedError{Agent: a.Name, Reason: ReasonInstallFailed}
	}

	ctx := cmdio.MockDiscard(t.Context())
	dir, err := GlobalSkillsDir(ctx)
	require.NoError(t, err)
	require.NoError(t, SaveState(dir, &InstallState{
		SchemaVersion:    CurrentSchemaVersion,
		Release:          "v0.2.5",
		Skills:           map[string]string{"databricks": "0.2.5"},
		SkillsOnlyAgents: []string{agents.NameClaudeCode, agents.NameCodex},
	}))

	claude := testPluginAgent(agents.NameClaudeCode, "Claude Code", "claude")
	plan := BuildPlan(t.Context(), deps, []*agents.Agent{claude}, ScopeGlobal, false, false)
	_, err = executePlan(ctx, deps, nil, plan, InstallOptions{Scope: ScopeGlobal}, InstallInvocation{Scope: ScopeGlobal}, true, nil)
	require.ErrorIs(t, err, ErrNoAgentSetUp)

	st, err := LoadState(dir)
	require.NoError(t, err)
	assert.Equal(t, []string{agents.NameCodex}, st.SkillsOnlyAgents)
}

func TestExecutePlanNoSkillsToInstall(t *testing.T) {
	engineTestEnv(t)
	var deps Deps
	t.Setenv("DATABRICKS_SKILLS_REF", "v0.2.6")
	fakeBinsOnPath(t, "claude")
	plugins := setupPluginMock(&deps)
	deps.CleanupLegacy = func(context.Context, *agents.Agent, string) error { return nil }
	deps.InstallSkills = func(context.Context, ManifestSource, []*agents.Agent, InstallOptions) error {
		return ErrNoSkillsResolved
	}
	claude := testPluginAgent(agents.NameClaudeCode, "Claude Code", "claude")
	cursor := &agents.Agent{Name: agents.NameCursor, DisplayName: "Cursor"}
	inv := InstallInvocation{Scope: ScopeGlobal}

	// Only a skills agent: the run sets up nothing and fails, like an empty
	// --path dump.
	plan := BuildPlan(t.Context(), deps, []*agents.Agent{cursor}, ScopeGlobal, true, false)
	_, err := executePlan(cmdio.MockDiscard(t.Context()), deps, nil, plan, InstallOptions{Scope: ScopeGlobal}, inv, false, nil)
	require.ErrorIs(t, err, ErrNoSkillsResolved)
	assert.Error(t, TopLevelFailure(err))

	// A plugin was installed too: the run succeeds and Cursor is skipped with
	// the step.
	ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())
	plan = BuildPlan(t.Context(), deps, []*agents.Agent{cursor, claude}, ScopeGlobal, false, false)
	outcomes, err := executePlan(ctx, deps, nil, plan, InstallOptions{Scope: ScopeGlobal}, inv, false, nil)
	require.NoError(t, err)
	require.Len(t, *plugins, 1)
	require.Len(t, outcomes, 2)
	assert.Equal(t, OutcomeInstalled, outcomes[0].Status)
	assert.Equal(t, agents.NameCursor, outcomes[1].Agent.Name)
	assert.Equal(t, OutcomeSkipped, outcomes[1].Status)
	// Same category the run's error gets when no plugin was installed.
	assert.Equal(t, ErrorCategory(ErrNoSkillsResolved), outcomes[1].ErrorCategory)
	assert.NotEmpty(t, outcomes[1].ErrorCategory)
	assert.Contains(t, stderr.String(), "Skipped Cursor: no skills to install")
	assert.Contains(t, stderr.String(), "  No skill in this release can be installed by this CLI.")

	// A kept plugin counts like an installed one: the run succeeds too.
	*plugins = nil
	stubPluginAlreadyInstalled(&deps, true)
	home := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(home, ".claude"), 0o755))
	desktopClaude := testPluginAgent(agents.NameClaudeCode, "Claude Code", "claude-desktop")
	desktopClaude.ConfigDir = func(context.Context) (string, error) { return filepath.Join(home, ".claude"), nil }
	plan = BuildPlan(t.Context(), deps, []*agents.Agent{cursor, desktopClaude}, ScopeGlobal, false, false)
	outcomes, err = executePlan(cmdio.MockDiscard(t.Context()), deps, nil, plan, InstallOptions{Scope: ScopeGlobal}, inv, false, nil)
	require.NoError(t, err)
	assert.Empty(t, *plugins)
	require.Len(t, outcomes, 2)
	assert.Equal(t, OutcomeKept, outcomes[0].Status)
	assert.Equal(t, OutcomeSkipped, outcomes[1].Status)

	// Named via --agents, the skipped skills agent is an error even so.
	plan = BuildPlan(t.Context(), deps, []*agents.Agent{cursor, claude}, ScopeGlobal, false, true)
	_, err = executePlan(cmdio.MockDiscard(t.Context()), deps, nil, plan, InstallOptions{Scope: ScopeGlobal}, inv, false, nil)
	require.ErrorIs(t, err, ErrNoSkillsResolved)
	assert.NoError(t, TopLevelFailure(err))
}

func TestExecutePlanNoSkillsToInstallWithPluginFailures(t *testing.T) {
	engineTestEnv(t)
	var deps Deps
	// A failed plugin install rewrites the install state; keep it off the real HOME.
	setupTestAgents(t)
	t.Setenv("DATABRICKS_SKILLS_REF", "v0.2.6")
	fakeBinsOnPath(t, "claude")
	setupPluginMock(&deps)
	deps.InstallSkills = func(context.Context, ManifestSource, []*agents.Agent, InstallOptions) error {
		return ErrNoSkillsResolved
	}
	claude := testPluginAgent(agents.NameClaudeCode, "Claude Code", "claude")
	cursor := &agents.Agent{Name: agents.NameCursor, DisplayName: "Cursor"}
	inv := InstallInvocation{Scope: ScopeGlobal}
	plan := BuildPlan(t.Context(), deps, []*agents.Agent{cursor, claude}, ScopeGlobal, false, false)

	// The plugin install failed: the run failed to set anything up, which is a
	// FAILURE with the plugin's category, not "nothing to do".
	deps.InstallPlugin = func(_ context.Context, a *agents.Agent, _, _ string) (PluginRecord, error) {
		return PluginRecord{}, &BlockedError{Agent: a.Name, Reason: ReasonInstallFailed}
	}
	outcomes, err := executePlan(cmdio.MockDiscard(t.Context()), deps, nil, plan, InstallOptions{Scope: ScopeGlobal}, inv, false, nil)
	require.ErrorIs(t, err, ErrNoAgentSetUp)
	assert.NotErrorIs(t, err, ErrNoSkillsResolved)
	assert.Equal(t, protos.AitoolsErrorCategoryPluginInstallFailed, FirstFailureCategory(outcomes))

	// The plugin installed but its record could not be saved: the record
	// failure is the error, without the no-skills sentinel.
	deps.InstallPlugin = func(_ context.Context, _ *agents.Agent, scope, _ string) (PluginRecord, error) {
		return PluginRecord{Plugin: "databricks", Scope: scope, Version: "0.2.6"}, nil
	}
	deps.CleanupLegacy = func(context.Context, *agents.Agent, string) error { return nil }
	stateErr := &StateError{Path: ".state.json", Err: fs.ErrPermission}
	deps.RecordPlugins = func(context.Context, string, map[string]PluginRecord, string) error { return stateErr }
	_, err = executePlan(cmdio.MockDiscard(t.Context()), deps, nil, plan, InstallOptions{Scope: ScopeGlobal}, inv, false, nil)
	require.ErrorIs(t, err, stateErr)
	assert.NotErrorIs(t, err, ErrNoSkillsResolved)
}

// A release with no skill this CLI can install skips the skills agents when a
// plugin was installed. After a picker selection that named a fallback agent,
// the skip's step re-runs the skills agents with --skills-only, as a failed
// skills batch does: re-run by name, the agent would try its plugin.
func TestExecutePlanNoSkillsWithAFallbackAgentSuggestsSkillsOnly(t *testing.T) {
	engineTestEnv(t)
	var deps Deps
	isolateAgents(t)
	setupTestAgents(t) // ~/.claude without `claude`: a desktop install
	fakeBinsOnPath(t, "codex")
	t.Setenv("DATABRICKS_SKILLS_REF", "v0.2.6")
	t.Chdir(t.TempDir())
	stubPluginAlreadyInstalled(&deps, false)
	stubLegacyCleanup(&deps)
	plugins := setupPluginMock(&deps)
	deps.InstallSkills = func(context.Context, ManifestSource, []*agents.Agent, InstallOptions) error {
		return ErrNoSkillsResolved
	}

	claude := agents.ByName(agents.NameClaudeCode)
	codex := testPluginAgent(agents.NameCodex, "Codex CLI", "codex")
	plan := BuildPlan(t.Context(), deps, []*agents.Agent{claude, codex}, ScopeGlobal, false, false)
	require.True(t, plan[0].CliMissing)

	picked := InstallInvocation{Scope: ScopeGlobal, Agents: "claude-code,codex"}
	outcomes, err := executePlan(cmdio.MockDiscard(t.Context()), deps, nil, plan, InstallOptions{Scope: ScopeGlobal}, picked, true, nil)
	require.NoError(t, err)
	require.Len(t, *plugins, 1)
	var skipped *AgentOutcome
	for i := range outcomes {
		if outcomes[i].Delivery == DeliverySkills {
			skipped = &outcomes[i]
		}
	}
	require.NotNil(t, skipped)
	assert.Equal(t, agents.NameClaudeCode, skipped.Agent.Name)
	assert.Contains(t, skipped.Recovery, "claude-code")
	assert.Contains(t, skipped.Recovery, " --skills-only")
	assert.NotContains(t, skipped.Recovery, "codex")
}

func TestExecutePlanNothingInstalledIsAnError(t *testing.T) {
	engineTestEnv(t)
	var deps Deps
	// A failed plugin install rewrites the install state; keep it off the real HOME.
	setupTestAgents(t)
	t.Setenv("DATABRICKS_SKILLS_REF", "v0.2.6")
	fakeBinsOnPath(t, "claude")
	deps.InstallPlugin = func(_ context.Context, a *agents.Agent, _, _ string) (PluginRecord, error) {
		return PluginRecord{}, &BlockedError{Agent: a.Name, Reason: ReasonInstallFailed, Detail: "fatal: could not read from remote repository"}
	}

	// Nothing named via --agents and the only agent's plugin install fails. This
	// used to exit 0 with only a warning, so an agent caller believed it worked.
	claude := testPluginAgent(agents.NameClaudeCode, "Claude Code", "claude")
	ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())
	plan := BuildPlan(t.Context(), deps, []*agents.Agent{claude}, ScopeGlobal, false, false)
	outcomes, err := executePlan(ctx, deps, nil, plan, InstallOptions{Scope: ScopeGlobal}, InstallInvocation{Scope: ScopeGlobal}, false, nil)

	require.ErrorIs(t, err, ErrNoAgentSetUp)
	// The failure is reported per agent, so it must not also be a top-level one.
	assert.NoError(t, TopLevelFailure(err))
	require.Len(t, outcomes, 1)
	assert.Equal(t, "Run 'claude plugin marketplace add databricks/databricks-agent-skills', then 'claude plugin marketplace update databricks-agent-skills', then 'claude plugin install databricks@databricks-agent-skills --scope user' to see the full error. Once they succeed, re-run 'databricks aitools install --scope=global --agents=claude-code' so the CLI records the plugin. Or install skill files instead: databricks aitools install --scope=global --agents=claude-code --skills-only", outcomes[0].Recovery)
	assert.Contains(t, stderr.String(), "Skipped Claude Code: 'claude plugin' failed: fatal: could not read from remote repository")
	assert.Contains(t, stderr.String(), "  Run 'claude plugin marketplace add")
}

func TestExecutePlanPluginWithUnresolvedSkillsRelease(t *testing.T) {
	var deps Deps
	tmp := t.TempDir()
	t.Setenv("DATABRICKS_SKILLS_REF", "")
	t.Setenv("DATABRICKS_FORCE_EMBEDDED_COMPAT", "false")
	t.Setenv("DATABRICKS_CACHE_ENABLED", "true")
	t.Setenv("DATABRICKS_CACHE_DIR", tmp)
	require.NoError(t, os.WriteFile(filepath.Join(tmp, "compat-manifest.json"), []byte(`{"0.0.0":{"appkit":"0.84.0","skills":"latest"}}`), 0o600))
	lookups := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		lookups++
		w.WriteHeader(http.StatusForbidden)
	}))
	t.Cleanup(srv.Close)
	t.Setenv("DATABRICKS_SKILLS_BASE_URL", srv.URL)

	installRef, recordRef := "unset", "unset"
	deps.CleanupLegacy = func(context.Context, *agents.Agent, string) error { return nil }
	deps.InstallPlugin = func(_ context.Context, _ *agents.Agent, scope, ref string) (PluginRecord, error) {
		installRef = ref
		return PluginRecord{Plugin: "databricks", Scope: scope, Version: DisplaySkillsVersion(ref)}, nil
	}
	deps.RecordPlugins = func(_ context.Context, _ string, _ map[string]PluginRecord, ref string) error {
		recordRef = ref
		return nil
	}

	claude := testPluginAgent(agents.NameClaudeCode, "Claude Code", "claude")
	plan := BuildPlan(t.Context(), deps, []*agents.Agent{claude}, ScopeGlobal, false, true)
	outcomes, err := executePlan(cmdio.MockDiscard(t.Context()), deps, nil, plan, InstallOptions{Scope: ScopeGlobal}, InstallInvocation{Scope: ScopeGlobal}, false, nil)
	require.NoError(t, err)
	require.Len(t, outcomes, 1)
	assert.Equal(t, OutcomeInstalled, outcomes[0].Status)
	assert.Equal(t, 1, lookups)
	// The marketplace picks the plugin version, so a failed lookup records it as unknown.
	assert.Empty(t, installRef)
	assert.Empty(t, recordRef)
}

// An agent that did not get every skill is a failed outcome, like a failed
// plugin agent: an error when named or when no other agent was set up,
// otherwise a warning.
func TestExecutePlanReportsSkillsAgentThatGotNoSkills(t *testing.T) {
	engineTestEnv(t)
	var deps Deps
	cursor := agents.ByName(agents.NameCursor)
	opencode := agents.ByName(agents.NameOpenCode)
	tests := []struct {
		name         string
		targets      []*agents.Agent
		explicit     bool
		got          int
		wantErr      bool
		wantNothing  bool
		wantPartly   bool
		wantOutcomes []string
	}{
		{
			name:         "only agent, named",
			targets:      []*agents.Agent{cursor},
			explicit:     true,
			wantErr:      true,
			wantOutcomes: []string{"cursor skills failed PERMISSION_DENIED"},
		},
		{
			name:         "only agent, detected",
			targets:      []*agents.Agent{cursor},
			wantErr:      true,
			wantNothing:  true,
			wantOutcomes: []string{"cursor skills failed PERMISSION_DENIED"},
		},
		{
			name:         "only agent, detected, got some skills",
			targets:      []*agents.Agent{cursor},
			got:          1,
			wantErr:      true,
			wantPartly:   true,
			wantOutcomes: []string{"cursor skills failed PERMISSION_DENIED"},
		},
		{
			name:         "another agent set up, detected",
			targets:      []*agents.Agent{cursor, opencode},
			wantOutcomes: []string{"cursor skills failed PERMISSION_DENIED", "opencode skills installed "},
		},
		{
			name:         "another agent set up, named",
			targets:      []*agents.Agent{cursor, opencode},
			explicit:     true,
			wantErr:      true,
			wantOutcomes: []string{"cursor skills failed PERMISSION_DENIED", "opencode skills installed "},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cause := stubSkillsAgentFailures(&deps, tc.got, agents.NameCursor)
			reason := "could not install 34 skills: mkdir /home/user/.cursor/skills/databricks-core: permission denied"
			notice := "Skipped Cursor: " + reason
			if tc.got > 0 {
				reason = "could not install 33 of 34 skills: mkdir /home/user/.cursor/skills/databricks-core: permission denied"
				notice = "Cursor is missing 33 of 34 skills: mkdir /home/user/.cursor/skills/databricks-core: permission denied"
			}
			ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())
			rerun := InstallInvocation{Scope: ScopeGlobal, SkillsOnly: true}
			plan := BuildPlan(t.Context(), deps, tc.targets, ScopeGlobal, true, tc.explicit)

			outcomes, err := executePlan(ctx, deps, nil, plan, InstallOptions{Scope: ScopeGlobal}, rerun, false, nil)

			var got []string
			for _, o := range outcomes {
				got = append(got, fmt.Sprintf("%s %s %s %s", o.Agent.Name, o.Delivery, o.Status, o.ErrorCategory))
			}
			assert.Equal(t, tc.wantOutcomes, got)
			require.NotEmpty(t, outcomes)
			assert.Equal(t, reason, outcomes[0].Message)
			assert.Equal(t, "Check that you own /home/user/.cursor/skills/databricks-core and can write to it (an earlier run with sudo can leave it owned by root), then re-run 'databricks aitools install --scope=global --agents=cursor --skills-only'.", outcomes[0].Recovery)
			assert.Contains(t, stderr.String(), notice+"\n  Check that you own")
			if !tc.wantErr {
				require.NoError(t, err)
				return
			}
			// The failure is reported per agent, not as a top-level one.
			require.Error(t, err)
			assert.NoError(t, TopLevelFailure(err))
			assert.Equal(t, tc.wantNothing, errors.Is(err, ErrNoAgentSetUp))
			assert.Equal(t, tc.wantPartly, errors.Is(err, errAgentsPartlySetUp))
			if tc.explicit {
				assert.ErrorIs(t, err, cause)
				assert.Equal(t, "Cursor: "+reason, err.Error())
			}
		})
	}
}

func TestExecutePlanSkillsAndStateWriteFailuresAreJoined(t *testing.T) {
	engineTestEnv(t)
	var deps Deps
	setupTestAgents(t) // temp HOME: the skills failure path reads the global skills dir
	t.Setenv("DATABRICKS_SKILLS_REF", "v0.2.6")
	fakeBinsOnPath(t, "claude")
	setupPluginMock(&deps)
	deps.CleanupLegacy = func(context.Context, *agents.Agent, string) error { return nil }
	skillsErr := errors.New("failed to write skill files")
	deps.InstallSkills = func(context.Context, ManifestSource, []*agents.Agent, InstallOptions) error {
		return skillsErr
	}
	stateErr := &StateError{Path: ".state.json", Err: errors.New("permission denied")}
	deps.RecordPlugins = func(context.Context, string, map[string]PluginRecord, string) error {
		return stateErr
	}

	claude := testPluginAgent(agents.NameClaudeCode, "Claude Code", "claude")
	cursor := &agents.Agent{Name: agents.NameCursor, DisplayName: "Cursor"}
	ctx := cmdio.MockDiscard(t.Context())
	plan := BuildPlan(t.Context(), deps, []*agents.Agent{cursor, claude}, ScopeGlobal, false, false)
	_, err := executePlan(ctx, deps, nil, plan, InstallOptions{Scope: ScopeGlobal}, InstallInvocation{Scope: ScopeGlobal}, false, nil)

	// Both failures reach the user, the skills one first.
	require.ErrorIs(t, err, skillsErr)
	require.ErrorIs(t, err, stateErr)
	assert.Equal(t, skillsErr.Error()+"\n"+stateErr.Error(), err.Error())
	// The category is picked by error type, not by order: the typed state
	// error outranks the untyped skills error.
	assert.Equal(t, protos.AitoolsErrorCategoryStateInvalid, ErrorCategory(err))
}

func TestExecutePlanSkillsFailureKeepsUntrackedSkillsVisible(t *testing.T) {
	engineTestEnv(t)
	var deps Deps
	setupTestAgents(t)
	fakeBinsOnPath(t, "claude")
	t.Setenv("DATABRICKS_SKILLS_REF", "v0.2.6")
	plugins := setupPluginMock(&deps)
	deps.RecordPlugins = RecordPluginInstalls
	deps.CleanupLegacy = func(context.Context, *agents.Agent, string) error { return nil }
	fetchErr := &FetchError{Stage: FetchStageManifest, StatusCode: 503, Err: errors.New("failed to fetch manifest: HTTP 503")}
	deps.InstallSkills = func(context.Context, ManifestSource, []*agents.Agent, InstallOptions) error {
		return fetchErr
	}

	ctx := cmdio.MockDiscard(t.Context())
	// Skills from an install that predates state tracking: on disk, no state file.
	dir, err := GlobalSkillsDir(ctx)
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "databricks"), 0o755))
	require.True(t, hasUntrackedSkills(ctx, ScopeGlobal))

	claude := testPluginAgent(agents.NameClaudeCode, "Claude Code", "claude")
	cursor := &agents.Agent{Name: agents.NameCursor, DisplayName: "Cursor"}
	plan := BuildPlan(t.Context(), deps, []*agents.Agent{cursor, claude}, ScopeGlobal, false, false)
	outcomes, err := executePlan(ctx, deps, nil, plan, InstallOptions{Scope: ScopeGlobal}, InstallInvocation{Scope: ScopeGlobal}, false, nil)

	require.ErrorIs(t, err, fetchErr)
	require.Len(t, *plugins, 1)
	require.Len(t, outcomes, 1)
	assert.Equal(t, OutcomeInstalled, outcomes[0].Status)

	// No plugin-only state file is created, so update still reports the
	// untracked skills instead of treating the scope as plugin-only.
	state, err := LoadState(dir)
	require.NoError(t, err)
	assert.Nil(t, state)
	assert.True(t, hasUntrackedSkills(ctx, ScopeGlobal))
}

// The recovery step for an agent that got skill files because its CLI is
// missing names it with --skills-only: named alone, it would get the plugin.
func TestExecutePlanSkillsFailureOfAFallbackAgentSuggestsSkillsOnly(t *testing.T) {
	engineTestEnv(t)
	var deps Deps
	isolateAgents(t)
	setupTestAgents(t) // ~/.claude without `claude`: a desktop install
	fakeBinsOnPath(t)
	t.Setenv("DATABRICKS_SKILLS_REF", "v0.2.6")
	t.Chdir(t.TempDir())
	stubPluginAlreadyInstalled(&deps, false)
	_ = stubSkillsAgentFailures(&deps, 0, agents.NameClaudeCode)

	plan := BuildPlan(t.Context(), deps, []*agents.Agent{agents.ByName(agents.NameClaudeCode)}, ScopeGlobal, false, false)
	require.True(t, plan[0].CliMissing)
	outcomes, err := executePlan(cmdio.MockDiscard(t.Context()), deps, nil, plan, InstallOptions{Scope: ScopeGlobal}, InstallInvocation{Scope: ScopeGlobal}, false, nil)

	require.ErrorIs(t, err, ErrNoAgentSetUp)
	require.Len(t, outcomes, 2)
	assert.Equal(t, DeliveryPlugin, outcomes[0].Delivery)
	assert.Equal(t, OutcomeFailed, outcomes[0].Status)
	assert.Equal(t, DeliverySkills, outcomes[1].Delivery)
	assert.Equal(t, OutcomeFailed, outcomes[1].Status)
	assert.Contains(t, outcomes[1].Recovery, "re-run 'databricks aitools install --scope=global --agents=claude-code --skills-only'")
}

func TestExecutePlanSkillsFailureStillInstallsPlugins(t *testing.T) {
	engineTestEnv(t)
	var deps Deps
	setupTestAgents(t) // temp HOME for the real state file below
	t.Setenv("DATABRICKS_SKILLS_REF", "v0.2.6")
	fakeBinsOnPath(t, "claude")
	plugins := setupPluginMock(&deps)
	deps.RecordPlugins = RecordPluginInstalls
	deps.CleanupLegacy = func(context.Context, *agents.Agent, string) error { return nil }
	fetchErr := &FetchError{Stage: FetchStageManifest, StatusCode: 503, Err: errors.New("failed to fetch manifest: HTTP 503")}
	deps.InstallSkills = func(context.Context, ManifestSource, []*agents.Agent, InstallOptions) error {
		return fetchErr
	}

	ctx := cmdio.MockDiscard(t.Context())
	// Cursor's skills are at v0.2.5 from an earlier install.
	dir, err := GlobalSkillsDir(ctx)
	require.NoError(t, err)
	require.NoError(t, SaveState(dir, &InstallState{
		SchemaVersion: 2,
		Release:       "v0.2.5",
		Skills:        map[string]string{"databricks": "0.2.5"},
	}))

	claude := testPluginAgent(agents.NameClaudeCode, "Claude Code", "claude")
	cursor := &agents.Agent{Name: agents.NameCursor, DisplayName: "Cursor"}
	plan := BuildPlan(t.Context(), deps, []*agents.Agent{cursor, claude}, ScopeGlobal, false, false)
	outcomes, err := executePlan(ctx, deps, nil, plan, InstallOptions{Scope: ScopeGlobal}, InstallInvocation{Scope: ScopeGlobal}, false, nil)

	// The skills failure is still the command's error, but it no longer stops
	// Claude Code's plugin install.
	require.ErrorIs(t, err, fetchErr)
	require.Len(t, *plugins, 1)
	require.Len(t, outcomes, 1)
	assert.Equal(t, agents.NameClaudeCode, outcomes[0].Agent.Name)
	assert.Equal(t, OutcomeInstalled, outcomes[0].Status)

	// The plugin is recorded, but the release stays at the skills' v0.2.5 so
	// version and update don't report the old skills as up to date.
	state, err := LoadState(dir)
	require.NoError(t, err)
	assert.Contains(t, state.Plugins, agents.NameClaudeCode)
	assert.Equal(t, "v0.2.5", state.Release)
}

// After a picker selection the recovery re-run names the agents, and a named
// agent never falls back, so a failed skills batch that included an agent
// whose CLI is missing is re-run with --skills-only.
func TestExecutePlanSkillsFailureWithAFallbackAgentSuggestsSkillsOnly(t *testing.T) {
	engineTestEnv(t)
	var deps Deps
	isolateAgents(t)
	home := setupTestAgents(t) // ~/.claude without `claude`: a desktop install
	fakeBinsOnPath(t)
	t.Setenv("DATABRICKS_SKILLS_REF", "v0.2.6")
	t.Chdir(t.TempDir())
	stubPluginAlreadyInstalled(&deps, false)
	fetchErr := &FetchError{Stage: FetchStageManifest, StatusCode: 503, Err: errors.New("failed to fetch manifest: HTTP 503")}
	deps.InstallSkills = func(context.Context, ManifestSource, []*agents.Agent, InstallOptions) error {
		return fetchErr
	}
	require.DirExists(t, filepath.Join(home, ".claude"))

	claude := agents.ByName(agents.NameClaudeCode)
	cursor := agents.ByName(agents.NameCursor)
	plan := BuildPlan(t.Context(), deps, []*agents.Agent{cursor, claude}, ScopeGlobal, false, false)
	require.True(t, plan[1].CliMissing)

	picked := InstallInvocation{Scope: ScopeGlobal, Agents: "cursor,claude-code"}
	_, err := executePlan(cmdio.MockDiscard(t.Context()), deps, nil, plan, InstallOptions{Scope: ScopeGlobal}, picked, true, nil)
	require.ErrorIs(t, err, fetchErr)
	err = WithRecovery(t.Context(), picked, err)
	// The value's quoting depends on the shell, so check its parts.
	assert.Contains(t, err.Error(), "cursor,claude-code")
	assert.Contains(t, err.Error(), " --skills-only")

	// Without a picker selection the re-run detects the same agents, which
	// fall back again, so it stays as it is.
	_, err = executePlan(cmdio.MockDiscard(t.Context()), deps, nil, plan, InstallOptions{Scope: ScopeGlobal}, InstallInvocation{Scope: ScopeGlobal}, true, nil)
	err = WithRecovery(t.Context(), InstallInvocation{Scope: ScopeGlobal}, err)
	assert.NotContains(t, err.Error(), "--skills-only")
}

// A detected agent that keeps its plugin under --skills-only is set up, so a
// run with only such agents succeeds. A named one fails: it asked for skill
// files it cannot get.
func TestExecutePlanSkillsOnlyKeptPlugin(t *testing.T) {
	engineTestEnv(t)
	var deps Deps
	setupTestAgents(t)
	forbidSkillsInstall(t, &deps)
	claude := testPluginAgent(agents.NameClaudeCode, "Claude Code", "claude")
	ctx := cmdio.MockDiscard(t.Context())
	opts := InstallOptions{Scope: ScopeGlobal}
	inv := InstallInvocation{Scope: ScopeGlobal, SkillsOnly: true}
	item := AgentPlanItem{
		Agent:         claude,
		Delivery:      DeliverySkip,
		Reason:        "already has the databricks plugin; skill files next to it would show every skill twice",
		PluginRemoval: "remove the plugin first with 'databricks aitools uninstall --scope=global --agents=claude-code'",
	}

	outcomes, err := executePlan(ctx, deps, nil, []AgentPlanItem{item}, opts, inv, false, nil)
	require.NoError(t, err)
	require.Len(t, outcomes, 1)
	assert.Equal(t, OutcomeKept, outcomes[0].Status)
	assert.Equal(t, DeliveryPlugin, outcomes[0].Delivery)

	item.Explicit = true
	outcomes, err = executePlan(ctx, deps, nil, []AgentPlanItem{item}, opts, inv, false, nil)
	require.ErrorContains(t, err, "Claude Code: already has the databricks plugin")
	require.Len(t, outcomes, 1)
	assert.Equal(t, OutcomeSkipped, outcomes[0].Status)
}

func TestExecutePlanSkipBlockedPluginExit0(t *testing.T) {
	engineTestEnv(t)
	var deps Deps
	// A failed plugin install rewrites the install state; keep it off the real HOME.
	setupTestAgents(t)
	t.Setenv("DATABRICKS_SKILLS_REF", "v0.2.6")
	fakeBinsOnPath(t, "claude", "codex")
	deps.InstallPlugin = func(_ context.Context, a *agents.Agent, _, _ string) (PluginRecord, error) {
		if a.Name == agents.NameClaudeCode {
			return PluginRecord{}, &BlockedError{Agent: a.Name, Reason: ReasonInstallFailed}
		}
		return PluginRecord{Version: "0.2.6"}, nil
	}
	deps.RecordPlugins = func(context.Context, string, map[string]PluginRecord, string) error { return nil }
	deps.CleanupLegacy = func(context.Context, *agents.Agent, string) error { return nil }

	claude := testPluginAgent(agents.NameClaudeCode, "Claude Code", "claude")
	codex := testPluginAgent(agents.NameCodex, "Codex CLI", "codex")
	ctx := cmdio.MockDiscard(t.Context())

	// Non-explicit blocked install is a warning, not an error, as long as another
	// agent was set up; the agent's failure is still recorded in its outcome.
	plan := BuildPlan(t.Context(), deps, []*agents.Agent{claude, codex}, ScopeGlobal, false, false)
	outcomes, err := executePlan(ctx, deps, nil, plan, InstallOptions{Scope: ScopeGlobal}, InstallInvocation{Scope: ScopeGlobal}, false, nil)
	require.NoError(t, err)
	require.Len(t, outcomes, 2)
	assert.Equal(t, OutcomeFailed, outcomes[0].Status)
	assert.Equal(t, protos.AitoolsErrorCategoryPluginInstallFailed, outcomes[0].ErrorCategory)
	assert.Equal(t, OutcomeInstalled, outcomes[1].Status)

	// Explicit (--agents) blocked install is an error, even when another named
	// agent was set up.
	planExplicit := BuildPlan(t.Context(), deps, []*agents.Agent{claude, codex}, ScopeGlobal, false, true)
	_, err = executePlan(ctx, deps, nil, planExplicit, InstallOptions{Scope: ScopeGlobal}, InstallInvocation{Scope: ScopeGlobal}, false, nil)
	require.Error(t, err)
	assert.NotErrorIs(t, err, ErrNoAgentSetUp)
}

// A detected plugin agent whose CLI is not on PATH (a desktop or IDE install:
// ~/.claude exists, `claude` does not) gets skill files in the same skills
// batch as the other agents, or keeps the plugin it already has. This used to
// print "Skipped Claude Code" and leave the agent with nothing.
func TestExecutePlanWhenTheCLIIsMissing(t *testing.T) {
	engineTestEnv(t)
	cases := []struct {
		name            string
		pluginInstalled bool
		wantBatches     [][]string
		wantOutcomes    []string
		projectPlugin   bool
		manifestPlugin  bool // Claude Code's own manifest shows the plugin
		wantCleanup     []string
		wantNotice      string
	}{
		{
			name:        "skill files instead of the plugin",
			wantBatches: [][]string{{agents.NameCursor, agents.NameClaudeCode}},
			// The plugin failure stays visible to telemetry next to the skills
			// success.
			wantOutcomes: []string{"claude-code plugin failed CLI_NOT_ON_PATH", "cursor skills installed ", "claude-code skills installed "},
			wantNotice:   "Skipped the plugin for Claude Code: 'claude' is not on PATH. Installing skill files instead; to switch to the plugin, install the Claude Code CLI so 'claude' is on PATH and run 'databricks aitools install --scope=global --agents=claude-code'.",
		},
		{
			name:          "skill files instead, next to a project plugin",
			projectPlugin: true,
			wantBatches:   [][]string{{agents.NameCursor, agents.NameClaudeCode}},
			wantOutcomes:  []string{"claude-code plugin failed CLI_NOT_ON_PATH", "cursor skills installed ", "claude-code skills installed "},
			wantNotice:    "Installing skill files instead; to switch to the plugin, install the Claude Code CLI so 'claude' is on PATH and run 'databricks aitools install --scope=global --agents=claude-code'.\nClaude Code has the databricks plugin for this project, so this project will see both the plugin and the global skill files.\n",
		},
		{
			name:            "plugin already installed is kept",
			pluginInstalled: true,
			manifestPlugin:  true,
			wantBatches:     [][]string{{agents.NameCursor}},
			wantOutcomes:    []string{"claude-code plugin kept CLI_NOT_ON_PATH", "cursor skills installed "},
			// Raw skills from an earlier fallback would duplicate the plugin's.
			wantCleanup: []string{agents.NameClaudeCode},
			wantNotice:  "Claude Code already has the databricks plugin; it was not refreshed because 'claude' is not on PATH. To refresh it, install the Claude Code CLI so 'claude' is on PATH and run 'databricks aitools install --scope=global --agents=claude-code'.",
		},
		{
			// Only the CLI's record says so (as for Codex and Copilot), and it
			// outlives a removal with the agent's own CLI: the raw skills stay.
			name:            "plugin kept on the CLI's record alone",
			pluginInstalled: true,
			wantBatches:     [][]string{{agents.NameCursor}},
			wantOutcomes:    []string{"claude-code plugin kept CLI_NOT_ON_PATH", "cursor skills installed "},
			wantNotice:      "Claude Code already has the databricks plugin",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var deps Deps
			// First: it resets the environment set below.
			isolateAgents(t)
			t.Setenv("DATABRICKS_SKILLS_REF", "v0.2.6")
			fakeBinsOnPath(t)
			// The fallback rewrites the install state under HOME.
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("USERPROFILE", home)
			stubPluginAlreadyInstalled(&deps, tc.pluginInstalled)
			skills := setupInstallMock(&deps)
			plugins := setupPluginMock(&deps)
			var cleaned []string
			deps.CleanupLegacy = func(_ context.Context, a *agents.Agent, _ string) error {
				cleaned = append(cleaned, a.Name)
				return nil
			}

			// Detected by its config dir (a desktop or IDE install).
			t.Chdir(t.TempDir())
			claude := agents.ByName(agents.NameClaudeCode)
			require.NoError(t, os.MkdirAll(filepath.Join(home, ".claude", "plugins"), 0o755))
			if tc.manifestPlugin {
				writeClaudeManifestRecord(t, home, "user", "")
			}
			cursor := &agents.Agent{Name: agents.NameCursor, DisplayName: "Cursor"}
			ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())
			plan := BuildPlan(t.Context(), deps, []*agents.Agent{cursor, claude}, ScopeGlobal, false, false)
			// planItemFor reads the project plugin from Claude Code's manifest
			// (see TestPluginAlreadyInstalledRespectsTheScope); set it here.
			plan[1].ProjectPlugin = tc.projectPlugin
			outcomes, err := executePlan(ctx, deps, nil, plan, InstallOptions{Scope: ScopeGlobal}, InstallInvocation{Scope: ScopeGlobal}, false, nil)

			require.NoError(t, err)
			assert.Empty(t, *plugins, "no plugin install without the CLI")
			var batches [][]string
			for _, c := range *skills {
				batches = append(batches, c.agents)
			}
			assert.Equal(t, tc.wantBatches, batches)
			var got []string
			for _, o := range outcomes {
				got = append(got, fmt.Sprintf("%s %s %s %s", o.Agent.Name, o.Delivery, o.Status, o.ErrorCategory))
			}
			assert.Equal(t, tc.wantOutcomes, got)
			assert.Equal(t, tc.wantCleanup, cleaned)
			assert.Contains(t, stderr.String(), tc.wantNotice)
		})
	}
}

func TestMapAgentScope(t *testing.T) {
	engineTestEnv(t)
	claude := testPluginAgent(agents.NameClaudeCode, "Claude Code", "claude")
	codex := testPluginAgent(agents.NameCodex, "Codex CLI", "codex")

	scope, ok, _ := mapAgentScope(claude, ScopeGlobal)
	assert.True(t, ok)
	assert.Equal(t, AgentScopeUser, scope)

	scope, ok, _ = mapAgentScope(claude, ScopeProject)
	assert.True(t, ok)
	assert.Equal(t, agentScopeProject, scope)

	_, ok, reason := mapAgentScope(codex, ScopeProject)
	assert.False(t, ok)
	assert.Contains(t, reason, "user-only")
}

// A failed plugin install for an agent that has a plugin installed with its
// own CLI points the skill files alternative at the agent's own command.
func TestPluginFailureTextForPluginInstalledWithAgentCLI(t *testing.T) {
	engineTestEnv(t)
	var deps Deps
	isolateAgents(t)
	home := setupTestAgents(t)
	writeAgentCLIPlugin(t, home, agents.NameCodex)
	fakeBinsOnPath(t, "codex")
	codex := agents.ByName(agents.NameCodex)
	item := AgentPlanItem{Agent: codex, Delivery: DeliveryPlugin, Scope: AgentScopeUser}
	inv := InstallInvocation{Scope: ScopeGlobal, Agents: agents.NameCodex}

	_, recovery := pluginFailureText(t.Context(), deps, inv, item, errors.New("boom"))
	assert.Equal(t, "Re-run 'databricks aitools install --scope=global --agents=codex --debug' to see details, or install skill files instead: remove the plugin first with 'codex plugin remove databricks@databricks-agent-skills' (this CLI did not install it), then run: databricks aitools install --scope=global --agents=codex --skills-only", recovery)
}

// A plugin in a recorded marketplace and one installed with the agent's own CLI
// from another marketplace need both commands.
func TestPluginRemovalStepForRecordedAndAgentCLIPlugins(t *testing.T) {
	engineTestEnv(t)
	isolateAgents(t)
	home := setupTestAgents(t)
	writeAgentCLIPlugin(t, home, agents.NameCodex)
	require.NoError(t, RecordPluginInstalls(t.Context(), ScopeGlobal, map[string]PluginRecord{
		agents.NameCodex: {Marketplace: "other", Plugin: "databricks"},
	}, "v0.2.6"))
	codex := agents.ByName(agents.NameCodex)

	fakeBinsOnPath(t, "codex")
	assert.Equal(t, "remove the plugin first with 'databricks aitools uninstall --scope=global --agents=codex', then 'codex plugin remove databricks@databricks-agent-skills'", pluginRemovalStep(t.Context(), codex, ScopeGlobal))
	fakeBinsOnPath(t)
	assert.Equal(t, "put 'codex' on PATH and remove the plugin with 'databricks aitools uninstall --scope=global --agents=codex', then 'codex plugin remove databricks@databricks-agent-skills' first (only 'databricks aitools uninstall --scope=global --agents=codex' clears this CLI's record of it)", pluginRemovalStep(t.Context(), codex, ScopeGlobal))
}

func TestAnyInstalledAndFirstFailureCategory(t *testing.T) {
	codex := &agents.Agent{Name: agents.NameCodex}
	cursor := &agents.Agent{Name: agents.NameCursor}
	failed := AgentOutcome{Agent: codex, Delivery: DeliveryPlugin, Status: OutcomeFailed, ErrorCategory: protos.AitoolsErrorCategoryPluginInstallFailed}
	skipped := AgentOutcome{Agent: cursor, Delivery: DeliverySkip, Status: OutcomeSkipped, ErrorCategory: protos.AitoolsErrorCategoryUnsupportedScope}
	installed := AgentOutcome{Agent: cursor, Delivery: DeliverySkills, Status: OutcomeInstalled}

	assert.False(t, anyInstalled(nil))
	assert.True(t, anyInstalled([]AgentOutcome{failed, installed}), "one installed agent makes the run a success")
	assert.False(t, anyInstalled([]AgentOutcome{failed, skipped}))
	assert.Equal(t, protos.AitoolsErrorCategoryPluginInstallFailed, FirstFailureCategory([]AgentOutcome{failed, skipped}))

	kept := AgentOutcome{Agent: codex, Delivery: DeliveryPlugin, Status: OutcomeKept, ErrorCategory: protos.AitoolsErrorCategoryCLINotOnPath}
	assert.True(t, anyInstalled([]AgentOutcome{kept, skipped}), "a kept plugin is set up")

	uncategorized := AgentOutcome{Agent: codex, Delivery: DeliveryPlugin, Status: OutcomeFailed}
	assert.Equal(t, protos.AitoolsErrorCategoryUnsupportedScope, FirstFailureCategory([]AgentOutcome{installed, uncategorized, skipped}))
	assert.Equal(t, protos.AitoolsErrorCategoryUncategorized, FirstFailureCategory([]AgentOutcome{installed, uncategorized}))
}

// Removing the plugin with Claude Code's own CLI leaves the CLI's state record
// behind; Claude's manifest is authoritative, so the record must not keep the
// skills fallback from running.
func TestPluginAlreadyInstalledTrustsClaudesManifestOverTheState(t *testing.T) {
	engineTestEnv(t)
	var deps Deps
	isolateAgents(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Chdir(t.TempDir())
	require.NoError(t, RecordPluginInstalls(t.Context(), ScopeGlobal, map[string]PluginRecord{
		agents.NameClaudeCode: {Marketplace: "claude-plugins-official", Plugin: "databricks"},
	}, "v0.2.6"))
	require.NoError(t, os.MkdirAll(filepath.Join(home, ".claude", "plugins"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(home, ".claude", "plugins", "installed_plugins.json"), []byte(`{"plugins":{}}`), 0o600))

	claude := agents.ByName(agents.NameClaudeCode)
	assert.False(t, PluginAlreadyInstalled(t.Context(), claude, ScopeGlobal))

	// The fallback install drops the stale record, so update reconciles
	// Claude Code's skill files again.
	t.Setenv("DATABRICKS_SKILLS_REF", "v0.2.6")
	fakeBinsOnPath(t)
	setupInstallMock(&deps)
	ctx := cmdio.MockDiscard(t.Context())
	plan := BuildPlan(t.Context(), deps, []*agents.Agent{claude}, ScopeGlobal, false, false)
	_, err := executePlan(ctx, deps, nil, plan, InstallOptions{Scope: ScopeGlobal}, InstallInvocation{Scope: ScopeGlobal}, true, nil)
	require.NoError(t, err)

	dir, err := GlobalSkillsDir(ctx)
	require.NoError(t, err)
	state, err := LoadState(dir)
	require.NoError(t, err)
	assert.NotContains(t, state.Plugins, agents.NameClaudeCode)
	fileAgents, _ := excludePluginAgents(ctx, ScopeGlobal, []*agents.Agent{claude}, state)
	assert.Equal(t, []*agents.Agent{claude}, fileAgents)
}

// Install state that an unfinished first install saved is finished as a first
// install. Install state that anything else wrote, such as a later
// `aitools install --skills-only`, is updated: a first install would put
// Claude Code on the plugin and drop the user's choices.
func TestPlanGlobalUpdatesInstallStateAnUnfinishedInstallDidNotWrite(t *testing.T) {
	home := t.TempDir()
	isolateAgents(t, "HOME", home, "USERPROFILE", home, "XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	require.NoError(t, os.MkdirAll(filepath.Join(home, ".claude"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(home, ".cursor"), 0o755))
	fakeBinsOnPath(t, "claude")
	plan := func(prior consent.State) GlobalPlan {
		t.Helper()
		p, err := PlanGlobal(t.Context(), Deps{}, prior, false)
		require.NoError(t, err)
		return p
	}
	fresh := func(p GlobalPlan) bool { return p.Skip == "" && p.Installed == nil && len(p.Plan) > 0 }

	dir, err := GlobalSkillsDir(t.Context())
	require.NoError(t, err)
	saved := &InstallState{
		SchemaVersion: CurrentSchemaVersion,
		Release:       "v0.2.6",
		Skills:        map[string]string{"databricks-sql": "1.0.0"},
		Scope:         ScopeGlobal,
	}
	require.NoError(t, SaveState(dir, saved))
	loaded, err := LoadState(dir)
	require.NoError(t, err)
	digest, err := installStateDigest(loaded)
	require.NoError(t, err)
	prior := consent.State{Installing: true, InstallStateDigest: digest}

	assert.True(t, fresh(plan(prior)), "the install state is the unfinished install's own")

	// The MCP section is written by the mcp commands and does not count.
	require.NoError(t, SaveMCPState(dir, &MCPState{Servers: []MCPEntry{{Name: "databricks"}}}))
	assert.True(t, fresh(plan(prior)), "an MCP record keeps the install state the unfinished install's own")

	saved.SkillsOnlyAgents = []string{agents.NameClaudeCode}
	require.NoError(t, SaveState(dir, saved))
	p := plan(prior)
	assert.False(t, fresh(p))
	require.NotNil(t, p.Installed, "the user's install state is updated")
	assert.Equal(t, []string{agents.NameClaudeCode}, p.Installed.SkillsOnlyAgents)

	// Install state saved while Installing is set, by a CLI that recorded no
	// digest, is not known to be the unfinished install's own either.
	require.NotNil(t, plan(consent.State{Installing: true}).Installed)
}

// The release a plan reads is the skills release, as install and update
// compare it: a global installation with only plugins has none, and the
// release its state records is the plugins'. The install state of a first
// install that stopped partway has its release too.
func TestPlanGlobalReadsTheSkillsRelease(t *testing.T) {
	home := t.TempDir()
	isolateAgents(t, "HOME", home, "USERPROFILE", home, "XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	require.NoError(t, os.MkdirAll(filepath.Join(home, ".cursor"), 0o755))
	plan := func(prior consent.State) GlobalPlan {
		t.Helper()
		p, err := PlanGlobal(t.Context(), Deps{}, prior, false)
		require.NoError(t, err)
		return p
	}
	dir, err := GlobalSkillsDir(t.Context())
	require.NoError(t, err)

	plugins := map[string]PluginRecord{agents.NameClaudeCode: {Marketplace: "databricks-agent-skills", Plugin: "databricks", Scope: "user", Version: "0.9.0"}}
	require.NoError(t, SaveState(dir, &InstallState{SchemaVersion: CurrentSchemaVersion, Release: "v0.9.0", Plugins: plugins}))
	p := plan(consent.State{})
	require.NotNil(t, p.Installed)
	assert.Empty(t, p.SkillsRelease, "an installation with only plugins")

	require.NoError(t, SaveState(dir, &InstallState{SchemaVersion: CurrentSchemaVersion, Release: "v0.2.6", Skills: map[string]string{"databricks-sql": "1.0.0"}}))
	assert.Equal(t, "v0.2.6", plan(consent.State{}).SkillsRelease)

	loaded, err := LoadState(dir)
	require.NoError(t, err)
	digest, err := installStateDigest(loaded)
	require.NoError(t, err)
	p = plan(consent.State{Installing: true, InstallStateDigest: digest})
	assert.Nil(t, p.Installed, "the first install is finished, not updated")
	assert.Equal(t, "v0.2.6", p.SkillsRelease)
}
