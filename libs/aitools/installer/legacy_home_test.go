package installer

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/databricks/cli/libs/aitools/agents"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// legacyHomeFixture is a machine whose Codex home moved to CODEX_HOME after the
// CLI had linked skills under ~/.codex/skills, the case earlier CLI versions
// leave behind. canonical is the CLI's own skills store.
type legacyHomeFixture struct {
	home      string
	canonical string
	legacy    string
	newHome   string
	state     *InstallState
}

func newLegacyHomeFixture(t *testing.T) legacyHomeFixture {
	t.Helper()
	home := setupTestHome(t)
	clearAgentDirOverrides(t)
	f := legacyHomeFixture{
		home:      home,
		canonical: filepath.Join(home, ".databricks", "aitools", "skills"),
		legacy:    filepath.Join(home, ".codex", "skills"),
		newHome:   t.TempDir(),
		state: &InstallState{
			SchemaVersion: 1,
			Release:       "v0.1.0",
			LastUpdated:   time.Now(),
			Skills:        map[string]string{"databricks-sql": "0.1.0", "databricks-jobs": "0.1.0"},
			Files:         map[string]FileRecord{},
		},
	}
	for name := range f.state.Skills {
		body := []byte("# " + name)
		require.NoError(t, os.MkdirAll(filepath.Join(f.canonical, name), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(f.canonical, name, "SKILL.md"), body, 0o644))
		sum := sha256.Sum256(body)
		f.state.Files[name+"/SKILL.md"] = FileRecord{SHA256: hex.EncodeToString(sum[:])}
	}
	require.NoError(t, SaveState(f.canonical, f.state))
	require.NoError(t, os.MkdirAll(f.legacy, 0o755))
	t.Setenv("CODEX_HOME", f.newHome)
	return f
}

func (f legacyHomeFixture) linkLegacy(t *testing.T, name string) string {
	t.Helper()
	path := filepath.Join(f.legacy, name)
	require.NoError(t, os.Symlink(filepath.Join(f.canonical, name), path))
	return path
}

func TestUninstallRemovesLinksInTheLegacyHome(t *testing.T) {
	f := newLegacyHomeFixture(t)
	sqlLink := f.linkLegacy(t, "databricks-sql")
	jobsLink := f.linkLegacy(t, "databricks-jobs")

	_, err := UninstallSkillsWithResult(cmdio.MockDiscard(t.Context()), UninstallOptions{})
	require.NoError(t, err)

	for _, link := range []string{sqlLink, jobsLink} {
		_, err := os.Lstat(link)
		assert.ErrorIs(t, err, fs.ErrNotExist, "%s would dangle", link)
	}
	for _, name := range []string{"databricks-sql", "databricks-jobs"} {
		_, err := os.Stat(filepath.Join(f.canonical, name))
		assert.ErrorIs(t, err, fs.ErrNotExist)
	}
}

func TestUninstallKeepsEntriesInTheLegacyHomeItDidNotInstall(t *testing.T) {
	f := newLegacyHomeFixture(t)
	f.linkLegacy(t, "databricks-sql")

	// A databricks skill someone else put there, a link elsewhere, and an
	// unrelated skill: none is ours.
	thirdParty := filepath.Join(f.legacy, "databricks-jobs")
	require.NoError(t, os.MkdirAll(thirdParty, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(thirdParty, "SKILL.md"), []byte("someone else's"), 0o644))
	external := filepath.Join(f.legacy, "databricks-apps")
	require.NoError(t, os.Symlink("/some/other/place", external))
	unrelated := filepath.Join(f.legacy, "my-skill")
	require.NoError(t, os.MkdirAll(unrelated, 0o755))

	_, err := UninstallSkillsWithResult(cmdio.MockDiscard(t.Context()), UninstallOptions{})
	require.NoError(t, err)

	_, err = os.Lstat(filepath.Join(f.legacy, "databricks-sql"))
	assert.ErrorIs(t, err, fs.ErrNotExist, "our link goes")
	for _, kept := range []string{thirdParty, external, unrelated} {
		_, err := os.Lstat(kept)
		assert.NoError(t, err, "%s is not ours", kept)
	}
}

func TestUninstallSelectiveRemovesTheLegacyLinkOfThatSkill(t *testing.T) {
	f := newLegacyHomeFixture(t)
	sqlLink := f.linkLegacy(t, "databricks-sql")
	jobsLink := f.linkLegacy(t, "databricks-jobs")

	_, err := UninstallSkillsWithResult(cmdio.MockDiscard(t.Context()), UninstallOptions{Skills: []string{"databricks-sql"}})
	require.NoError(t, err)

	_, err = os.Lstat(sqlLink)
	assert.ErrorIs(t, err, fs.ErrNotExist)
	_, err = os.Lstat(jobsLink)
	assert.NoError(t, err)
}

func TestUninstallTargetedAgentRemovesItsLegacyLinks(t *testing.T) {
	f := newLegacyHomeFixture(t)
	sqlLink := f.linkLegacy(t, "databricks-sql")

	_, err := UninstallSkillsWithResult(cmdio.MockDiscard(t.Context()), UninstallOptions{Skills: []string{"databricks-sql"}, Agents: []string{agents.NameCodex}})
	require.NoError(t, err)

	_, err = os.Lstat(sqlLink)
	assert.ErrorIs(t, err, fs.ErrNotExist)
}

func TestSkillPruneSeesTheLegacyHome(t *testing.T) {
	f := newLegacyHomeFixture(t)
	ctx := cmdio.MockDiscard(t.Context())
	link := f.linkLegacy(t, "databricks-sql")
	state := f.state

	assert.True(t, skillPrunable(ctx, f.canonical, "databricks-sql", ScopeGlobal, "", state))
	removeSkillExposures(ctx, f.canonical, "databricks-sql", ScopeGlobal, "", state)
	_, err := os.Lstat(link)
	assert.ErrorIs(t, err, fs.ErrNotExist)

	// A databricks skill of someone else in the legacy home keeps the skill.
	other := filepath.Join(f.legacy, "databricks-jobs")
	require.NoError(t, os.MkdirAll(other, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(other, "SKILL.md"), []byte("someone else's"), 0o644))
	assert.False(t, skillPrunable(ctx, f.canonical, "databricks-jobs", ScopeGlobal, "", state))
	removeSkillExposures(ctx, f.canonical, "databricks-jobs", ScopeGlobal, "", state)
	_, err = os.Lstat(other)
	assert.NoError(t, err, "not ours")
}

func TestManagedRawSkillsIncludeTheLegacyHome(t *testing.T) {
	f := newLegacyHomeFixture(t)
	ctx := cmdio.MockDiscard(t.Context())
	codex := agents.ByName(agents.NameCodex)

	has, err := HasManagedRawSkillsForAgent(ctx, codex, ScopeGlobal)
	require.NoError(t, err)
	assert.False(t, has)

	link := f.linkLegacy(t, "databricks-sql")
	has, err = HasManagedRawSkillsForAgent(ctx, codex, ScopeGlobal)
	require.NoError(t, err)
	assert.True(t, has)

	require.NoError(t, RemoveLegacyRawSkills(ctx, codex, ScopeGlobal))
	_, err = os.Lstat(link)
	assert.ErrorIs(t, err, fs.ErrNotExist)
}

func TestLegacyHomeIsIgnoredForProjectScope(t *testing.T) {
	f := newLegacyHomeFixture(t)
	codex := agents.ByName(agents.NameCodex)
	cwd := t.TempDir()

	dirs := agentSkillsDirsForScope(t.Context(), codex, ScopeProject, cwd)
	assert.Equal(t, []string{codex.ProjectSkillsDir(cwd)}, dirs)

	dirs = agentSkillsDirsForScope(t.Context(), codex, ScopeGlobal, cwd)
	assert.Equal(t, []string{filepath.Join(f.newHome, "skills"), f.legacy}, dirs)
}

// A databricks skill of someone else in the legacy home is not a reason to warn
// about an untracked skill: the agent no longer reads that directory.
func TestUntrackedSkillAgentsIgnoresTheLegacyHome(t *testing.T) {
	f := newLegacyHomeFixture(t)
	require.NoError(t, os.MkdirAll(filepath.Join(f.legacy, "databricks-sql"), 0o755))

	_, found := untrackedSkillAgents(t.Context(), "databricks-sql", []string{agents.NameCodex}, ScopeGlobal, "")
	assert.False(t, found)

	require.NoError(t, os.MkdirAll(filepath.Join(f.newHome, "skills", "databricks-sql"), 0o755))
	_, found = untrackedSkillAgents(t.Context(), "databricks-sql", []string{agents.NameCodex}, ScopeGlobal, "")
	assert.True(t, found)
}
