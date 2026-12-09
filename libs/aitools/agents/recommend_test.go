package agents

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/databricks/cli/internal/testutil"
	"github.com/databricks/cli/libs/aitools/autoinstall"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/dbr"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/skills"
	"github.com/databricks/cli/libs/telemetry"
	"github.com/databricks/cli/libs/telemetry/protos"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func noopInstall(context.Context) error { return nil }

func TestRecommendSkillsInstallSkipsWhenSkillsExist(t *testing.T) {
	tmpDir := t.TempDir()
	t.Setenv("HOME", tmpDir)
	t.Setenv("USERPROFILE", tmpDir)
	// Skills must be in canonical location to be detected.
	require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, CanonicalSkillsDir, "databricks"), 0o755))

	agentDir := filepath.Join(tmpDir, ".claude")
	require.NoError(t, os.MkdirAll(agentDir, 0o755))

	origRegistry := Registry
	Registry = []*Agent{
		{
			Name:        "test-agent",
			DisplayName: "Test Agent",
			ConfigDir:   func(_ context.Context) (string, error) { return agentDir, nil },
		},
	}
	defer func() { Registry = origRegistry }()

	ctx := telemetry.WithNewLogger(cmdio.MockDiscard(t.Context()))
	err := RecommendSkillsInstall(ctx, noInstalledPlugins, noopInstall)
	assert.NoError(t, err)
	assert.Empty(t, hintKinds(t, ctx))
}

func TestRecommendSkillsInstallSkipsWhenPluginInstalled(t *testing.T) {
	tmpDir := t.TempDir()
	t.Setenv("HOME", tmpDir)
	t.Setenv("USERPROFILE", tmpDir)
	writeManifest(t, tmpDir, `{"plugins":{"databricks@claude-plugins-official":[{"version":"0.2.6"}]}}`)

	origRegistry := Registry
	Registry = []*Agent{agentWithConfigDir(tmpDir)}
	defer func() { Registry = origRegistry }()

	ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())
	ctx = telemetry.WithNewLogger(ctx)
	err := RecommendSkillsInstall(ctx, noInstalledPlugins, noopInstall)
	assert.NoError(t, err)
	assert.Empty(t, stderr.String())
	assert.Empty(t, hintKinds(t, ctx))
}

func TestRecommendSkillsInstallPluginRecordedButAbsentFromAgentHome(t *testing.T) {
	home := t.TempDir()
	testutil.SetAgentEnv(t, "HOME", home, "USERPROFILE", home)
	t.Chdir(t.TempDir())
	require.NoError(t, os.MkdirAll(filepath.Join(home, ".codex"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(home, ".copilot"), 0o755))
	recorded := func(context.Context) []string { return []string{NameCodex, NameCopilot} }

	// The record is machine-wide, so it does not show that these agent homes
	// have the plugin.
	ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())
	ctx = telemetry.WithNewLogger(ctx)
	err := RecommendSkillsInstall(ctx, recorded, noopInstall)
	assert.NoError(t, err)
	assert.Equal(t, skillsTipText+"\n", stderr.String())
}

func TestRecommendSkillsInstallSkipsWhenPluginRecordedAndConfigUnreadable(t *testing.T) {
	home := t.TempDir()
	testutil.SetAgentEnv(t, "HOME", home, "USERPROFILE", home)
	t.Chdir(t.TempDir())
	require.NoError(t, os.MkdirAll(filepath.Join(home, ".codex"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(home, ".codex", "config.toml"), []byte("[plugins\n"), 0o600))
	recorded := func(context.Context) []string { return []string{NameCodex} }

	ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())
	ctx = telemetry.WithNewLogger(ctx)
	err := RecommendSkillsInstall(ctx, recorded, noopInstall)
	assert.NoError(t, err)
	assert.Empty(t, stderr.String())
	assert.Empty(t, hintKinds(t, ctx))
}

func TestRecommendSkillsInstallSkipsWhenNoAgents(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)
	t.Setenv("USERPROFILE", tmp)

	origRegistry := Registry
	Registry = []*Agent{}
	defer func() { Registry = origRegistry }()

	ctx := cmdio.MockDiscard(t.Context())
	err := RecommendSkillsInstall(ctx, noInstalledPlugins, noopInstall)
	assert.NoError(t, err)
}

func TestRecommendSkillsInstallNonInteractive(t *testing.T) {
	tmpDir := t.TempDir()
	t.Setenv("HOME", tmpDir)
	t.Setenv("USERPROFILE", tmpDir)

	origRegistry := Registry
	Registry = []*Agent{
		{
			Name:        "test-agent",
			DisplayName: "Test Agent",
			ConfigDir:   func(_ context.Context) (string, error) { return tmpDir, nil },
		},
	}
	defer func() { Registry = origRegistry }()

	ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())
	ctx = telemetry.WithNewLogger(ctx)
	err := RecommendSkillsInstall(ctx, noInstalledPlugins, noopInstall)
	require.NoError(t, err)
	assert.Contains(t, stderr.String(), "databricks aitools install")
	assert.Equal(t, []protos.AitoolsHintKind{protos.AitoolsHintKindAppsInitTip}, hintKinds(t, ctx))
}

// Under DATABRICKS_NOT_AN_AGENT the recommendation neither prompts nor prints, though a coding agent's config dir exists.
func TestRecommendSkillsInstallNotAnAgent(t *testing.T) {
	tmpDir := t.TempDir()
	t.Setenv("HOME", tmpDir)
	t.Setenv("USERPROFILE", tmpDir)

	origRegistry := Registry
	Registry = []*Agent{agentWithConfigDir(tmpDir)}
	defer func() { Registry = origRegistry }()

	ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())
	ctx = telemetry.WithNewLogger(ctx)
	ctx = env.Set(ctx, "DATABRICKS_NOT_AN_AGENT", "1")
	err := RecommendSkillsInstall(ctx, noInstalledPlugins, noopInstall)
	require.NoError(t, err)
	assert.Empty(t, stderr.String())
	assert.Empty(t, hintKinds(t, ctx))
}

// Under DATABRICKS_NOT_AN_AGENT a terminal still gets no install prompt. Without the guard the call would wait for
// an answer that never comes.
func TestRecommendSkillsInstallNotAnAgentNeverPrompts(t *testing.T) {
	tmpDir := t.TempDir()
	t.Setenv("HOME", tmpDir)
	t.Setenv("USERPROFILE", tmpDir)

	origRegistry := Registry
	Registry = []*Agent{agentWithConfigDir(tmpDir)}
	defer func() { Registry = origRegistry }()

	ctx, testIO := cmdio.SetupTest(t.Context(), cmdio.TestOptions{PromptSupported: true})
	defer testIO.Done()
	ctx = telemetry.WithNewLogger(ctx)
	ctx = env.Set(ctx, "DATABRICKS_NOT_AN_AGENT", "1")

	stderr := make(chan string, 1)
	go func() {
		b, _ := io.ReadAll(testIO.Stderr)
		stderr <- string(b)
	}()
	require.NoError(t, RecommendSkillsInstall(ctx, noInstalledPlugins, noopInstall))
	testIO.Done()
	assert.Empty(t, <-stderr)
	assert.Empty(t, hintKinds(t, ctx))
}

// PrintSkillsTip prints the tip unless DATABRICKS_NOT_AN_AGENT is set.
func TestPrintSkillsTipNotAnAgent(t *testing.T) {
	ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())
	ctx = telemetry.WithNewLogger(ctx)
	quiet := env.Set(ctx, "DATABRICKS_NOT_AN_AGENT", "1")
	PrintSkillsTip(quiet)
	assert.Empty(t, stderr.String())
	assert.Empty(t, hintKinds(t, quiet))

	PrintSkillsTip(ctx)
	assert.Equal(t, skillsTipText+"\n", stderr.String())
	assert.Equal(t, []protos.AitoolsHintKind{protos.AitoolsHintKindAppsInitTip}, hintKinds(t, ctx))
}

func TestRecommendSkillsInstallInteractiveDecline(t *testing.T) {
	t.Cleanup(autoinstall.ResetDeclined)
	tmpDir := t.TempDir()
	t.Setenv("HOME", tmpDir)
	t.Setenv("USERPROFILE", tmpDir)

	origRegistry := Registry
	Registry = []*Agent{
		{
			Name:        "test-agent",
			DisplayName: "Test Agent",
			ConfigDir:   func(_ context.Context) (string, error) { return tmpDir, nil },
		},
	}
	defer func() { Registry = origRegistry }()

	ctx, testIO := cmdio.SetupTest(t.Context(), cmdio.TestOptions{PromptSupported: true})
	defer testIO.Done()
	ctx = telemetry.WithNewLogger(ctx)

	// Drain stderr so the prompt write doesn't block.
	stderr := make(chan string, 1)
	go func() {
		b, _ := io.ReadAll(testIO.Stderr)
		stderr <- string(b)
	}()

	errc := make(chan error, 1)
	go func() {
		errc <- RecommendSkillsInstall(ctx, noInstalledPlugins, noopInstall)
	}()

	_, err := testIO.Stdin.WriteString("n\n")
	require.NoError(t, err)
	require.NoError(t, testIO.Stdin.Flush())

	assert.NoError(t, <-errc)
	// The prompt is logged when shown, so a declined prompt still counts; the
	// "no" is logged as the answer to it.
	assert.Equal(t, []protos.DatabricksCliLog{
		{AitoolsHintEvent: &protos.AitoolsHintEvent{HintKind: protos.AitoolsHintKindAppsInitPrompt}},
		{AitoolsConsentEvent: &protos.AitoolsConsentEvent{
			Occasion: protos.AitoolsConsentOccasionAppsInitQuestion,
			Answer:   protos.AitoolsConsentAnswerOptedOut,
			Previous: protos.AitoolsStoredConsentUnknown,
		}},
	}, telemetry.BufferedEvents(ctx))
	// The "no" also keeps the automatic install from installing.
	state, err := autoinstall.Load(ctx)
	require.NoError(t, err)
	assert.True(t, state.OptedOut)
	assert.True(t, autoinstall.Declined())
	// The user is told that the answer also holds for later installs.
	testIO.Done()
	assert.Contains(t, <-stderr, "databricks aitools auto-install enable")
}

// A "yes" is the consent to keep the tools up to date, unless the user
// answered before.
func TestRecommendSkillsInstallInteractiveYesStoresTheConsent(t *testing.T) {
	for _, tc := range []struct {
		name  string
		prior autoinstall.Consent
		want  autoinstall.Consent
	}{
		{name: "unknown", prior: autoinstall.ConsentUnknown, want: autoinstall.ConsentGiven},
		{name: "an opt-out stays", prior: autoinstall.ConsentOptedOut, want: autoinstall.ConsentOptedOut},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tmpDir := t.TempDir()
			t.Setenv("HOME", tmpDir)
			t.Setenv("USERPROFILE", tmpDir)

			origRegistry := Registry
			Registry = []*Agent{
				{
					Name:        "test-agent",
					DisplayName: "Test Agent",
					ConfigDir:   func(_ context.Context) (string, error) { return tmpDir, nil },
				},
			}
			defer func() { Registry = origRegistry }()

			ctx, testIO := cmdio.SetupTest(t.Context(), cmdio.TestOptions{PromptSupported: true})
			defer testIO.Done()
			ctx = telemetry.WithNewLogger(ctx)
			if tc.prior != autoinstall.ConsentUnknown {
				_, err := autoinstall.SetConsent(ctx, tc.prior)
				require.NoError(t, err)
			}

			// Drain stderr so the prompt write doesn't block.
			go func() { _, _ = io.Copy(io.Discard, testIO.Stderr) }()

			installed := false
			errc := make(chan error, 1)
			go func() {
				errc <- RecommendSkillsInstall(ctx, noInstalledPlugins, func(context.Context) error {
					installed = true
					return nil
				})
			}()

			_, err := testIO.Stdin.WriteString("y\n")
			require.NoError(t, err)
			require.NoError(t, testIO.Stdin.Flush())

			require.NoError(t, <-errc)
			assert.True(t, installed)
			state, err := autoinstall.Load(ctx)
			require.NoError(t, err)
			assert.Equal(t, tc.want, state.Consent())
		})
	}
}

// The prompt logs the consent event whatever the answer, with the consent
// stored before. A "yes" never replaces an opt-out, so the event of a "yes"
// over one leaves the machine opted out.
func TestRecommendSkillsInstallLogsTheConsentEvent(t *testing.T) {
	for _, tc := range []struct {
		name  string
		prior autoinstall.Consent
		// input is what the user types; empty closes stdin unanswered.
		input        string
		wantAnswer   protos.AitoolsConsentAnswer
		wantPrevious protos.AitoolsStoredConsent
		wantStored   autoinstall.Consent
	}{
		{name: "yes", input: "y\n", wantAnswer: protos.AitoolsConsentAnswerConsented, wantPrevious: protos.AitoolsStoredConsentUnknown, wantStored: autoinstall.ConsentGiven},
		{name: "yes after a yes", prior: autoinstall.ConsentGiven, input: "y\n", wantAnswer: protos.AitoolsConsentAnswerConsented, wantPrevious: protos.AitoolsStoredConsentConsented, wantStored: autoinstall.ConsentGiven},
		{name: "yes keeps an opt-out", prior: autoinstall.ConsentOptedOut, input: "y\n", wantAnswer: protos.AitoolsConsentAnswerConsented, wantPrevious: protos.AitoolsStoredConsentOptedOut, wantStored: autoinstall.ConsentOptedOut},
		{name: "no", input: "n\n", wantAnswer: protos.AitoolsConsentAnswerOptedOut, wantPrevious: protos.AitoolsStoredConsentUnknown, wantStored: autoinstall.ConsentOptedOut},
		{name: "no after a yes", prior: autoinstall.ConsentGiven, input: "n\n", wantAnswer: protos.AitoolsConsentAnswerOptedOut, wantPrevious: protos.AitoolsStoredConsentConsented, wantStored: autoinstall.ConsentOptedOut},
		{name: "closed stdin", input: "", wantAnswer: protos.AitoolsConsentAnswerUnanswered, wantPrevious: protos.AitoolsStoredConsentUnknown, wantStored: autoinstall.ConsentUnknown},
		{name: "closed stdin after a yes", prior: autoinstall.ConsentGiven, input: "", wantAnswer: protos.AitoolsConsentAnswerUnanswered, wantPrevious: protos.AitoolsStoredConsentConsented, wantStored: autoinstall.ConsentGiven},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Cleanup(autoinstall.ResetDeclined)
			tmpDir := t.TempDir()
			t.Setenv("HOME", tmpDir)
			t.Setenv("USERPROFILE", tmpDir)
			origRegistry := Registry
			t.Cleanup(func() { Registry = origRegistry })
			Registry = []*Agent{{
				Name:        "test-agent",
				DisplayName: "Test Agent",
				ConfigDir:   func(_ context.Context) (string, error) { return tmpDir, nil },
			}}
			var stderr strings.Builder
			ctx := cmdio.InContext(t.Context(), cmdio.NewIO(t.Context(), flags.OutputText, cmdio.FakeTTYReader(strings.NewReader(tc.input)), cmdio.FakeTTY(io.Discard), cmdio.FakeTTY(&stderr), "", ""))
			ctx = telemetry.WithNewLogger(ctx)
			if tc.prior != autoinstall.ConsentUnknown {
				_, err := autoinstall.SetConsent(ctx, tc.prior)
				require.NoError(t, err)
			}

			err := RecommendSkillsInstall(ctx, noInstalledPlugins, noopInstall)

			assert.Equal(t, tc.input == "", err != nil, "an unanswered prompt fails: %v", err)
			require.Contains(t, stderr.String(), "Install skills now?")
			assert.Equal(t, []protos.DatabricksCliLog{
				{AitoolsHintEvent: &protos.AitoolsHintEvent{HintKind: protos.AitoolsHintKindAppsInitPrompt}},
				{AitoolsConsentEvent: &protos.AitoolsConsentEvent{
					Occasion: protos.AitoolsConsentOccasionAppsInitQuestion,
					Answer:   tc.wantAnswer,
					Previous: tc.wantPrevious,
				}},
			}, telemetry.BufferedEvents(ctx))
			state, err := autoinstall.Load(ctx)
			require.NoError(t, err)
			assert.Equal(t, tc.wantStored, state.Consent())
		})
	}
}

func TestMaybeVersionCheckTip(t *testing.T) {
	noPlugins := func(context.Context) []string { return nil }
	recordedCodexPlugin := func(context.Context) []string { return []string{NameCodex} }

	for _, tc := range []struct {
		name          string
		agentEnv      []string
		agentDirs     []string
		globalSkills  bool
		claudePlugin  bool
		projectSkills bool
		agentSkills   bool
		fromSubdir    bool
		onDBR         bool
		// codexConfig, when set, is written to Codex's config.toml.
		codexConfig      string
		installedPlugins func(context.Context) []string
		wantTip          bool
	}{
		{name: "agent without tooling", agentDirs: []string{".codex"}, installedPlugins: noPlugins, wantTip: true},
		{name: "no agent detected", installedPlugins: noPlugins},
		{name: "plugin in agent manifest", agentDirs: []string{".claude"}, claudePlugin: true, installedPlugins: noPlugins},
		{
			name:             "plugin recorded in install state but absent from the agent's home",
			agentDirs:        []string{".codex"},
			installedPlugins: recordedCodexPlugin,
			wantTip:          true,
		},
		{
			name:             "plugin recorded in install state, agent config unreadable",
			agentDirs:        []string{".codex"},
			codexConfig:      "[plugins\n",
			installedPlugins: recordedCodexPlugin,
		},
		{name: "global skills", agentDirs: []string{".kiro"}, globalSkills: true, installedPlugins: noPlugins},
		{name: "project skills", agentDirs: []string{".kiro"}, projectSkills: true, installedPlugins: noPlugins},
		{name: "project skills at the repository root, run from a subdirectory", agentDirs: []string{".kiro"}, projectSkills: true, fromSubdir: true, installedPlugins: noPlugins},
		{name: "skills only in the agent's own skills dir", agentDirs: []string{".cursor"}, agentSkills: true, installedPlugins: noPlugins},
		{name: "databricks runtime", agentDirs: []string{".codex"}, onDBR: true, installedPlugins: noPlugins},
		{name: "claude code caller is left to MaybeHint", agentEnv: []string{"CLAUDECODE", "1"}, agentDirs: []string{".claude"}, installedPlugins: noPlugins},
		{name: "codex caller is left to MaybeHint", agentEnv: []string{"CODEX_CI", "1"}, agentDirs: []string{".codex"}, installedPlugins: noPlugins},
		{name: "not an agent is silent", agentEnv: []string{"DATABRICKS_NOT_AN_AGENT", "1"}, agentDirs: []string{".codex"}, installedPlugins: noPlugins},
		{name: "several agents calling get the tip, since MaybeHint skips them", agentEnv: []string{"CLAUDECODE", "1", "CODEX_CI", "1"}, agentDirs: []string{".codex"}, installedPlugins: noPlugins, wantTip: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			testutil.SetAgentEnv(t, append([]string{"HOME", home, "USERPROFILE", home}, tc.agentEnv...)...)
			project := t.TempDir()
			if tc.fromSubdir {
				// The walk up to the repository root stops at the nearest .git.
				require.NoError(t, os.Mkdir(filepath.Join(project, ".git"), 0o755))
				subdir := filepath.Join(project, "src")
				require.NoError(t, os.Mkdir(subdir, 0o755))
				t.Chdir(subdir)
			} else {
				t.Chdir(project)
			}
			for _, dir := range tc.agentDirs {
				require.NoError(t, os.MkdirAll(filepath.Join(home, dir), 0o755))
			}
			if tc.claudePlugin {
				writePluginManifest(t, home, `{"plugins":{"databricks@claude-plugins-official":[{"version":"0.2.6"}]}}`)
			}
			if tc.codexConfig != "" {
				require.NoError(t, os.WriteFile(filepath.Join(home, ".codex", "config.toml"), []byte(tc.codexConfig), 0o600))
			}
			if tc.globalSkills {
				require.NoError(t, os.MkdirAll(filepath.Join(home, CanonicalSkillsDir, "databricks"), 0o755))
			}
			if tc.projectSkills {
				require.NoError(t, os.MkdirAll(filepath.Join(project, ".kiro", "skills", "databricks-apps"), 0o755))
			}
			if tc.agentSkills {
				require.NoError(t, os.MkdirAll(filepath.Join(home, ".cursor", "skills", "databricks-apps"), 0o755))
			}

			ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())
			ctx = dbr.MockRuntime(ctx, dbr.Environment{IsDbr: tc.onDBR})
			MaybeVersionCheckTip(ctx, tc.installedPlugins)
			if tc.wantTip {
				assert.Equal(t, skillsTipText+"\n", stderr.String())
			} else {
				assert.Empty(t, stderr.String())
			}
		})
	}
}

// withAgentFeaturesDisabled sets DATABRICKS_CLI_DISABLE_AGENT_FEATURES on ctx to
// value. TestMain's hostenv.Isolate already unsets the host's DATABRICKS_* variables.
func withAgentFeaturesDisabled(ctx context.Context, value string) context.Context {
	return env.Set(ctx, skills.AgentFeaturesDisabledEnv, value)
}

// DATABRICKS_CLI_DISABLE_AGENT_FEATURES turns the apps init tip off with the rest
// of the agent features: no tip, no event, and nothing installed. Unset, the
// same call prints the tip.
func TestRecommendSkillsInstallAgentFeaturesDisabled(t *testing.T) {
	for _, tc := range []struct {
		name     string
		disabled string
		wantTip  bool
	}{
		{name: "unset", wantTip: true},
		{name: "set", disabled: "1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			testutil.SetAgentEnv(t, "HOME", home, "USERPROFILE", home, "CLAUDECODE", "1")
			claudeDir := filepath.Join(home, ".claude")
			require.NoError(t, os.MkdirAll(claudeDir, 0o755))
			origRegistry := Registry
			Registry = []*Agent{agentWithConfigDir(claudeDir)}
			defer func() { Registry = origRegistry }()

			ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())
			ctx = telemetry.WithNewLogger(ctx)
			ctx = withAgentFeaturesDisabled(ctx, tc.disabled)

			installed := false
			err := RecommendSkillsInstall(ctx, noInstalledPlugins, func(context.Context) error {
				installed = true
				return nil
			})
			require.NoError(t, err)
			assert.False(t, installed)
			if tc.wantTip {
				assert.Contains(t, stderr.String(), "databricks aitools install")
				assert.Equal(t, []protos.AitoolsHintKind{protos.AitoolsHintKindAppsInitTip}, hintKinds(t, ctx))
				return
			}
			assert.Empty(t, stderr.String())
			assert.Empty(t, hintKinds(t, ctx))
		})
	}
}

// With DATABRICKS_CLI_DISABLE_AGENT_FEATURES set, an interactive run does not
// prompt: the call returns at once, installs nothing and stores no consent.
func TestRecommendSkillsInstallAgentFeaturesDisabledDoesNotPrompt(t *testing.T) {
	home := t.TempDir()
	testutil.SetAgentEnv(t, "HOME", home, "USERPROFILE", home, "CLAUDECODE", "1")
	claudeDir := filepath.Join(home, ".claude")
	require.NoError(t, os.MkdirAll(claudeDir, 0o755))
	origRegistry := Registry
	Registry = []*Agent{agentWithConfigDir(claudeDir)}
	defer func() { Registry = origRegistry }()

	ctx, testIO := cmdio.SetupTest(t.Context(), cmdio.TestOptions{PromptSupported: true})
	defer testIO.Done()
	ctx = telemetry.WithNewLogger(ctx)
	ctx = withAgentFeaturesDisabled(ctx, "1")
	require.True(t, cmdio.IsPromptSupported(ctx))

	stderr := make(chan string, 1)
	go func() {
		b, _ := io.ReadAll(testIO.Stderr)
		stderr <- string(b)
	}()

	installed := false
	errc := make(chan error, 1)
	go func() {
		errc <- RecommendSkillsInstall(ctx, noInstalledPlugins, func(context.Context) error {
			installed = true
			return nil
		})
	}()
	select {
	case err := <-errc:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("RecommendSkillsInstall waits for an answer to a prompt")
	}
	testIO.Done()
	assert.Empty(t, <-stderr)
	assert.False(t, installed)
	assert.Empty(t, hintKinds(t, ctx))
	state, err := autoinstall.Load(ctx)
	require.NoError(t, err)
	assert.Equal(t, autoinstall.ConsentUnknown, state.Consent())
	assert.False(t, state.OptedOut)
}

// PrintSkillsTip prints nothing and logs no event while
// DATABRICKS_CLI_DISABLE_AGENT_FEATURES is set; unset, it prints the tip.
func TestPrintSkillsTipAgentFeaturesDisabled(t *testing.T) {
	for _, tc := range []struct {
		name     string
		disabled string
		want     bool
	}{
		{name: "unset", want: true},
		{name: "set", disabled: "1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())
			ctx = telemetry.WithNewLogger(ctx)
			ctx = withAgentFeaturesDisabled(ctx, tc.disabled)

			PrintSkillsTip(ctx)
			if tc.want {
				assert.Equal(t, skillsTipText+"\n", stderr.String())
				assert.Equal(t, []protos.AitoolsHintKind{protos.AitoolsHintKindAppsInitTip}, hintKinds(t, ctx))
				return
			}
			assert.Empty(t, stderr.String())
			assert.Empty(t, hintKinds(t, ctx))
		})
	}
}

// noInstalledPlugins is the installedPlugins argument to
// HasDatabricksToolingInstalled for a CLI install state that records no plugin.
func noInstalledPlugins(context.Context) []string { return nil }
