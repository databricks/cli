package installer

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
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

func TestSkillPruneRemovesLegacyLinksAndIgnoresWhatItCannotClaim(t *testing.T) {
	f := newLegacyHomeFixture(t)
	ctx := cmdio.MockDiscard(t.Context())
	link := f.linkLegacy(t, "databricks-sql")
	state := f.state

	assert.True(t, skillPrunable(ctx, f.canonical, "databricks-sql", ScopeGlobal, "", state))
	removeSkillExposures(ctx, f.canonical, "databricks-sql", ScopeGlobal, "", state)
	_, err := os.Lstat(link)
	assert.ErrorIs(t, err, fs.ErrNotExist)

	// A copy an older install left in the legacy home no longer matches the
	// recorded checksums after updates wrote elsewhere. Codex does not read it,
	// so it neither blocks pruning nor gets removed.
	stale := filepath.Join(f.legacy, "databricks-jobs")
	require.NoError(t, os.MkdirAll(stale, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(stale, "SKILL.md"), []byte("an older version"), 0o644))
	assert.True(t, skillPrunable(ctx, f.canonical, "databricks-jobs", ScopeGlobal, "", state))
	removeSkillExposures(ctx, f.canonical, "databricks-jobs", ScopeGlobal, "", state)
	_, err = os.Lstat(stale)
	assert.NoError(t, err, "not a link into the store")
	_, err = os.Stat(filepath.Join(f.canonical, "databricks-jobs"))
	assert.ErrorIs(t, err, fs.ErrNotExist, "the skill itself is pruned")
}

func TestUninstallKeepsAStaleCopyInTheLegacyHome(t *testing.T) {
	f := newLegacyHomeFixture(t)
	// A copy whose files match the records is claimable in the agent's own
	// directory, but not in a legacy one.
	copyDir := filepath.Join(f.legacy, "databricks-sql")
	require.NoError(t, os.MkdirAll(copyDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(copyDir, "SKILL.md"), []byte("# databricks-sql"), 0o644))

	_, err := UninstallSkillsWithResult(cmdio.MockDiscard(t.Context()), UninstallOptions{})
	require.NoError(t, err)

	_, err = os.Lstat(copyDir)
	assert.NoError(t, err)
}

func TestUninstallOfOtherAgentIgnoresAThirdPartyDirInTheLegacyHome(t *testing.T) {
	f := newLegacyHomeFixture(t)
	require.NoError(t, os.MkdirAll(filepath.Join(f.legacy, "databricks-sql"), 0o755))

	// Only a link into the store keeps the canonical copy there.
	assert.False(t, hasRemainingSkillExposure(t.Context(), "databricks-sql", filepath.Join(f.canonical, "databricks-sql"), ScopeGlobal, "", nil))

	require.NoError(t, os.RemoveAll(filepath.Join(f.legacy, "databricks-sql")))
	f.linkLegacy(t, "databricks-sql")
	assert.True(t, hasRemainingSkillExposure(t.Context(), "databricks-sql", filepath.Join(f.canonical, "databricks-sql"), ScopeGlobal, "", nil))
}

// The plugin cleanup leaves a legacy home alone: a Codex started without
// CODEX_HOME still reads it, and skill files there cannot duplicate a plugin
// installed in the current home.
func TestPluginCleanupLeavesTheLegacyHomeAlone(t *testing.T) {
	f := newLegacyHomeFixture(t)
	ctx := cmdio.MockDiscard(t.Context())
	codex := agents.ByName(agents.NameCodex)
	link := f.linkLegacy(t, "databricks-sql")

	has, err := HasManagedRawSkillsForAgent(ctx, codex, ScopeGlobal)
	require.NoError(t, err)
	assert.False(t, has)

	require.NoError(t, RemoveLegacyRawSkills(ctx, codex, ScopeGlobal))
	_, err = os.Lstat(link)
	assert.NoError(t, err, "the legacy link stays")

	// The agent's own directory is cleaned.
	own := filepath.Join(f.newHome, "skills", "databricks-jobs")
	require.NoError(t, os.MkdirAll(filepath.Dir(own), 0o755))
	require.NoError(t, os.Symlink(filepath.Join(f.canonical, "databricks-jobs"), own))
	has, err = HasManagedRawSkillsForAgent(ctx, codex, ScopeGlobal)
	require.NoError(t, err)
	assert.True(t, has)
	require.NoError(t, RemoveLegacyRawSkills(ctx, codex, ScopeGlobal))
	_, err = os.Lstat(own)
	assert.ErrorIs(t, err, fs.ErrNotExist)
}

// A link removed from the legacy home must not hide that the copy the agent
// reads could not be removed.
func TestUninstallFailureInTheOwnDirIsNotHiddenByALegacyRemoval(t *testing.T) {
	f := newLegacyHomeFixture(t)
	ctx := cmdio.MockDiscard(t.Context())
	canonicalDir := filepath.Join(f.canonical, "databricks-sql")
	f.linkLegacy(t, "databricks-sql")
	own := filepath.Join(f.newHome, "skills", "databricks-sql")
	require.NoError(t, os.MkdirAll(filepath.Dir(own), 0o755))
	require.NoError(t, os.Symlink(canonicalDir, own))

	orig := removeAllFn
	t.Cleanup(func() { removeAllFn = orig })
	removeAllFn = func(path string) error {
		if path == own {
			return errors.New("permission denied")
		}
		return os.RemoveAll(path)
	}

	removed, failures, failedAgents := removeSkillExposuresFromAgents(ctx, "databricks-sql", canonicalDir, ScopeGlobal, "", f.state, []string{agents.NameCodex})
	assert.False(t, removed)
	assert.Len(t, failures, 1)
	assert.Equal(t, []string{agents.NameCodex}, failedAgents)
	_, err := os.Lstat(filepath.Join(f.legacy, "databricks-sql"))
	assert.ErrorIs(t, err, fs.ErrNotExist, "the legacy link is still removed")

	// With only a legacy link, removing it is a removal.
	require.NoError(t, os.RemoveAll(own))
	f.linkLegacy(t, "databricks-sql")
	removed, failures, _ = removeSkillExposuresFromAgents(ctx, "databricks-sql", canonicalDir, ScopeGlobal, "", f.state, []string{agents.NameCodex})
	assert.True(t, removed)
	assert.Empty(t, failures)
}

func TestLegacyHomeIsIgnoredForProjectScope(t *testing.T) {
	f := newLegacyHomeFixture(t)
	codex := agents.ByName(agents.NameCodex)
	cwd := t.TempDir()

	dirs := agentSkillsDirsForScope(t.Context(), codex, ScopeProject, cwd)
	assert.Equal(t, []agentSkillsDir{{path: codex.ProjectSkillsDir(cwd)}}, dirs)

	dirs = agentSkillsDirsForScope(t.Context(), codex, ScopeGlobal, cwd)
	assert.Equal(t, []agentSkillsDir{{path: filepath.Join(f.newHome, "skills")}, {path: f.legacy, legacy: true}}, dirs)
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

// In a legacy directory only a link into the store whose target exists counts:
// a dangling link loads nothing, and a copy there is stale.
func TestHasLinkedSkillsInOnlyCountsLiveLinks(t *testing.T) {
	f := newLegacyHomeFixture(t)
	link := f.linkLegacy(t, "databricks-sql")
	assert.True(t, HasLinkedSkillsIn(f.legacy, f.canonical))

	require.NoError(t, os.RemoveAll(filepath.Join(f.canonical, "databricks-sql")))
	_, err := os.Lstat(link)
	require.NoError(t, err, "the link is still there")
	assert.False(t, HasLinkedSkillsIn(f.legacy, f.canonical), "dangling")

	copyDir := filepath.Join(f.legacy, "databricks-jobs")
	require.NoError(t, os.MkdirAll(copyDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(copyDir, "SKILL.md"), []byte("# databricks-jobs"), 0o644))
	assert.True(t, HasOwnSkillsIn(f.legacy, f.canonical, f.state), "a matching copy is ours in the agent's own directory")
	assert.False(t, HasLinkedSkillsIn(f.legacy, f.canonical), "but not in a legacy one")
}
