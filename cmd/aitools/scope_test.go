package aitools

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/databricks/cli/libs/aitools/installer"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/telemetry/protos"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupScopeTest(t *testing.T) (globalDir, projectDir string) {
	t.Helper()
	homeDir := t.TempDir()
	projectRoot := t.TempDir()
	globalDir = filepath.Join(homeDir, ".databricks", "aitools", "skills")
	projectDir = filepath.Join(projectRoot, ".databricks", "aitools", "skills")
	return globalDir, projectDir
}

func installGlobalState(t *testing.T, globalDir string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(globalDir, 0o755))
	require.NoError(t, installer.SaveState(globalDir, &installer.InstallState{
		SchemaVersion: 1,
		Release:       "v0.1.0",
		Skills:        map[string]string{"test-skill": "1.0.0"},
	}))
}

func installProjectState(t *testing.T, projectDir string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(projectDir, 0o755))
	require.NoError(t, installer.SaveState(projectDir, &installer.InstallState{
		SchemaVersion: 1,
		Release:       "v0.1.0",
		Skills:        map[string]string{"test-skill": "1.0.0"},
		Scope:         installer.ScopeProject,
	}))
}

func nonInteractiveCtx(t *testing.T) context.Context {
	t.Helper()
	return cmdio.MockDiscard(t.Context())
}

func interactiveCtx(t *testing.T) (context.Context, func()) {
	t.Helper()
	ctx, test := cmdio.SetupTest(t.Context(), cmdio.TestOptions{PromptSupported: true})

	drain := func(r *bufio.Reader) {
		buf := make([]byte, 4096)
		for {
			_, err := r.Read(buf)
			if err != nil {
				return
			}
		}
	}
	go drain(test.Stdout)
	go drain(test.Stderr)

	return ctx, test.Done
}

// interactiveCtxWithStderr is a context whose prompts look supported and
// whose stderr is kept in the returned buffer. Stdin is empty.
func interactiveCtxWithStderr(t *testing.T) (context.Context, *bytes.Buffer) {
	var stderr bytes.Buffer
	return cmdio.InContext(t.Context(), cmdio.NewTestIO(strings.NewReader(""), io.Discard, &stderr)), &stderr
}

// --- parseScopeFlag tests ---

func TestParseScopeFlag(t *testing.T) {
	tests := []struct {
		name      string
		scope     string
		project   bool
		global    bool
		allowBoth bool
		wantProj  bool
		wantGlob  bool
		wantErr   string
	}{
		{name: "unset", scope: ""},
		{name: "legacy project only", project: true, wantProj: true},
		{name: "legacy global only", global: true, wantGlob: true},
		{name: "legacy both passthrough", project: true, global: true, wantProj: true, wantGlob: true},
		{name: "scope project", scope: "project", wantProj: true},
		{name: "scope global", scope: "global", wantGlob: true},
		{name: "scope both allowed", scope: "both", allowBoth: true, wantProj: true, wantGlob: true},
		{name: "scope both disallowed", scope: "both", wantErr: "--scope=both is not supported"},
		{name: "scope invalid value with allowBoth", scope: "all", allowBoth: true, wantErr: `invalid --scope "all": must be one of project, global, both`},
		{name: "scope invalid value without allowBoth omits both from error", scope: "all", wantErr: `invalid --scope "all": must be one of project, global`},
		{name: "scope conflicts with project", scope: "project", project: true, wantErr: "cannot use --scope with --project or --global"},
		{name: "scope conflicts with global", scope: "global", global: true, wantErr: "cannot use --scope with --project or --global"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			proj, glob, err := parseScopeFlag(tt.scope, tt.project, tt.global, tt.allowBoth)
			if tt.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantProj, proj)
			assert.Equal(t, tt.wantGlob, glob)
		})
	}

	// Stronger check that the without-allowBoth invalid-value branch omits
	// "both" from the error message (the table assertion uses Contains which
	// can't distinguish a substring shared with the allowBoth variant).
	t.Run("invalid scope error message without allowBoth does not mention both", func(t *testing.T) {
		_, _, err := parseScopeFlag("all", false, false, false)
		require.Error(t, err)
		assert.NotContains(t, err.Error(), "both")
	})
}

// --- detectInstalledScopes tests (table-driven) ---

func TestDetectInstalledScopes(t *testing.T) {
	tests := []struct {
		name        string
		installGlob bool
		installProj bool
		wantGlobal  bool
		wantProject bool
	}{
		{"Both", true, true, true, true},
		{"GlobalOnly", true, false, true, false},
		{"ProjectOnly", false, true, false, true},
		{"Neither", false, false, false, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			globalDir, projectDir := setupScopeTest(t)
			if tt.installGlob {
				installGlobalState(t, globalDir)
			}
			if tt.installProj {
				installProjectState(t, projectDir)
			}

			hasGlobal, hasProject, err := detectInstalledScopes(globalDir, projectDir)
			require.NoError(t, err)
			assert.Equal(t, tt.wantGlobal, hasGlobal)
			assert.Equal(t, tt.wantProject, hasProject)
		})
	}
}

// --- checkExplicitProjectScope tests (table-driven) ---

func TestCheckExplicitProjectScope(t *testing.T) {
	tests := []struct {
		name        string
		installGlob bool
		installProj bool
		wantScopes  []string
		wantErr     string
	}{
		{
			name:        "ProjectPresent",
			installProj: true,
			wantScopes:  []string{installer.ScopeProject},
		},
		{
			name:    "ProjectMissing",
			wantErr: "no project-scoped skills found",
		},
		{
			name:        "ProjectMissingWithGlobalHint",
			installGlob: true,
			wantErr:     "Global skills are installed",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			globalDir, projectDir := setupScopeTest(t)
			if tt.installGlob {
				installGlobalState(t, globalDir)
			}
			if tt.installProj {
				installProjectState(t, projectDir)
			}

			hasGlobal, hasProject, err := detectInstalledScopes(globalDir, projectDir)
			require.NoError(t, err)

			scopes, err := checkExplicitProjectScope("update", projectDir, hasGlobal, hasProject)
			if tt.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.wantErr)
			} else {
				require.NoError(t, err)
				assert.Equal(t, tt.wantScopes, scopes)
			}
		})
	}
}

// --- cross-scope hint tests ---

func TestCrossScopeHint(t *testing.T) {
	tests := []struct {
		name      string
		scope     string
		verb      string
		hasGlobal bool
		hasProj   bool
		wantHint  string
	}{
		{
			name:      "ProjectMissingHintsGlobalUpdate",
			scope:     installer.ScopeProject,
			verb:      "update",
			hasGlobal: true,
			wantHint:  "with --scope=global to update those",
		},
		{
			name:      "ProjectMissingHintsGlobalUninstall",
			scope:     installer.ScopeProject,
			verb:      "uninstall",
			hasGlobal: true,
			wantHint:  "with --scope=global to uninstall those",
		},
		{
			name:     "GlobalMissingHintsProject",
			scope:    installer.ScopeGlobal,
			verb:     "update",
			hasProj:  true,
			wantHint: "with --scope=project to update those",
		},
		{
			name:  "NeitherInstalledNoHint",
			scope: installer.ScopeProject,
			verb:  "update",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hint := crossScopeHint(tt.scope, tt.verb, tt.hasGlobal, tt.hasProj)
			if tt.wantHint != "" {
				assert.Contains(t, hint, tt.wantHint)
			} else {
				assert.Empty(t, hint)
			}
		})
	}
}

// --- scopeNotInstalledError tests ---

func TestScopeNotInstalledErrorProjectIncludesPath(t *testing.T) {
	projectDir := "/some/project/.databricks/aitools/skills"
	err := scopeNotInstalledError(installer.ScopeProject, "update", projectDir, false, false)
	assert.Contains(t, err.Error(), "no project-scoped skills found")
	assert.Contains(t, err.Error(), "install --scope=project")
	assert.Contains(t, err.Error(), "Expected location:")
	assert.Contains(t, err.Error(), "/some/project/.databricks/aitools/skills/")
}

func TestScopeNotInstalledErrorGlobal(t *testing.T) {
	err := scopeNotInstalledError(installer.ScopeGlobal, "update", "/irrelevant", false, false)
	assert.Contains(t, err.Error(), "no globally-scoped skills installed")
	assert.Contains(t, err.Error(), "install --scope=global")
}

// --- resolveScopeForUpdate tests ---

func TestResolveScopeForUpdateBothFlagsBothInstalled(t *testing.T) {
	globalDir, projectDir := setupScopeTest(t)
	installGlobalState(t, globalDir)
	installProjectState(t, projectDir)
	ctx := nonInteractiveCtx(t)

	scopes, err := resolveScopeForUpdate(ctx, true, true, globalDir, projectDir, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{installer.ScopeGlobal, installer.ScopeProject}, scopes)
}

func TestResolveScopeForUpdateBothFlagsOnlyGlobalInstalled(t *testing.T) {
	globalDir, projectDir := setupScopeTest(t)
	installGlobalState(t, globalDir)
	ctx := nonInteractiveCtx(t)

	scopes, err := resolveScopeForUpdate(ctx, true, true, globalDir, projectDir, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{installer.ScopeGlobal}, scopes)
}

func TestResolveScopeForUpdateBothFlagsOnlyProjectInstalled(t *testing.T) {
	globalDir, projectDir := setupScopeTest(t)
	installProjectState(t, projectDir)
	ctx := nonInteractiveCtx(t)

	// Only project is installed, so only project is returned.
	scopes, err := resolveScopeForUpdate(ctx, true, true, globalDir, projectDir, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{installer.ScopeProject}, scopes)
}

func TestResolveScopeForUpdateBothFlagsNeitherInstalled(t *testing.T) {
	globalDir, projectDir := setupScopeTest(t)
	ctx := nonInteractiveCtx(t)

	// Neither installed: falls through to global for legacy detection.
	scopes, err := resolveScopeForUpdate(ctx, true, true, globalDir, projectDir, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{installer.ScopeGlobal}, scopes)
}

func TestResolveScopeForUpdateProjectFlagWithState(t *testing.T) {
	globalDir, projectDir := setupScopeTest(t)
	installProjectState(t, projectDir)
	ctx := nonInteractiveCtx(t)

	scopes, err := resolveScopeForUpdate(ctx, true, false, globalDir, projectDir, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{installer.ScopeProject}, scopes)
}

func TestResolveScopeForUpdateGlobalFlagWithState(t *testing.T) {
	globalDir, projectDir := setupScopeTest(t)
	installGlobalState(t, globalDir)
	ctx := nonInteractiveCtx(t)

	scopes, err := resolveScopeForUpdate(ctx, false, true, globalDir, projectDir, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{installer.ScopeGlobal}, scopes)
}

func TestResolveScopeForUpdateProjectFlagNoInstall(t *testing.T) {
	globalDir, projectDir := setupScopeTest(t)
	ctx := nonInteractiveCtx(t)

	_, err := resolveScopeForUpdate(ctx, true, false, globalDir, projectDir, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no project-scoped skills found")
	assert.Contains(t, err.Error(), "install --scope=project")
	assert.Contains(t, err.Error(), "Expected location:")
	assert.Contains(t, err.Error(), ".databricks/aitools/skills/")
}

func TestResolveScopeForUpdateGlobalFlagNoInstall(t *testing.T) {
	globalDir, projectDir := setupScopeTest(t)
	ctx := nonInteractiveCtx(t)

	// Global flag always passes through to installer layer (for legacy install detection).
	scopes, err := resolveScopeForUpdate(ctx, false, true, globalDir, projectDir, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{installer.ScopeGlobal}, scopes)
}

func TestResolveScopeForUpdateNoFlagsGlobalOnly(t *testing.T) {
	globalDir, projectDir := setupScopeTest(t)
	installGlobalState(t, globalDir)
	ctx := nonInteractiveCtx(t)

	scopes, err := resolveScopeForUpdate(ctx, false, false, globalDir, projectDir, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{installer.ScopeGlobal}, scopes)
}

func TestResolveScopeForUpdateNoFlagsProjectOnly(t *testing.T) {
	globalDir, projectDir := setupScopeTest(t)
	installProjectState(t, projectDir)
	ctx := nonInteractiveCtx(t)

	scopes, err := resolveScopeForUpdate(ctx, false, false, globalDir, projectDir, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{installer.ScopeProject}, scopes)
}

func TestResolveScopeForUpdateNoFlagsBothNonInteractive(t *testing.T) {
	globalDir, projectDir := setupScopeTest(t)
	installGlobalState(t, globalDir)
	installProjectState(t, projectDir)
	ctx := nonInteractiveCtx(t)

	_, err := resolveScopeForUpdate(ctx, false, false, globalDir, projectDir, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "skills are installed in both global and project scopes")
	assert.Contains(t, err.Error(), "--scope=global")
	assert.Contains(t, err.Error(), "--scope=project")
}

func TestResolveScopeForUpdateNoFlagsBothInteractive(t *testing.T) {
	isolateAgents(t)
	globalDir, projectDir := setupScopeTest(t)
	installGlobalState(t, globalDir)
	installProjectState(t, projectDir)

	orig := promptUpdateScopeSelection
	t.Cleanup(func() { promptUpdateScopeSelection = orig })
	promptCalled := false
	promptUpdateScopeSelection = func(_ context.Context) ([]string, error) {
		promptCalled = true
		return []string{installer.ScopeGlobal}, nil
	}

	ctx, done := interactiveCtx(t)
	defer done()

	scopes, err := resolveScopeForUpdate(ctx, false, false, globalDir, projectDir, nil)
	require.NoError(t, err)
	assert.True(t, promptCalled)
	assert.Equal(t, []string{installer.ScopeGlobal}, scopes)
}

func TestResolveScopeForUpdateNoFlagsBothAgentCaller(t *testing.T) {
	// Agents run commands in a pseudo-terminal, where prompts look supported
	// but nobody answers them. An agent caller gets the --scope error, as a
	// run without a terminal does, instead of the picker.
	isolateAgents(t, "CLAUDECODE", "1")
	globalDir, projectDir := setupScopeTest(t)
	installGlobalState(t, globalDir)
	installProjectState(t, projectDir)

	orig := promptUpdateScopeSelection
	t.Cleanup(func() { promptUpdateScopeSelection = orig })
	promptUpdateScopeSelection = func(_ context.Context) ([]string, error) {
		t.Error("update scope picker shown to an agent caller")
		return nil, assert.AnError
	}

	ctx, stderr := interactiveCtxWithStderr(t)
	_, err := resolveScopeForUpdate(ctx, false, false, globalDir, projectDir, nil)
	require.EqualError(t, err, "skills are installed in both global and project scopes; use --scope=global, --scope=project, or --scope=both to specify which to update")
	assert.Equal(t, protos.AitoolsErrorCategoryInvalidFlags, installer.ClassifyInstallError(err))
	assert.Equal(t, "No prompts shown because a coding agent (claude-code) was detected.\n", stderr.String())
}

func TestResolveScopeForUpdateNoFlagsNeitherInstalled(t *testing.T) {
	globalDir, projectDir := setupScopeTest(t)
	ctx := nonInteractiveCtx(t)

	// Falls through to global so the installer layer can handle legacy installs.
	scopes, err := resolveScopeForUpdate(ctx, false, false, globalDir, projectDir, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{installer.ScopeGlobal}, scopes)
}

// The install state picks the scopes: a plugin installed outside aitools in
// another scope does not make the choice ambiguous.
func TestResolveScopeForUpdateUnrecordedScopesWithState(t *testing.T) {
	globalDir, projectDir := setupScopeTest(t)
	installProjectState(t, projectDir)
	ctx := nonInteractiveCtx(t)

	scopes, err := resolveScopeForUpdate(ctx, false, false, globalDir, projectDir, []string{installer.ScopeGlobal})
	require.NoError(t, err)
	assert.Equal(t, []string{installer.ScopeProject}, scopes)

	// A scope flag still needs install state in a scope that has none.
	globalDir, projectDir = setupScopeTest(t)
	installGlobalState(t, globalDir)
	_, err = resolveScopeForUpdate(ctx, true, false, globalDir, projectDir, []string{installer.ScopeProject})
	assert.ErrorIs(t, err, installer.ErrNothingInstalled)
}

// Without install state, the scopes of the plugins installed outside aitools
// are checked.
func TestResolveScopeForUpdateUnrecordedScopesWithoutState(t *testing.T) {
	tests := []struct {
		name       string
		project    bool
		global     bool
		unrecorded []string
		want       []string
	}{
		{"project, no flags", false, false, []string{installer.ScopeProject}, []string{installer.ScopeProject}},
		{"both, no flags", false, false, []string{installer.ScopeGlobal, installer.ScopeProject}, []string{installer.ScopeGlobal, installer.ScopeProject}},
		{"project, project flag", true, false, []string{installer.ScopeProject}, []string{installer.ScopeProject}},
		{"both, both flags", true, true, []string{installer.ScopeGlobal, installer.ScopeProject}, []string{installer.ScopeGlobal, installer.ScopeProject}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			globalDir, projectDir := setupScopeTest(t)
			scopes, err := resolveScopeForUpdate(nonInteractiveCtx(t), tc.project, tc.global, globalDir, projectDir, tc.unrecorded)
			require.NoError(t, err)
			assert.Equal(t, tc.want, scopes)
		})
	}
}

// --- resolveScopeForUninstall tests ---

func TestResolveScopeForUninstallBothFlagsError(t *testing.T) {
	globalDir, projectDir := setupScopeTest(t)
	ctx := nonInteractiveCtx(t)

	_, err := resolveScopeForUninstall(ctx, true, true, globalDir, projectDir)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "cannot uninstall both scopes at once")
}

func TestResolveScopeForUninstallProjectFlagWithState(t *testing.T) {
	globalDir, projectDir := setupScopeTest(t)
	installProjectState(t, projectDir)
	ctx := nonInteractiveCtx(t)

	scope, err := resolveScopeForUninstall(ctx, true, false, globalDir, projectDir)
	require.NoError(t, err)
	assert.Equal(t, installer.ScopeProject, scope)
}

func TestResolveScopeForUninstallGlobalFlagWithState(t *testing.T) {
	globalDir, projectDir := setupScopeTest(t)
	installGlobalState(t, globalDir)
	ctx := nonInteractiveCtx(t)

	scope, err := resolveScopeForUninstall(ctx, false, true, globalDir, projectDir)
	require.NoError(t, err)
	assert.Equal(t, installer.ScopeGlobal, scope)
}

func TestResolveScopeForUninstallProjectFlagNoInstall(t *testing.T) {
	globalDir, projectDir := setupScopeTest(t)
	ctx := nonInteractiveCtx(t)

	_, err := resolveScopeForUninstall(ctx, true, false, globalDir, projectDir)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no project-scoped skills found")
	assert.Contains(t, err.Error(), "install --scope=project")
	assert.Contains(t, err.Error(), "Expected location:")
}

func TestResolveScopeForUninstallGlobalFlagNoInstall(t *testing.T) {
	globalDir, projectDir := setupScopeTest(t)
	ctx := nonInteractiveCtx(t)

	// Global flag always passes through to installer layer (for legacy install detection).
	scope, err := resolveScopeForUninstall(ctx, false, true, globalDir, projectDir)
	require.NoError(t, err)
	assert.Equal(t, installer.ScopeGlobal, scope)
}

func TestResolveScopeForUninstallNoFlagsGlobalOnly(t *testing.T) {
	globalDir, projectDir := setupScopeTest(t)
	installGlobalState(t, globalDir)
	ctx := nonInteractiveCtx(t)

	scope, err := resolveScopeForUninstall(ctx, false, false, globalDir, projectDir)
	require.NoError(t, err)
	assert.Equal(t, installer.ScopeGlobal, scope)
}

func TestResolveScopeForUninstallNoFlagsProjectOnly(t *testing.T) {
	globalDir, projectDir := setupScopeTest(t)
	installProjectState(t, projectDir)
	ctx := nonInteractiveCtx(t)

	scope, err := resolveScopeForUninstall(ctx, false, false, globalDir, projectDir)
	require.NoError(t, err)
	assert.Equal(t, installer.ScopeProject, scope)
}

func TestResolveScopeForUninstallNoFlagsBothNonInteractive(t *testing.T) {
	globalDir, projectDir := setupScopeTest(t)
	installGlobalState(t, globalDir)
	installProjectState(t, projectDir)
	ctx := nonInteractiveCtx(t)

	_, err := resolveScopeForUninstall(ctx, false, false, globalDir, projectDir)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "skills are installed in both global and project scopes")
	assert.Contains(t, err.Error(), "--scope=global")
	assert.Contains(t, err.Error(), "--scope=project")
}

func TestResolveScopeForUninstallNoFlagsBothInteractive(t *testing.T) {
	isolateAgents(t)
	globalDir, projectDir := setupScopeTest(t)
	installGlobalState(t, globalDir)
	installProjectState(t, projectDir)

	orig := promptUninstallScopeSelection
	t.Cleanup(func() { promptUninstallScopeSelection = orig })
	promptCalled := false
	promptUninstallScopeSelection = func(_ context.Context) (string, error) {
		promptCalled = true
		return installer.ScopeProject, nil
	}

	ctx, done := interactiveCtx(t)
	defer done()

	scope, err := resolveScopeForUninstall(ctx, false, false, globalDir, projectDir)
	require.NoError(t, err)
	assert.True(t, promptCalled)
	assert.Equal(t, installer.ScopeProject, scope)
}

func TestResolveScopeForUninstallNoFlagsBothAgentCaller(t *testing.T) {
	isolateAgents(t, "CODEX_CI", "1")
	globalDir, projectDir := setupScopeTest(t)
	installGlobalState(t, globalDir)
	installProjectState(t, projectDir)

	orig := promptUninstallScopeSelection
	t.Cleanup(func() { promptUninstallScopeSelection = orig })
	promptUninstallScopeSelection = func(_ context.Context) (string, error) {
		t.Error("uninstall scope picker shown to an agent caller")
		return "", assert.AnError
	}

	ctx, stderr := interactiveCtxWithStderr(t)
	_, err := resolveScopeForUninstall(ctx, false, false, globalDir, projectDir)
	require.EqualError(t, err, "skills are installed in both global and project scopes; use --scope=global or --scope=project to specify which to uninstall")
	assert.Equal(t, protos.AitoolsErrorCategoryInvalidFlags, installer.ClassifyInstallError(err))
	assert.Equal(t, "No prompts shown because a coding agent (codex) was detected.\n", stderr.String())
}

func TestResolveScopeForUninstallNoFlagsNeitherInstalled(t *testing.T) {
	globalDir, projectDir := setupScopeTest(t)
	ctx := nonInteractiveCtx(t)

	// Falls through to global so the installer layer can handle legacy installs.
	scope, err := resolveScopeForUninstall(ctx, false, false, globalDir, projectDir)
	require.NoError(t, err)
	assert.Equal(t, installer.ScopeGlobal, scope)
}

// --- legacy global install passthrough tests ---

func TestResolveScopeForUpdateGlobalFlagLegacyInstall(t *testing.T) {
	globalDir, projectDir := setupScopeTest(t)
	// Create skill directories on disk but no .state.json (legacy install).
	legacyDir := filepath.Join(globalDir, "some-skill")
	require.NoError(t, os.MkdirAll(legacyDir, 0o755))
	ctx := nonInteractiveCtx(t)

	// Global flag should pass through to installer layer, not block on missing state.
	scopes, err := resolveScopeForUpdate(ctx, false, true, globalDir, projectDir, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{installer.ScopeGlobal}, scopes)
}

func TestResolveScopeForUninstallGlobalFlagLegacyInstall(t *testing.T) {
	globalDir, projectDir := setupScopeTest(t)
	// Create skill directories on disk but no .state.json (legacy install).
	legacyDir := filepath.Join(globalDir, "some-skill")
	require.NoError(t, os.MkdirAll(legacyDir, 0o755))
	ctx := nonInteractiveCtx(t)

	// Global flag should pass through to installer layer, not block on missing state.
	scope, err := resolveScopeForUninstall(ctx, false, true, globalDir, projectDir)
	require.NoError(t, err)
	assert.Equal(t, installer.ScopeGlobal, scope)
}

func TestResolveScopeForUpdateBothFlagsLegacyGlobal(t *testing.T) {
	globalDir, projectDir := setupScopeTest(t)
	// Global has a legacy install (dirs on disk, no state), project has state.
	legacyDir := filepath.Join(globalDir, "some-skill")
	require.NoError(t, os.MkdirAll(legacyDir, 0o755))
	installProjectState(t, projectDir)
	ctx := nonInteractiveCtx(t)

	// Legacy global has no state, so only project (which has state) is included.
	scopes, err := resolveScopeForUpdate(ctx, true, true, globalDir, projectDir, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{installer.ScopeProject}, scopes)
}

// --- uninstall cross-scope hint verb tests ---

func TestResolveScopeForUninstallProjectFlagHintsUninstall(t *testing.T) {
	globalDir, projectDir := setupScopeTest(t)
	installGlobalState(t, globalDir)
	ctx := nonInteractiveCtx(t)

	// Project flag with no project state should hint about global using "uninstall" verb.
	_, err := resolveScopeForUninstall(ctx, true, false, globalDir, projectDir)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "with --scope=global to uninstall those")
}

func TestResolveScopeForUpdateProjectFlagHintsUpdate(t *testing.T) {
	globalDir, projectDir := setupScopeTest(t)
	installGlobalState(t, globalDir)
	ctx := nonInteractiveCtx(t)

	// Project flag with no project state should hint about global using "update" verb.
	_, err := resolveScopeForUpdate(ctx, true, false, globalDir, projectDir, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "with --scope=global to update those")
}

// TestDetectInstalledScopesIgnoresMCPOnlyState checks that MCP records alone do not make a scope
// installed.
func TestDetectInstalledScopesIgnoresMCPOnlyState(t *testing.T) {
	globalDir, projectDir := setupScopeTest(t)
	require.NoError(t, installer.SaveMCPState(globalDir, &installer.MCPState{Servers: []installer.MCPEntry{{Name: "github-logfood"}}}))

	hasGlobal, hasProject, err := detectInstalledScopes(globalDir, projectDir)
	require.NoError(t, err)
	assert.False(t, hasGlobal)
	assert.False(t, hasProject)

	_, err = checkExplicitProjectScope("update", projectDir, false, false)
	assert.Error(t, err)
}

func TestDetectInstalledScopesProjectDirIsGlobalDir(t *testing.T) {
	globalDir, _ := setupScopeTest(t)
	installGlobalState(t, globalDir)

	hasGlobal, hasProject, err := detectInstalledScopes(globalDir, globalDir)
	require.NoError(t, err)
	assert.True(t, hasGlobal)
	assert.False(t, hasProject)
}

func TestDetectInstalledScopesProjectDirIsGlobalDirWithProjectState(t *testing.T) {
	globalDir, _ := setupScopeTest(t)
	installProjectState(t, globalDir)

	hasGlobal, hasProject, err := detectInstalledScopes(globalDir, globalDir)
	require.NoError(t, err)
	assert.False(t, hasGlobal)
	assert.True(t, hasProject)
}

func TestDetectInstalledScopesProjectDirIsGlobalDirNotInstalled(t *testing.T) {
	globalDir, _ := setupScopeTest(t)

	hasGlobal, hasProject, err := detectInstalledScopes(globalDir, globalDir)
	require.NoError(t, err)
	assert.False(t, hasGlobal)
	assert.False(t, hasProject)
}

func TestDetectInstalledScopesProjectDirIsSymlinkToGlobalDir(t *testing.T) {
	globalDir, _ := setupScopeTest(t)
	installGlobalState(t, globalDir)

	link := filepath.Join(t.TempDir(), "home-link")
	if err := os.Symlink(filepath.Dir(filepath.Dir(filepath.Dir(globalDir))), link); err != nil {
		t.Skipf("symlinks not supported: %v", err)
	}
	projectDir := filepath.Join(link, ".databricks", "aitools", "skills")

	hasGlobal, hasProject, err := detectInstalledScopes(globalDir, projectDir)
	require.NoError(t, err)
	assert.True(t, hasGlobal)
	assert.False(t, hasProject)
}

func TestResolveScopeForUpdateNoFlagsFromHomeDirInteractive(t *testing.T) {
	globalDir, _ := setupScopeTest(t)
	installGlobalState(t, globalDir)
	ctx, cleanup := interactiveCtx(t)
	defer cleanup()

	orig := promptUpdateScopeSelection
	t.Cleanup(func() { promptUpdateScopeSelection = orig })
	promptUpdateScopeSelection = func(context.Context) ([]string, error) {
		t.Fatal("scope prompt must not be shown when the project directory is the global directory")
		return nil, nil
	}

	scopes, err := resolveScopeForUpdate(ctx, false, false, globalDir, globalDir, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{installer.ScopeGlobal}, scopes)
}

func TestResolveScopeForUninstallNoFlagsFromHomeDirInteractive(t *testing.T) {
	globalDir, _ := setupScopeTest(t)
	installGlobalState(t, globalDir)
	ctx, cleanup := interactiveCtx(t)
	defer cleanup()

	orig := promptUninstallScopeSelection
	t.Cleanup(func() { promptUninstallScopeSelection = orig })
	promptUninstallScopeSelection = func(context.Context) (string, error) {
		t.Fatal("scope prompt must not be shown when the project directory is the global directory")
		return "", nil
	}

	scope, err := resolveScopeForUninstall(ctx, false, false, globalDir, globalDir)
	require.NoError(t, err)
	assert.Equal(t, installer.ScopeGlobal, scope)
}

func TestResolveScopeForUninstallNoFlagsFromHomeDirWithProjectState(t *testing.T) {
	globalDir, _ := setupScopeTest(t)
	installProjectState(t, globalDir)
	ctx, cleanup := interactiveCtx(t)
	defer cleanup()

	orig := promptUninstallScopeSelection
	t.Cleanup(func() { promptUninstallScopeSelection = orig })
	promptUninstallScopeSelection = func(context.Context) (string, error) {
		t.Fatal("scope prompt must not be shown when the project directory is the global directory")
		return "", nil
	}

	scope, err := resolveScopeForUninstall(ctx, false, false, globalDir, globalDir)
	require.NoError(t, err)
	assert.Equal(t, installer.ScopeProject, scope)
}

func TestResolveScopeForExplicitProjectFromHomeDirWithGlobalState(t *testing.T) {
	globalDir, _ := setupScopeTest(t)
	installGlobalState(t, globalDir)
	ctx := nonInteractiveCtx(t)

	_, err := resolveScopeForUpdate(ctx, true, false, globalDir, globalDir, nil)
	require.ErrorIs(t, err, installer.ErrNothingInstalled)
	assert.Contains(t, err.Error(), "Global skills are installed")

	_, err = resolveScopeForUninstall(ctx, true, false, globalDir, globalDir)
	require.ErrorIs(t, err, installer.ErrNothingInstalled)
	assert.Contains(t, err.Error(), "Global skills are installed")
}

func TestResolveScopeForExplicitGlobalFromHomeDirWithProjectState(t *testing.T) {
	globalDir, _ := setupScopeTest(t)
	installProjectState(t, globalDir)
	ctx := nonInteractiveCtx(t)

	_, err := resolveScopeForUpdate(ctx, false, true, globalDir, globalDir, nil)
	require.ErrorIs(t, err, installer.ErrNothingInstalled)
	assert.Contains(t, err.Error(), "Project-scoped skills are installed")

	_, err = resolveScopeForUninstall(ctx, false, true, globalDir, globalDir)
	require.ErrorIs(t, err, installer.ErrNothingInstalled)
	assert.Contains(t, err.Error(), "Project-scoped skills are installed")
}

func TestResolveScopeForExplicitGlobalFromHomeDirWithNoStateAllowsLegacy(t *testing.T) {
	globalDir, _ := setupScopeTest(t)
	ctx := nonInteractiveCtx(t)

	scopes, err := resolveScopeForUpdate(ctx, false, true, globalDir, globalDir, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{installer.ScopeGlobal}, scopes)

	scope, err := resolveScopeForUninstall(ctx, false, true, globalDir, globalDir)
	require.NoError(t, err)
	assert.Equal(t, installer.ScopeGlobal, scope)
}

func TestResolveScopeForUpdateBothFlagsFromHomeDirUpdatesGlobalOnce(t *testing.T) {
	globalDir, _ := setupScopeTest(t)
	installGlobalState(t, globalDir)
	ctx := nonInteractiveCtx(t)

	scopes, err := resolveScopeForUpdate(ctx, true, true, globalDir, globalDir, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{installer.ScopeGlobal}, scopes)
}

func TestDefaultPromptScopeSelectionFromHomeDirReturnsGlobal(t *testing.T) {
	home := t.TempDir()
	t.Chdir(home)
	ctx := env.WithUserHomeDir(t.Context(), home)

	// Reaching the prompt would panic: the context has no cmdio.
	scope, err := defaultPromptScopeSelection(ctx)
	require.NoError(t, err)
	assert.Equal(t, installer.ScopeGlobal, scope)
}

func TestDefaultPromptScopeSelectionFromSymlinkedHomeDirReturnsGlobal(t *testing.T) {
	home := t.TempDir()
	link := filepath.Join(t.TempDir(), "home-link")
	if err := os.Symlink(home, link); err != nil {
		t.Skipf("symlinks not supported: %v", err)
	}
	t.Chdir(link)
	ctx := env.WithUserHomeDir(t.Context(), home)

	scope, err := defaultPromptScopeSelection(ctx)
	require.NoError(t, err)
	assert.Equal(t, installer.ScopeGlobal, scope)
}

func TestDefaultPromptScopeSelectionFromSymlinkedDatabricksDirReturnsGlobal(t *testing.T) {
	home := t.TempDir()
	globalDatabricks := filepath.Join(home, ".databricks")
	require.NoError(t, os.MkdirAll(globalDatabricks, 0o755))

	other := t.TempDir()
	if err := os.Symlink(globalDatabricks, filepath.Join(other, ".databricks")); err != nil {
		t.Skipf("symlinks not supported: %v", err)
	}
	t.Chdir(other)
	ctx := env.WithUserHomeDir(t.Context(), home)

	scope, err := defaultPromptScopeSelection(ctx)
	require.NoError(t, err)
	assert.Equal(t, installer.ScopeGlobal, scope)
}

func TestDefaultPromptScopeSelectionFromSymlinkedAitoolsDirReturnsGlobal(t *testing.T) {
	home := t.TempDir()
	globalAitools := filepath.Join(home, ".databricks", "aitools")
	require.NoError(t, os.MkdirAll(globalAitools, 0o755))

	other := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(other, ".databricks"), 0o755))
	if err := os.Symlink(globalAitools, filepath.Join(other, ".databricks", "aitools")); err != nil {
		t.Skipf("symlinks not supported: %v", err)
	}
	t.Chdir(other)
	ctx := env.WithUserHomeDir(t.Context(), home)

	scope, err := defaultPromptScopeSelection(ctx)
	require.NoError(t, err)
	assert.Equal(t, installer.ScopeGlobal, scope)
}

func TestDefaultPromptScopeSelectionFromSubdirOfHomePrompts(t *testing.T) {
	home := t.TempDir()
	sub := filepath.Join(home, "repo")
	require.NoError(t, os.MkdirAll(sub, 0o755))
	t.Chdir(sub)

	ctx, test := cmdio.SetupTest(t.Context(), cmdio.TestOptions{
		PromptSupported: true,
		Environ:         map[string]string{"TERM": "dumb"},
	})
	defer test.Done()
	go func() {
		_, _ = io.Copy(io.Discard, test.Stdout)
	}()
	go func() {
		_, _ = io.Copy(io.Discard, test.Stderr)
	}()
	go func() {
		_, _ = test.Stdin.WriteString("2\n")
		_ = test.Stdin.Flush()
	}()

	scope, err := defaultPromptScopeSelection(env.WithUserHomeDir(ctx, home))
	require.NoError(t, err)
	assert.Equal(t, installer.ScopeProject, scope)
}
