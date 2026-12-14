package installer

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/libs/aitools/agents"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/log"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUpdateNoStateReturnsInstallHint(t *testing.T) {
	tmp := setupTestHome(t)
	ctx := cmdio.MockDiscard(t.Context())
	_ = tmp

	src := &mockManifestSource{manifest: testManifest()}
	_, err := UpdateSkills(ctx, src, nil, UpdateOptions{})
	assert.ErrorIs(t, err, ErrNothingInstalled)
	assert.EqualError(t, err, "no skills or plugins installed. Run 'databricks aitools install' to install")
}

// With no agents to update, there is no global-only agent to name, so the
// error points at the install that gives agents project skills instead.
func TestUpdateProjectNoAgentsReturnsInstallHint(t *testing.T) {
	setupTestHome(t)
	t.Chdir(t.TempDir())
	ctx := cmdio.MockDiscard(t.Context())

	src := &mockManifestSource{manifest: testManifest()}
	_, err := UpdateSkills(ctx, src, nil, UpdateOptions{Scope: ScopeProject})
	assert.EqualError(t, err, "no agents have project-scoped skills to update. Run 'databricks aitools install --scope project' to install them; Codex CLI gets project skill files only with --skills-only --agents=codex")
}

// HasOwnSkillsIn counts a symlink into the canonical dir and an unmodified
// copy, not a databricks skill dir another tool wrote.
func TestHasOwnSkillsIn(t *testing.T) {
	root := t.TempDir()
	baseDir := filepath.Join(root, "canonical")
	canonical := filepath.Join(baseDir, "databricks-core")
	require.NoError(t, os.MkdirAll(canonical, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(canonical, "SKILL.md"), []byte("core"), 0o644))
	state := &InstallState{Files: map[string]FileRecord{"databricks-core/SKILL.md": {SHA256: sha("core")}}}

	foreign := filepath.Join(root, "foreign")
	require.NoError(t, os.MkdirAll(filepath.Join(foreign, "databricks-core"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(foreign, "databricks-core", "SKILL.md"), []byte("other"), 0o644))
	assert.False(t, HasOwnSkillsIn(foreign, baseDir, state))
	assert.False(t, HasOwnSkillsIn(filepath.Join(root, "missing"), baseDir, state))

	linked := filepath.Join(root, "linked")
	require.NoError(t, os.MkdirAll(linked, 0o755))
	require.NoError(t, os.Symlink(canonical, filepath.Join(linked, "databricks-core")))
	assert.True(t, HasOwnSkillsIn(linked, baseDir, state))

	copied := filepath.Join(root, "copied")
	require.NoError(t, os.MkdirAll(filepath.Join(copied, "databricks-core"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(copied, "databricks-core", "SKILL.md"), []byte("core"), 0o644))
	assert.True(t, HasOwnSkillsIn(copied, baseDir, state))
}

func TestUpdateLegacyInstallDetected(t *testing.T) {
	tmp := setupTestHome(t)
	ctx := cmdio.MockDiscard(t.Context())

	// Create skills in canonical location but no state file.
	globalDir := filepath.Join(tmp, ".databricks", "aitools", "skills")
	require.NoError(t, os.MkdirAll(filepath.Join(globalDir, "databricks-sql"), 0o755))

	src := &mockManifestSource{manifest: testManifest()}
	_, err := UpdateSkills(ctx, src, nil, UpdateOptions{})
	assert.EqualError(t, err, "found skills from a previous install without state tracking; run 'databricks aitools install' to refresh before updating")
	assert.ErrorIs(t, err, ErrLegacyInstall)
}

func TestUpdateAlreadyUpToDate(t *testing.T) {
	tmp := setupTestHome(t)
	ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())
	setupFetchMock(t)
	t.Setenv("DATABRICKS_SKILLS_REF", testSkillsRef)

	// Install first.
	src := &mockManifestSource{manifest: testManifest()}
	agent := testAgent(tmp)
	require.NoError(t, InstallSkillsForAgents(ctx, src, []*agents.Agent{agent}, InstallOptions{}))

	// Reset stderr.
	stderr.Reset()

	// Update with same release.
	result, err := UpdateSkills(ctx, src, []*agents.Agent{agent}, UpdateOptions{})
	require.NoError(t, err)
	assert.Contains(t, stderr.String(), "Already up to date.")
	assert.Len(t, result.Unchanged, 2)
	assert.Empty(t, result.Updated)
	assert.Empty(t, result.Added)
}

func TestUpdateSkillsFallbackVersions(t *testing.T) {
	for _, force := range []bool{false, true} {
		name := "normal"
		if force {
			name = "force"
		}
		t.Run(name, func(t *testing.T) {
			testSkillsFallbackVersions(t, func(ctx context.Context, src ManifestSource, targetAgents []*agents.Agent) error {
				_, err := UpdateSkills(ctx, src, targetAgents, UpdateOptions{Force: force})
				return err
			})
		})
	}
}

func TestUpdateSkillsRefSelection(t *testing.T) {
	testSkillsRefSelection(t, func(ctx context.Context, src ManifestSource, targetAgents []*agents.Agent) error {
		_, err := UpdateSkills(ctx, src, targetAgents, UpdateOptions{})
		return err
	})
}

func TestUpdateVersionDiffDetected(t *testing.T) {
	tmp := setupTestHome(t)
	ctx := cmdio.MockDiscard(t.Context())
	setupFetchMock(t)
	t.Setenv("DATABRICKS_SKILLS_REF", testSkillsRef)

	// Install with default ref.
	src := &mockManifestSource{manifest: testManifest()}
	agent := testAgent(tmp)
	require.NoError(t, InstallSkillsForAgents(ctx, src, []*agents.Agent{agent}, InstallOptions{}))

	// Simulate a new release by changing the ref.
	t.Setenv("DATABRICKS_SKILLS_REF", "v0.2.0")

	// Updated manifest with new version for one skill.
	updatedManifest := testManifest()
	updatedManifest.Skills["databricks-sql"] = SkillMeta{
		Version: "0.2.0",
		Files:   []string{"SKILL.md"},
	}
	src2 := &mockManifestSource{manifest: updatedManifest}

	result, err := UpdateSkills(ctx, src2, []*agents.Agent{agent}, UpdateOptions{})
	require.NoError(t, err)

	require.Len(t, result.Updated, 1)
	assert.Equal(t, "databricks-sql", result.Updated[0].Name)
	assert.Equal(t, "0.1.0", result.Updated[0].OldVersion)
	assert.Equal(t, "0.2.0", result.Updated[0].NewVersion)

	// databricks-jobs unchanged.
	assert.Contains(t, result.Unchanged, "databricks-jobs")

	// State should be updated.
	globalDir := filepath.Join(tmp, ".databricks", "aitools", "skills")
	state, err := LoadState(globalDir)
	require.NoError(t, err)
	assert.Equal(t, "v0.2.0", state.Release)
	assert.Equal(t, "0.2.0", state.Skills["databricks-sql"])
}

func TestUpdateKeepModifiedKeepsEditedSkill(t *testing.T) {
	tmp := setupTestHome(t)
	ctx := cmdio.MockDiscard(t.Context())
	setupFetchMock(t)
	t.Setenv("DATABRICKS_SKILLS_REF", testSkillsRef)

	src := &mockManifestSource{manifest: testManifest()}
	agent := testAgent(tmp)
	require.NoError(t, InstallSkillsForAgents(ctx, src, []*agents.Agent{agent}, InstallOptions{}))

	// The user edits databricks-sql; a new release updates both skills.
	globalDir := filepath.Join(tmp, ".databricks", "aitools", "skills")
	edited := filepath.Join(globalDir, "databricks-sql", "SKILL.md")
	require.NoError(t, os.WriteFile(edited, []byte("user edit"), 0o644))
	t.Setenv("DATABRICKS_SKILLS_REF", "v0.2.0")
	updatedManifest := testManifest()
	for name, meta := range updatedManifest.Skills {
		meta.Version = "0.2.0"
		updatedManifest.Skills[name] = meta
	}

	result, err := UpdateSkills(ctx, &mockManifestSource{manifest: updatedManifest}, []*agents.Agent{agent}, UpdateOptions{KeepModified: true})
	require.NoError(t, err)

	require.Len(t, result.Updated, 1)
	assert.Equal(t, "databricks-jobs", result.Updated[0].Name)
	assert.Contains(t, result.Unchanged, "databricks-sql")
	data, err := os.ReadFile(edited)
	require.NoError(t, err)
	assert.Equal(t, "user edit", string(data))
	state, err := LoadState(globalDir)
	require.NoError(t, err)
	assert.Equal(t, "0.1.0", state.Skills["databricks-sql"])
	assert.Equal(t, "0.2.0", state.Skills["databricks-jobs"])
}

func TestUpdateNoDowngradeRefusesAnOlderPinnedRelease(t *testing.T) {
	tmp := setupTestHome(t)
	ctx := cmdio.MockDiscard(t.Context())
	setupFetchMock(t)
	t.Setenv("DATABRICKS_SKILLS_REF", "v0.2.0")

	src := &mockManifestSource{manifest: testManifest()}
	agent := testAgent(tmp)
	require.NoError(t, InstallSkillsForAgents(ctx, src, []*agents.Agent{agent}, InstallOptions{}))

	// A pinned older release, as the compatibility manifest pins one. It is
	// refused before its manifest is fetched.
	t.Setenv("DATABRICKS_SKILLS_REF", testSkillsRef)
	unfetchable := &mockManifestSource{fetchErr: errors.New("the manifest was fetched")}
	_, err := UpdateSkills(ctx, unfetchable, []*agents.Agent{agent}, UpdateOptions{NoDowngrade: true})
	assert.ErrorAs(t, err, new(*RefusedError))
	assert.ErrorContains(t, err, "keeping the installed skills 0.2.0, which are newer than the pinned 0.1.5; run 'databricks aitools update' to install 0.1.5")
	globalDir := filepath.Join(tmp, ".databricks", "aitools", "skills")
	state, err := LoadState(globalDir)
	require.NoError(t, err)
	assert.Equal(t, "v0.2.0", state.Release)

	// Without it, the pinned ref is the user's choice.
	_, err = UpdateSkills(ctx, src, []*agents.Agent{agent}, UpdateOptions{})
	require.NoError(t, err)
	state, err = LoadState(globalDir)
	require.NoError(t, err)
	assert.Equal(t, testSkillsRef, state.Release)
}

func TestUpdateNoDowngradeInstallsANewerPinnedRelease(t *testing.T) {
	tmp := setupTestHome(t)
	ctx := cmdio.MockDiscard(t.Context())
	setupFetchMock(t)
	t.Setenv("DATABRICKS_SKILLS_REF", testSkillsRef)

	src := &mockManifestSource{manifest: testManifest()}
	agent := testAgent(tmp)
	require.NoError(t, InstallSkillsForAgents(ctx, src, []*agents.Agent{agent}, InstallOptions{}))

	t.Setenv("DATABRICKS_SKILLS_REF", "v0.2.0")
	_, err := UpdateSkills(ctx, src, []*agents.Agent{agent}, UpdateOptions{NoDowngrade: true})
	require.NoError(t, err)
	state, err := LoadState(filepath.Join(tmp, ".databricks", "aitools", "skills"))
	require.NoError(t, err)
	assert.Equal(t, "v0.2.0", state.Release)
}

func TestUpdateNoDowngradeInstallsAPinnedBranch(t *testing.T) {
	tmp := setupTestHome(t)
	ctx := cmdio.MockDiscard(t.Context())
	setupFetchMock(t)
	t.Setenv("DATABRICKS_SKILLS_REF", "v0.2.0")

	src := &mockManifestSource{manifest: testManifest()}
	agent := testAgent(tmp)
	require.NoError(t, InstallSkillsForAgents(ctx, src, []*agents.Agent{agent}, InstallOptions{}))

	// A branch has no release order, so it is not a downgrade.
	t.Setenv("DATABRICKS_SKILLS_REF", "main")
	_, err := UpdateSkills(ctx, src, []*agents.Agent{agent}, UpdateOptions{NoDowngrade: true})
	require.NoError(t, err)
	state, err := LoadState(filepath.Join(tmp, ".databricks", "aitools", "skills"))
	require.NoError(t, err)
	assert.Equal(t, "main", state.Release)
}

func TestUpdateCheckDryRun(t *testing.T) {
	tmp := setupTestHome(t)
	ctx := cmdio.MockDiscard(t.Context())
	setupFetchMock(t)
	t.Setenv("DATABRICKS_SKILLS_REF", testSkillsRef)

	// Install with default ref.
	src := &mockManifestSource{manifest: testManifest()}
	agent := testAgent(tmp)
	require.NoError(t, InstallSkillsForAgents(ctx, src, []*agents.Agent{agent}, InstallOptions{}))

	// Simulate a new release.
	t.Setenv("DATABRICKS_SKILLS_REF", "v0.2.0")

	// Updated manifest.
	updatedManifest := testManifest()
	updatedManifest.Skills["databricks-sql"] = SkillMeta{
		Version: "0.2.0",
		Files:   []string{"SKILL.md"},
	}
	src2 := &mockManifestSource{manifest: updatedManifest}

	// Track fetch calls to verify no downloads happen.
	fetchCalls := 0
	orig := fetchFileFn
	t.Cleanup(func() { fetchFileFn = orig })
	fetchFileFn = func(_ context.Context, _, _, _, _ string) ([]byte, error) {
		fetchCalls++
		return []byte("content"), nil
	}

	result, err := UpdateSkills(ctx, src2, []*agents.Agent{agent}, UpdateOptions{Check: true})
	require.NoError(t, err)

	// Should report the diff.
	require.Len(t, result.Updated, 1)
	assert.Equal(t, "databricks-sql", result.Updated[0].Name)

	// Should NOT have downloaded anything.
	assert.Equal(t, 0, fetchCalls)

	// State should be unchanged (still the original install ref).
	globalDir := filepath.Join(tmp, ".databricks", "aitools", "skills")
	state, err := LoadState(globalDir)
	require.NoError(t, err)
	assert.Equal(t, testSkillsRef, state.Release)
}

func TestUpdateForceRedownloads(t *testing.T) {
	tmp := setupTestHome(t)
	ctx := cmdio.MockDiscard(t.Context())
	setupFetchMock(t)
	t.Setenv("DATABRICKS_SKILLS_REF", testSkillsRef)

	// Install v0.1.0.
	src := &mockManifestSource{manifest: testManifest()}
	agent := testAgent(tmp)
	require.NoError(t, InstallSkillsForAgents(ctx, src, []*agents.Agent{agent}, InstallOptions{}))

	// Track fetch calls on forced update (same release).
	fetchCalls := 0
	orig := fetchFileFn
	t.Cleanup(func() { fetchFileFn = orig })
	fetchFileFn = func(_ context.Context, _, _, _, _ string) ([]byte, error) {
		fetchCalls++
		return []byte("content"), nil
	}

	result, err := UpdateSkills(ctx, src, []*agents.Agent{agent}, UpdateOptions{Force: true})
	require.NoError(t, err)

	// All skills should be in Updated since Force re-downloads everything.
	assert.Len(t, result.Updated, 2)
	assert.Positive(t, fetchCalls, "force should trigger downloads")
}

func TestUpdateAutoAddsNewSkills(t *testing.T) {
	tmp := setupTestHome(t)
	ctx := cmdio.MockDiscard(t.Context())
	setupFetchMock(t)
	t.Setenv("DATABRICKS_SKILLS_REF", testSkillsRef)

	// Install with default ref.
	src := &mockManifestSource{manifest: testManifest()}
	agent := testAgent(tmp)
	require.NoError(t, InstallSkillsForAgents(ctx, src, []*agents.Agent{agent}, InstallOptions{}))

	// Simulate a new release.
	t.Setenv("DATABRICKS_SKILLS_REF", "v0.2.0")

	// New manifest with an additional skill.
	updatedManifest := testManifest()
	updatedManifest.Skills["databricks-notebooks"] = SkillMeta{
		Version: "0.1.0",
		Files:   []string{"SKILL.md"},
	}
	src2 := &mockManifestSource{manifest: updatedManifest}

	result, err := UpdateSkills(ctx, src2, []*agents.Agent{agent}, UpdateOptions{})
	require.NoError(t, err)

	// The new skill should be in Added.
	require.Len(t, result.Added, 1)
	assert.Equal(t, "databricks-notebooks", result.Added[0].Name)
	assert.Equal(t, "0.1.0", result.Added[0].NewVersion)

	// State should include the new skill.
	globalDir := filepath.Join(tmp, ".databricks", "aitools", "skills")
	state, err := LoadState(globalDir)
	require.NoError(t, err)
	assert.Equal(t, "0.1.0", state.Skills["databricks-notebooks"])
}

func TestUpdateNoNewIgnoresNewSkills(t *testing.T) {
	tmp := setupTestHome(t)
	ctx := cmdio.MockDiscard(t.Context())
	setupFetchMock(t)
	t.Setenv("DATABRICKS_SKILLS_REF", testSkillsRef)

	// Install with default ref.
	src := &mockManifestSource{manifest: testManifest()}
	agent := testAgent(tmp)
	require.NoError(t, InstallSkillsForAgents(ctx, src, []*agents.Agent{agent}, InstallOptions{}))

	// Simulate a new release.
	t.Setenv("DATABRICKS_SKILLS_REF", "v0.2.0")

	// New manifest with an additional skill.
	updatedManifest := testManifest()
	updatedManifest.Skills["databricks-notebooks"] = SkillMeta{
		Version: "0.1.0",
		Files:   []string{"SKILL.md"},
	}
	src2 := &mockManifestSource{manifest: updatedManifest}

	result, err := UpdateSkills(ctx, src2, []*agents.Agent{agent}, UpdateOptions{NoNew: true})
	require.NoError(t, err)

	// No new skills should be added.
	assert.Empty(t, result.Added)
	// Existing skills should be unchanged (same version).
	assert.Len(t, result.Unchanged, 2)

	// State should NOT include the new skill.
	globalDir := filepath.Join(tmp, ".databricks", "aitools", "skills")
	state, err := LoadState(globalDir)
	require.NoError(t, err)
	assert.NotContains(t, state.Skills, "databricks-notebooks")
}

func TestUpdateOutputSortedAlphabetically(t *testing.T) {
	tmp := setupTestHome(t)
	ctx := cmdio.MockDiscard(t.Context())
	setupFetchMock(t)
	t.Setenv("DATABRICKS_SKILLS_REF", testSkillsRef)

	// Install with skills.
	src := &mockManifestSource{manifest: testManifest()}
	agent := testAgent(tmp)
	require.NoError(t, InstallSkillsForAgents(ctx, src, []*agents.Agent{agent}, InstallOptions{}))

	// Simulate a new release.
	t.Setenv("DATABRICKS_SKILLS_REF", "v0.2.0")

	// Update all skills.
	updatedManifest := testManifest()
	updatedManifest.Skills["databricks-sql"] = SkillMeta{Version: "0.2.0", Files: []string{"SKILL.md"}}
	updatedManifest.Skills["databricks-jobs"] = SkillMeta{Version: "0.2.0", Files: []string{"SKILL.md"}}
	src2 := &mockManifestSource{manifest: updatedManifest}

	result, err := UpdateSkills(ctx, src2, []*agents.Agent{agent}, UpdateOptions{})
	require.NoError(t, err)

	require.Len(t, result.Updated, 2)
	assert.Equal(t, "databricks-jobs", result.Updated[0].Name)
	assert.Equal(t, "databricks-sql", result.Updated[1].Name)
}

// installThenVanish installs the two-skill testManifest and returns the global
// canonical dir plus a manifest source where databricks-jobs has been removed.
func installThenVanish(t *testing.T, ctx context.Context, tmp string) (string, ManifestSource) {
	t.Helper()
	src := &mockManifestSource{manifest: testManifest()}
	agent := testAgent(tmp)
	require.NoError(t, InstallSkillsForAgents(ctx, src, []*agents.Agent{agent}, InstallOptions{}))

	t.Setenv("DATABRICKS_SKILLS_REF", "v0.2.0")
	updated := &Manifest{
		Version:   "1",
		UpdatedAt: "2024-02-01",
		Skills: map[string]SkillMeta{
			"databricks-sql": {Version: "0.2.0", Files: []string{"SKILL.md"}},
		},
	}
	return filepath.Join(tmp, ".databricks", "aitools", "skills"), &mockManifestSource{manifest: updated}
}

func TestUpdatePrunesVanishedUnmodifiedSkill(t *testing.T) {
	tmp := setupTestHome(t)
	ctx := cmdio.MockDiscard(t.Context())
	setupFetchMock(t)
	t.Setenv("DATABRICKS_SKILLS_REF", testSkillsRef)

	globalDir, src2 := installThenVanish(t, ctx, tmp)
	agent := testAgent(tmp)

	result, err := UpdateSkills(ctx, src2, []*agents.Agent{agent}, UpdateOptions{})
	require.NoError(t, err)

	require.Len(t, result.Removed, 1)
	assert.Equal(t, "databricks-jobs", result.Removed[0].Name)

	state, err := LoadState(globalDir)
	require.NoError(t, err)
	assert.NotContains(t, state.Skills, "databricks-jobs")
	assert.NotContains(t, state.Files, "databricks-jobs/SKILL.md")
	_, statErr := os.Stat(filepath.Join(globalDir, "databricks-jobs"))
	assert.ErrorIs(t, statErr, fs.ErrNotExist)
}

func TestUpdateNoPruneKeepsVanishedSkill(t *testing.T) {
	tmp := setupTestHome(t)
	ctx := cmdio.MockDiscard(t.Context())
	setupFetchMock(t)
	t.Setenv("DATABRICKS_SKILLS_REF", testSkillsRef)

	globalDir, src2 := installThenVanish(t, ctx, tmp)
	agent := testAgent(tmp)

	result, err := UpdateSkills(ctx, src2, []*agents.Agent{agent}, UpdateOptions{NoPrune: true})
	require.NoError(t, err)

	assert.Empty(t, result.Removed)
	assert.Contains(t, result.Unchanged, "databricks-jobs")
	state, err := LoadState(globalDir)
	require.NoError(t, err)
	assert.Contains(t, state.Skills, "databricks-jobs")
}

func TestUpdateKeepsModifiedVanishedSkill(t *testing.T) {
	tmp := setupTestHome(t)
	ctx := cmdio.MockDiscard(t.Context())
	setupFetchMock(t)
	t.Setenv("DATABRICKS_SKILLS_REF", testSkillsRef)

	globalDir, src2 := installThenVanish(t, ctx, tmp)
	agent := testAgent(tmp)

	// User edits the installed skill: its checksum no longer matches.
	require.NoError(t, os.WriteFile(filepath.Join(globalDir, "databricks-jobs", "SKILL.md"), []byte("user edit"), 0o644))

	result, err := UpdateSkills(ctx, src2, []*agents.Agent{agent}, UpdateOptions{})
	require.NoError(t, err)

	assert.Empty(t, result.Removed)
	assert.Contains(t, result.Unchanged, "databricks-jobs")
	state, err := LoadState(globalDir)
	require.NoError(t, err)
	assert.Contains(t, state.Skills, "databricks-jobs")
}

func TestUpdateCheckShowsPruneWithoutDeleting(t *testing.T) {
	tmp := setupTestHome(t)
	ctx := cmdio.MockDiscard(t.Context())
	setupFetchMock(t)
	t.Setenv("DATABRICKS_SKILLS_REF", testSkillsRef)

	globalDir, src2 := installThenVanish(t, ctx, tmp)
	agent := testAgent(tmp)

	result, err := UpdateSkills(ctx, src2, []*agents.Agent{agent}, UpdateOptions{Check: true})
	require.NoError(t, err)

	require.Len(t, result.Removed, 1)
	assert.Equal(t, "databricks-jobs", result.Removed[0].Name)
	// Check mode does not delete.
	state, err := LoadState(globalDir)
	require.NoError(t, err)
	assert.Contains(t, state.Skills, "databricks-jobs")
}

func TestUpdatePruneRemovesCopiedAgentExposure(t *testing.T) {
	tmp := setupTestHome(t)
	ctx := cmdio.MockDiscard(t.Context())
	setupFetchMock(t)
	t.Setenv("DATABRICKS_SKILLS_REF", testSkillsRef)
	require.NoError(t, os.MkdirAll(filepath.Join(tmp, ".claude"), 0o755))

	// A real registry agent is required so prune (which iterates the registry)
	// can find and remove the agent's exposure.
	claude := agents.ByName(agents.NameClaudeCode)
	require.NotNil(t, claude)

	// One global agent -> the skill is copied into the agent dir, not symlinked.
	require.NoError(t, InstallSkillsForAgents(ctx, &mockManifestSource{manifest: testManifest()}, []*agents.Agent{claude}, InstallOptions{}))
	agentCopy := filepath.Join(tmp, ".claude", "skills", "databricks-jobs")
	_, err := os.Stat(agentCopy)
	require.NoError(t, err)

	t.Setenv("DATABRICKS_SKILLS_REF", "v0.2.0")
	updated := &Manifest{Version: "2", Skills: map[string]SkillMeta{
		"databricks-sql": {Version: "0.2.0", Files: []string{"SKILL.md"}},
	}}
	result, err := UpdateSkills(ctx, &mockManifestSource{manifest: updated}, []*agents.Agent{claude}, UpdateOptions{})
	require.NoError(t, err)
	require.Len(t, result.Removed, 1)

	// Prune must remove the agent's copy too, not just the canonical dir.
	_, err = os.Stat(agentCopy)
	assert.ErrorIs(t, err, fs.ErrNotExist, "the copied exposure must be pruned")
}

func TestUpdateKeepsVanishedSkillWithExtraCanonicalFile(t *testing.T) {
	tmp := setupTestHome(t)
	ctx := cmdio.MockDiscard(t.Context())
	setupFetchMock(t)
	t.Setenv("DATABRICKS_SKILLS_REF", testSkillsRef)

	globalDir, src2 := installThenVanish(t, ctx, tmp)
	agent := testAgent(tmp)

	// An extra file the CLI didn't write means the dir isn't purely ours.
	require.NoError(t, os.WriteFile(filepath.Join(globalDir, "databricks-jobs", "notes.md"), []byte("mine"), 0o644))

	result, err := UpdateSkills(ctx, src2, []*agents.Agent{agent}, UpdateOptions{})
	require.NoError(t, err)
	assert.Empty(t, result.Removed)
	assert.Contains(t, result.Unchanged, "databricks-jobs")
}

func TestUpdateSkipsExperimentalSkills(t *testing.T) {
	tmp := setupTestHome(t)
	ctx := cmdio.MockDiscard(t.Context())
	setupFetchMock(t)
	t.Setenv("DATABRICKS_SKILLS_REF", testSkillsRef)

	// Install with default ref (not experimental).
	src := &mockManifestSource{manifest: testManifest()}
	agent := testAgent(tmp)
	require.NoError(t, InstallSkillsForAgents(ctx, src, []*agents.Agent{agent}, InstallOptions{}))

	// Simulate a new release.
	t.Setenv("DATABRICKS_SKILLS_REF", "v0.2.0")

	// New manifest with an experimental skill.
	updatedManifest := testManifest()
	updatedManifest.Skills["databricks-iceberg"] = SkillMeta{
		Version: "0.1.0",
		Files:   []string{"SKILL.md"},
		RepoDir: experimentalRepoPath,
	}
	src2 := &mockManifestSource{manifest: updatedManifest}

	result, err := UpdateSkills(ctx, src2, []*agents.Agent{agent}, UpdateOptions{})
	require.NoError(t, err)

	// Experimental skill should be skipped.
	assert.Contains(t, result.Skipped, "databricks-iceberg")
	assert.Empty(t, result.Added)
}

func TestUpdateKeepsNameWhenRepoDirChanges(t *testing.T) {
	tests := []struct {
		name              string
		installedManifest func() *Manifest
		updatedManifest   func() *Manifest
		wantRepoDir       string
	}{
		{
			name: "stable to experimental",
			installedManifest: func() *Manifest {
				return &Manifest{
					Version: "1",
					Skills: map[string]SkillMeta{
						"databricks-jobs": {Version: "0.1.0", Files: []string{"SKILL.md"}},
					},
				}
			},
			updatedManifest: func() *Manifest {
				return &Manifest{
					Version: "1",
					Skills: map[string]SkillMeta{
						"databricks-jobs": {Version: "0.1.0", Files: []string{"SKILL.md"}, RepoDir: experimentalRepoPath},
					},
				}
			},
			wantRepoDir: experimentalRepoPath,
		},
		{
			name: "experimental to stable",
			installedManifest: func() *Manifest {
				return &Manifest{
					Version: "1",
					Skills: map[string]SkillMeta{
						"databricks-jobs": {Version: "0.1.0", Files: []string{"SKILL.md"}, RepoDir: experimentalRepoPath},
					},
				}
			},
			updatedManifest: func() *Manifest {
				return &Manifest{
					Version: "1",
					Skills: map[string]SkillMeta{
						"databricks-jobs": {Version: "0.1.0", Files: []string{"SKILL.md"}},
					},
				}
			},
			wantRepoDir: stableSkillsRepoPath,
		},
	}

	for _, tt := range tests {
		for _, targeted := range []bool{false, true} {
			mode := "all"
			opts := UpdateOptions{}
			if targeted {
				mode = "targeted"
				opts.Skills = []string{"databricks-jobs"}
			}

			t.Run(tt.name+" "+mode, func(t *testing.T) {
				tmp := setupTestHome(t)
				ctx := cmdio.MockDiscard(t.Context())
				setupFetchMock(t)
				t.Setenv("DATABRICKS_SKILLS_REF", testSkillsRef)
				agent := testAgent(tmp)

				require.NoError(t, InstallSkillsForAgents(
					ctx, &mockManifestSource{manifest: tt.installedManifest()},
					[]*agents.Agent{agent}, InstallOptions{IncludeExperimental: true},
				))

				globalDir := filepath.Join(tmp, ".databricks", "aitools", "skills")
				require.DirExists(t, filepath.Join(globalDir, "databricks-jobs"))

				t.Setenv("DATABRICKS_SKILLS_REF", "v0.2.0")
				result, err := UpdateSkills(
					ctx, &mockManifestSource{manifest: tt.updatedManifest()},
					[]*agents.Agent{agent}, opts,
				)
				require.NoError(t, err)

				require.Len(t, result.Updated, 1)
				assert.Equal(t, "databricks-jobs", result.Updated[0].Name)
				assert.Equal(t, "0.1.0", result.Updated[0].OldVersion)
				assert.Equal(t, "0.1.0", result.Updated[0].NewVersion)
				assert.NotContains(t, result.Unchanged, "databricks-jobs")
				assert.Empty(t, result.Added)

				state, err := LoadState(globalDir)
				require.NoError(t, err)
				assert.Equal(t, "0.1.0", state.Skills["databricks-jobs"])
				assert.Equal(t, tt.wantRepoDir, state.RepoDirs["databricks-jobs"])
				assert.DirExists(t, filepath.Join(globalDir, "databricks-jobs"))
			})
		}
	}
}

func TestUpdateRepoDirChangeFromLegacyState(t *testing.T) {
	tmp := setupTestHome(t)
	ctx := cmdio.MockDiscard(t.Context())
	agent := testAgent(tmp)
	t.Setenv("DATABRICKS_SKILLS_REF", "v0.2.0")

	globalDir := filepath.Join(tmp, ".databricks", "aitools", "skills")
	require.NoError(t, SaveState(globalDir, &InstallState{
		SchemaVersion:       1,
		IncludeExperimental: true,
		Release:             testSkillsRef,
		Skills: map[string]string{
			"databricks-jobs": "0.1.0",
		},
	}))

	fetchCalls := 0
	orig := fetchFileFn
	t.Cleanup(func() { fetchFileFn = orig })
	fetchFileFn = func(_ context.Context, _, _, _, _ string) ([]byte, error) {
		fetchCalls++
		return []byte("content"), nil
	}

	stableManifest := &Manifest{
		Version: "1",
		Skills: map[string]SkillMeta{
			"databricks-jobs": {Version: "0.1.0", Files: []string{"SKILL.md"}},
		},
	}
	stableResult, err := UpdateSkills(ctx, &mockManifestSource{manifest: stableManifest}, []*agents.Agent{agent}, UpdateOptions{})
	require.NoError(t, err)
	assert.Contains(t, stableResult.Unchanged, "databricks-jobs")
	assert.Equal(t, 0, fetchCalls)

	t.Setenv("DATABRICKS_SKILLS_REF", "v0.3.0")
	experimentalManifest := &Manifest{
		Version: "1",
		Skills: map[string]SkillMeta{
			"databricks-jobs": {Version: "0.1.0", Files: []string{"SKILL.md"}, RepoDir: experimentalRepoPath},
		},
	}
	experimentalResult, err := UpdateSkills(ctx, &mockManifestSource{manifest: experimentalManifest}, []*agents.Agent{agent}, UpdateOptions{})
	require.NoError(t, err)
	require.Len(t, experimentalResult.Updated, 1)
	assert.Equal(t, "databricks-jobs", experimentalResult.Updated[0].Name)
	assert.Equal(t, "0.1.0", experimentalResult.Updated[0].OldVersion)
	assert.Equal(t, "0.1.0", experimentalResult.Updated[0].NewVersion)
	assert.Positive(t, fetchCalls)

	state, err := LoadState(globalDir)
	require.NoError(t, err)
	assert.Equal(t, experimentalRepoPath, state.RepoDirs["databricks-jobs"])
}

func TestUpdateSkipsMinCLIVersionSkills(t *testing.T) {
	tmp := setupTestHome(t)
	ctx := cmdio.MockDiscard(t.Context())
	setupFetchMock(t)
	t.Setenv("DATABRICKS_SKILLS_REF", testSkillsRef)
	setBuildVersion(t, "0.200.0")

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelWarn}))
	ctx = log.NewContext(ctx, logger)

	// Install with default ref.
	src := &mockManifestSource{manifest: testManifest()}
	agent := testAgent(tmp)
	require.NoError(t, InstallSkillsForAgents(ctx, src, []*agents.Agent{agent}, InstallOptions{}))

	// Simulate a new release.
	t.Setenv("DATABRICKS_SKILLS_REF", "v0.2.0")

	// New manifest with a skill requiring a newer CLI.
	updatedManifest := testManifest()
	updatedManifest.Skills["databricks-future"] = SkillMeta{
		Version:   "0.1.0",
		Files:     []string{"SKILL.md"},
		MinCLIVer: "0.300.0",
	}
	src2 := &mockManifestSource{manifest: updatedManifest}

	result, err := UpdateSkills(ctx, src2, []*agents.Agent{agent}, UpdateOptions{})
	require.NoError(t, err)

	assert.Contains(t, result.Skipped, "databricks-future")
	assert.Contains(t, logBuf.String(), "requires CLI version 0.300.0")
}

// TestUpdateKeepsSkillThatBecomesUnportable checks that a skill whose new
// release lists a file that is not portable is skipped, and its installed copy
// is kept rather than pruned as gone from the release.
func TestUpdateKeepsSkillThatBecomesUnportable(t *testing.T) {
	tmp := setupTestHome(t)
	ctx := cmdio.MockDiscard(t.Context())
	setupFetchMock(t)
	t.Setenv("DATABRICKS_SKILLS_REF", testSkillsRef)

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelWarn}))
	ctx = log.NewContext(ctx, logger)

	agent := testAgent(tmp)
	require.NoError(t, InstallSkillsForAgents(ctx, &mockManifestSource{manifest: testManifest()}, []*agents.Agent{agent}, InstallOptions{}))

	t.Setenv("DATABRICKS_SKILLS_REF", "v0.2.0")
	updated := testManifest()
	updated.Skills["databricks-sql"] = SkillMeta{Version: "0.2.0", Files: []string{"SKILL.md", "references/aux.md"}}

	result, err := UpdateSkills(ctx, &mockManifestSource{manifest: updated}, []*agents.Agent{agent}, UpdateOptions{})
	require.NoError(t, err)

	assert.Contains(t, result.Skipped, "databricks-sql")
	assert.Empty(t, result.Removed)
	assert.Contains(t, logBuf.String(), `Skipping skill \"databricks-sql\": file \"references/aux.md\" names a reserved Windows device`)
	assert.FileExists(t, filepath.Join(tmp, ".databricks", "aitools", "skills", "databricks-sql", "SKILL.md"))

	state, err := LoadState(filepath.Join(tmp, ".databricks", "aitools", "skills"))
	require.NoError(t, err)
	assert.Equal(t, "0.1.0", state.Skills["databricks-sql"])
}

func TestFormatUpdateResultCheckMode(t *testing.T) {
	result := &UpdateResult{
		Updated: []SkillUpdate{
			{Name: "databricks-sql", OldVersion: "0.1.0", NewVersion: "0.2.0"},
		},
		Added: []SkillUpdate{
			{Name: "databricks-notebooks", NewVersion: "0.1.0"},
		},
	}

	output := FormatUpdateResult(result, false)
	assert.Contains(t, output, "updated databricks-sql")
	assert.Contains(t, output, "added databricks-notebooks")
	assert.Contains(t, output, "Updated 2 skills.")

	checkOutput := FormatUpdateResult(result, true)
	assert.Contains(t, checkOutput, "would update databricks-sql")
	assert.Contains(t, checkOutput, "would add databricks-notebooks")
	assert.Contains(t, checkOutput, "Would update 2 skills.")
}

func TestUpdateMCPOnlyStateReturnsInstallHint(t *testing.T) {
	tmp := setupTestHome(t)
	ctx := cmdio.MockDiscard(t.Context())
	globalDir := filepath.Join(tmp, ".databricks", "aitools", "skills")
	require.NoError(t, SaveMCPState(globalDir, &MCPState{Servers: []MCPEntry{{Name: "github-logfood"}}}))

	src := &mockManifestSource{manifest: testManifest()}
	_, err := UpdateSkills(ctx, src, nil, UpdateOptions{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no skills or plugins installed")
}

// TestUpdateAfterPruningEverySkillAddsNewSkills checks that an update which prunes every skill leaves
// a state file behind, so the next update adds the skills the manifest now lists.
func TestUpdateAfterPruningEverySkillAddsNewSkills(t *testing.T) {
	tmp := setupTestHome(t)
	ctx := cmdio.MockDiscard(t.Context())
	setupFetchMock(t)
	t.Setenv("DATABRICKS_SKILLS_REF", testSkillsRef)
	globalDir := filepath.Join(tmp, ".databricks", "aitools", "skills")
	// A registry agent, so the prune removes its copies (it iterates the
	// registry): a copy left behind is an entry the CLI no longer records,
	// which the update would keep instead of adding the skill again.
	clearAgentDirOverrides(t)
	require.NoError(t, os.MkdirAll(filepath.Join(tmp, ".claude"), 0o755))
	agent := agents.ByName(agents.NameClaudeCode)
	require.NotNil(t, agent)

	require.NoError(t, InstallSkillsForAgents(ctx, &mockManifestSource{manifest: testManifest()}, []*agents.Agent{agent}, InstallOptions{}))
	t.Setenv("DATABRICKS_SKILLS_REF", "v0.2.0")
	empty := &Manifest{Version: "1", UpdatedAt: "2024-02-01", Skills: map[string]SkillMeta{}}
	_, err := UpdateSkills(ctx, &mockManifestSource{manifest: empty}, []*agents.Agent{agent}, UpdateOptions{})
	require.NoError(t, err)

	t.Setenv("DATABRICKS_SKILLS_REF", "v0.3.0")
	_, err = UpdateSkills(ctx, &mockManifestSource{manifest: testManifest()}, []*agents.Agent{agent}, UpdateOptions{})
	require.NoError(t, err)

	state, err := LoadState(globalDir)
	require.NoError(t, err)
	require.NotNil(t, state)
	assert.Contains(t, state.Skills, "databricks-sql")
}

// A pinned first install that stops partway records no release, so the next
// pinned update installs the skills it did not reach instead of reporting
// that it is already up to date.
func TestUpdateFinishesAPinnedFirstInstallThatStopped(t *testing.T) {
	tmp := setupTestHome(t)
	ctx := cmdio.MockDiscard(t.Context())
	setupFetchMock(t)
	t.Setenv("DATABRICKS_SKILLS_REF", testSkillsRef)

	// Skills install in name order: databricks-jobs, then databricks-sql.
	fetch := fetchFileFn
	fetchFileFn = func(ctx context.Context, ref, repoDir, skillName, filePath string) ([]byte, error) {
		if skillName == "databricks-sql" {
			return nil, errors.New("connection reset")
		}
		return fetch(ctx, ref, repoDir, skillName, filePath)
	}
	src := &mockManifestSource{manifest: testManifest()}
	agent := testAgent(tmp)
	require.Error(t, InstallSkillsForAgents(ctx, src, []*agents.Agent{agent}, InstallOptions{}))

	state, err := LoadState(filepath.Join(tmp, ".databricks", "aitools", "skills"))
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"databricks-jobs": "0.1.0"}, state.Skills)
	assert.Empty(t, state.Release)

	fetchFileFn = fetch
	result, err := UpdateSkills(ctx, src, []*agents.Agent{agent}, UpdateOptions{})
	require.NoError(t, err)
	assert.Equal(t, []SkillUpdate{{Name: "databricks-sql", NewVersion: "0.1.0"}}, result.Added)

	state, err = LoadState(filepath.Join(tmp, ".databricks", "aitools", "skills"))
	require.NoError(t, err)
	assert.Equal(t, testSkillsRef, state.Release)
	assert.Len(t, state.Skills, 2)
}

// installThenAddHandPlaced installs the test manifest for agent, then puts a
// directory of the user's, named after a skill a new release adds, in the
// agent's skills directory. It returns that directory and the new release.
func installThenAddHandPlaced(t *testing.T, ctx context.Context, tmp string, agent *agents.Agent) (string, ManifestSource) {
	t.Helper()
	setupFetchMock(t)
	t.Setenv("DATABRICKS_SKILLS_REF", testSkillsRef)
	require.NoError(t, InstallSkillsForAgents(ctx, &mockManifestSource{manifest: testManifest()}, []*agents.Agent{agent}, InstallOptions{}))

	userDir := filepath.Join(tmp, ".test-agent", "skills", "databricks-notebooks")
	require.NoError(t, os.MkdirAll(userDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(userDir, "SKILL.md"), []byte("the user's own"), 0o644))

	t.Setenv("DATABRICKS_SKILLS_REF", "v0.2.0")
	m := testManifest()
	m.Skills["databricks-notebooks"] = SkillMeta{Version: "0.1.0", Files: []string{"SKILL.md"}}
	return userDir, &mockManifestSource{manifest: m}
}

func TestUpdateKeepsHandPlacedSkill(t *testing.T) {
	for _, keepModified := range []bool{false, true} {
		t.Run(fmt.Sprintf("KeepModified=%v", keepModified), func(t *testing.T) {
			tmp := setupTestHome(t)
			ctx, warnings := captureWarnings(cmdio.MockDiscard(t.Context()))
			agent := testAgent(tmp)
			userDir, src := installThenAddHandPlaced(t, ctx, tmp, agent)

			result, err := UpdateSkills(ctx, src, []*agents.Agent{agent}, UpdateOptions{KeepModified: keepModified})
			require.NoError(t, err)

			assert.Empty(t, result.Added)
			assert.Equal(t, []HandPlacedSkill{{
				Name: "databricks-notebooks", NewVersion: "0.1.0",
				Agent: "Test Agent",
			}}, result.SkippedHandPlaced)
			assert.Contains(t, warnings.String(), "kept the databricks-notebooks skill in the skills directory of Test Agent, which an update would move aside; run 'databricks aitools update --scope=global --force --skills databricks-notebooks' to replace it")
			data, err := os.ReadFile(filepath.Join(userDir, "SKILL.md"))
			require.NoError(t, err)
			assert.Equal(t, "the user's own", string(data))
			state, err := LoadState(filepath.Join(tmp, ".databricks", "aitools", "skills"))
			require.NoError(t, err)
			assert.NotContains(t, state.Skills, "databricks-notebooks")
		})
	}
}

func TestUpdateCheckReportsHandPlacedSkill(t *testing.T) {
	tmp := setupTestHome(t)
	ctx, warnings := captureWarnings(cmdio.MockDiscard(t.Context()))
	agent := testAgent(tmp)
	_, src := installThenAddHandPlaced(t, ctx, tmp, agent)

	result, err := UpdateSkills(ctx, src, []*agents.Agent{agent}, UpdateOptions{Check: true})
	require.NoError(t, err)

	require.Len(t, result.SkippedHandPlaced, 1)
	assert.Empty(t, result.Added)
	assert.Contains(t, warnings.String(), "kept the databricks-notebooks skill")
	assert.Equal(t, "  would skip databricks-notebooks v0.1.0 (Test Agent has its own databricks-notebooks)", FormatUpdateResult(result, true))
}

func TestUpdateForceReplacesHandPlacedSkill(t *testing.T) {
	tmp := setupTestHome(t)
	ctx, warnings := captureWarnings(cmdio.MockDiscard(t.Context()))
	agent := testAgent(tmp)
	userDir, src := installThenAddHandPlaced(t, ctx, tmp, agent)

	result, err := UpdateSkills(ctx, src, []*agents.Agent{agent}, UpdateOptions{Force: true, Skills: []string{"databricks-notebooks"}})
	require.NoError(t, err)

	assert.Empty(t, result.SkippedHandPlaced)
	require.Len(t, result.Added, 1)
	data, err := os.ReadFile(filepath.Join(userDir, "SKILL.md"))
	require.NoError(t, err)
	assert.Equal(t, "# databricks-notebooks/SKILL.md", string(data))
	assert.Contains(t, warnings.String(), `Existing \"databricks-notebooks\" for Test Agent moved to `)
}

func TestForceUpdateCommand(t *testing.T) {
	assert.Equal(t, "databricks aitools update --scope=global --force --skills alpha", forceUpdateCommand("alpha", ScopeGlobal))
	assert.Equal(t, "databricks aitools update --scope=project --force --skills alpha", forceUpdateCommand("alpha", ScopeProject))
}

// An agent's entry of a skill the state records is the CLI's own, even a
// stale copy that no longer matches the canonical files, so the update
// replaces it instead of skipping the skill.
func TestUpdateReplacesStaleCopyOfRecordedSkill(t *testing.T) {
	tmp := setupTestHome(t)
	ctx, warnings := captureWarnings(cmdio.MockDiscard(t.Context()))
	setupFetchMock(t)
	t.Setenv("DATABRICKS_SKILLS_REF", testSkillsRef)
	agent := testAgent(tmp)
	require.NoError(t, InstallSkillsForAgents(ctx, &mockManifestSource{manifest: testManifest()}, []*agents.Agent{agent}, InstallOptions{}))

	// The agent's entry is a copy of an earlier version of the skill.
	agentDir := filepath.Join(tmp, ".test-agent", "skills", "databricks-sql")
	require.NoError(t, os.RemoveAll(agentDir))
	require.NoError(t, os.MkdirAll(agentDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(agentDir, "SKILL.md"), []byte("an earlier databricks-sql"), 0o644))

	t.Setenv("DATABRICKS_SKILLS_REF", "v0.2.0")
	m := testManifest()
	m.Skills["databricks-sql"] = SkillMeta{Version: "0.2.0", Files: []string{"SKILL.md"}}
	result, err := UpdateSkills(ctx, &mockManifestSource{manifest: m}, []*agents.Agent{agent}, UpdateOptions{})
	require.NoError(t, err)

	assert.Empty(t, result.SkippedHandPlaced)
	assert.Equal(t, []SkillUpdate{{Name: "databricks-sql", OldVersion: "0.1.0", NewVersion: "0.2.0"}}, result.Updated)
	assert.NotContains(t, warnings.String(), "kept the")
	data, err := os.ReadFile(filepath.Join(agentDir, "SKILL.md"))
	require.NoError(t, err)
	assert.Equal(t, "# databricks-sql/SKILL.md", string(data))
}

// A pinned update that skips a skill keeps the previous release recorded, so
// once the user's entry is gone the next pinned update adds the skill instead
// of reporting that it is already up to date.
func TestUpdateAddsSkippedSkillOnceHandPlacedIsGone(t *testing.T) {
	tmp := setupTestHome(t)
	ctx := cmdio.MockDiscard(t.Context())
	agent := testAgent(tmp)
	userDir, src := installThenAddHandPlaced(t, ctx, tmp, agent)
	globalDir := filepath.Join(tmp, ".databricks", "aitools", "skills")

	result, err := UpdateSkills(ctx, src, []*agents.Agent{agent}, UpdateOptions{})
	require.NoError(t, err)
	require.Len(t, result.SkippedHandPlaced, 1)
	state, err := LoadState(globalDir)
	require.NoError(t, err)
	assert.Equal(t, testSkillsRef, state.Release)

	require.NoError(t, os.RemoveAll(userDir))
	result, err = UpdateSkills(ctx, src, []*agents.Agent{agent}, UpdateOptions{})
	require.NoError(t, err)
	assert.Empty(t, result.SkippedHandPlaced)
	assert.Equal(t, []SkillUpdate{{Name: "databricks-notebooks", NewVersion: "0.1.0"}}, result.Added)
	state, err = LoadState(globalDir)
	require.NoError(t, err)
	assert.Equal(t, "v0.2.0", state.Release)
	assert.Contains(t, state.Skills, "databricks-notebooks")
}

// A release that drops every installed skill and adds one an agent has its own
// entry of keeps the installed skills, so the state still has skills to update
// and the skipped one can be added later.
func TestUpdateKeepsLastSkillsWhileHandPlacedSkipped(t *testing.T) {
	tmp := setupTestHome(t)
	ctx := cmdio.MockDiscard(t.Context())
	agent := testAgent(tmp)
	_, _ = installThenAddHandPlaced(t, ctx, tmp, agent)
	m := &Manifest{Version: "1", UpdatedAt: "2024-02-01", Skills: map[string]SkillMeta{
		"databricks-notebooks": {Version: "0.1.0", Files: []string{"SKILL.md"}},
	}}

	result, err := UpdateSkills(ctx, &mockManifestSource{manifest: m}, []*agents.Agent{agent}, UpdateOptions{})
	require.NoError(t, err)
	require.Len(t, result.SkippedHandPlaced, 1)
	assert.Empty(t, result.Removed)
	assert.ElementsMatch(t, []string{"databricks-jobs", "databricks-sql"}, result.Unchanged)
	state, err := LoadState(filepath.Join(tmp, ".databricks", "aitools", "skills"))
	require.NoError(t, err)
	assert.Len(t, state.Skills, 2)
}

func TestFormatUpdateResultHandPlaced(t *testing.T) {
	result := &UpdateResult{SkippedHandPlaced: []HandPlacedSkill{{
		Name: "gamma", NewVersion: "2.0.0",
		Agent: "Cursor",
	}}}
	assert.Equal(t, "  skipped gamma v2.0.0 (Cursor has its own gamma)", FormatUpdateResult(result, false))
}
