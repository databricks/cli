package installer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/databricks/cli/internal/build"
	"github.com/databricks/cli/internal/testutil"
	"github.com/databricks/cli/libs/aitools/agents"
	"github.com/databricks/cli/libs/aitools/installer/consent"
	"github.com/databricks/cli/libs/clicompat"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/dbr"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/skills"
	"github.com/databricks/cli/libs/telemetry"
	"github.com/databricks/cli/libs/telemetry/protos"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testSkillsRef = "v0.1.5"

// mockManifestSource is a test double for ManifestSource.
type mockManifestSource struct {
	manifest *Manifest
	fetchErr error
}

func (m *mockManifestSource) FetchManifest(_ context.Context, _ string) (*Manifest, error) {
	if m.fetchErr != nil {
		return nil, m.fetchErr
	}
	skills.NormalizeManifest(m.manifest)
	return m.manifest, nil
}

func testManifest() *Manifest {
	return &Manifest{
		Version:   "1",
		UpdatedAt: "2024-01-01",
		Skills: map[string]SkillMeta{
			"databricks-sql": {
				Version: "0.1.0",
				Files:   []string{"SKILL.md"},
			},
			"databricks-jobs": {
				Version: "0.1.0",
				Files:   []string{"SKILL.md"},
			},
		},
	}
}

func setupFetchMock(t *testing.T) {
	t.Helper()
	orig := fetchFileFn
	t.Cleanup(func() { fetchFileFn = orig })
	fetchFileFn = func(_ context.Context, _, _, skillName, filePath string) ([]byte, error) {
		return []byte("# " + skillName + "/" + filePath), nil
	}
}

func stubLatestSkillsReleaseRef(t *testing.T, ref string, err error) {
	t.Helper()
	orig := skills.LatestSkillsReleaseRefFn
	t.Cleanup(func() { skills.LatestSkillsReleaseRefFn = orig })
	skills.LatestSkillsReleaseRefFn = func(context.Context) (string, error) {
		return ref, err
	}
}

func testAgent(tmpHome string) *agents.Agent {
	return &agents.Agent{
		Name:        "test-agent",
		DisplayName: "Test Agent",
		ConfigDir: func(_ context.Context) (string, error) {
			return filepath.Join(tmpHome, ".test-agent"), nil
		},
	}
}

func setupTestHome(t *testing.T) string {
	t.Helper()
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)
	t.Setenv("USERPROFILE", tmp)
	// Create agent config dir so the agent is "detected".
	require.NoError(t, os.MkdirAll(filepath.Join(tmp, ".test-agent"), 0o755))
	return tmp
}

// clearAgentDirOverrides unsets the env vars agents read their config dir
// from, so agent dirs derive from the temp HOME of setupTestHome rather than
// from the host's overrides.
func clearAgentDirOverrides(t *testing.T) {
	for _, v := range []string{"CLAUDE_CONFIG_DIR", "CODEX_HOME", "COPILOT_HOME", "PI_CODING_AGENT_DIR", "GEMINI_CLI_HOME", "GOOSE_PATH_ROOT", "APPDATA", "XDG_CONFIG_HOME"} {
		t.Setenv(v, "")
	}
}

func setBuildVersion(t *testing.T, version string) {
	t.Helper()
	orig := build.GetInfo().Version
	build.SetBuildVersion(version)
	t.Cleanup(func() { build.SetBuildVersion(orig) })
}

// --- Backup tests (unchanged from PR 1) ---

func TestBackupThirdPartySkillDestDoesNotExist(t *testing.T) {
	ctx := cmdio.MockDiscard(t.Context())
	destDir := filepath.Join(t.TempDir(), "nonexistent")

	err := backupThirdPartySkill(ctx, destDir, "/canonical", "databricks", "Test Agent", true)
	assert.NoError(t, err)
}

func TestBackupThirdPartySkillSymlinkToCanonical(t *testing.T) {
	ctx := cmdio.MockDiscard(t.Context())
	tmp := t.TempDir()

	canonicalDir := filepath.Join(tmp, "canonical", "databricks")
	require.NoError(t, os.MkdirAll(canonicalDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(canonicalDir, "skill.md"), []byte("ok"), 0o644))

	destDir := filepath.Join(tmp, "agent", "skills", "databricks")
	require.NoError(t, os.MkdirAll(filepath.Dir(destDir), 0o755))
	require.NoError(t, os.Symlink(canonicalDir, destDir))

	err := backupThirdPartySkill(ctx, destDir, canonicalDir, "databricks", "Test Agent", true)
	assert.NoError(t, err)

	// Symlink should still be in place.
	target, err := os.Readlink(destDir)
	require.NoError(t, err)
	assert.Equal(t, canonicalDir, target)
}

func TestBackupThirdPartySkillRegularDir(t *testing.T) {
	ctx := cmdio.MockDiscard(t.Context())
	tmp := t.TempDir()

	destDir := filepath.Join(tmp, "agent", "skills", "databricks")
	require.NoError(t, os.MkdirAll(destDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(destDir, "custom.md"), []byte("custom"), 0o644))

	err := backupThirdPartySkill(ctx, destDir, "/some/canonical", "databricks", "Test Agent", true)
	require.NoError(t, err)

	// destDir should no longer exist.
	_, err = os.Stat(destDir)
	assert.ErrorIs(t, err, fs.ErrNotExist)

	// Backup should contain the original file.
	matches, err := filepath.Glob(filepath.Join(os.TempDir(), "databricks-skill-backup-databricks-*", "databricks", "custom.md"))
	require.NoError(t, err)
	require.NotEmpty(t, matches)

	content, err := os.ReadFile(matches[0])
	require.NoError(t, err)
	assert.Equal(t, "custom", string(content))

	// Clean up backup.
	require.NoError(t, os.RemoveAll(filepath.Dir(filepath.Dir(matches[0]))))
}

func TestBackupThirdPartySkillCrossDeviceFallback(t *testing.T) {
	ctx := cmdio.MockDiscard(t.Context())
	tmp := t.TempDir()
	skillName := "databricks-cross-device"

	cleanupBackups := func() {
		matches, _ := filepath.Glob(filepath.Join(os.TempDir(), "databricks-skill-backup-"+skillName+"-*"))
		for _, match := range matches {
			_ = os.RemoveAll(match)
		}
	}
	cleanupBackups()
	t.Cleanup(cleanupBackups)

	destDir := filepath.Join(tmp, "agent", "skills", skillName)
	require.NoError(t, os.MkdirAll(destDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(destDir, "custom.md"), []byte("custom"), 0o644))

	orig := renamePathFn
	t.Cleanup(func() { renamePathFn = orig })
	renameCalled := false
	renamePathFn = func(oldpath, newpath string) error {
		if oldpath == destDir {
			renameCalled = true
			return &os.LinkError{Op: "rename", Old: oldpath, New: newpath, Err: syscall.EXDEV}
		}
		return os.Rename(oldpath, newpath)
	}

	err := backupThirdPartySkill(ctx, destDir, "/some/canonical", skillName, "Test Agent", true)
	require.NoError(t, err)
	assert.True(t, renameCalled)

	_, err = os.Stat(destDir)
	assert.ErrorIs(t, err, fs.ErrNotExist)

	matches, err := filepath.Glob(filepath.Join(os.TempDir(), "databricks-skill-backup-"+skillName+"-*", skillName, "custom.md"))
	require.NoError(t, err)
	require.Len(t, matches, 1)

	content, err := os.ReadFile(matches[0])
	require.NoError(t, err)
	assert.Equal(t, "custom", string(content))
}

func TestBackupThirdPartySkillSymlinkToOtherTarget(t *testing.T) {
	ctx := cmdio.MockDiscard(t.Context())
	tmp := t.TempDir()

	otherDir := filepath.Join(tmp, "other", "databricks")
	require.NoError(t, os.MkdirAll(otherDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(otherDir, "other.md"), []byte("other"), 0o644))

	destDir := filepath.Join(tmp, "agent", "skills", "databricks")
	require.NoError(t, os.MkdirAll(filepath.Dir(destDir), 0o755))
	require.NoError(t, os.Symlink(otherDir, destDir))

	canonicalDir := filepath.Join(tmp, "canonical", "databricks")

	err := backupThirdPartySkill(ctx, destDir, canonicalDir, "databricks", "Test Agent", true)
	require.NoError(t, err)

	// destDir (the symlink) should no longer exist.
	_, err = os.Lstat(destDir)
	assert.ErrorIs(t, err, fs.ErrNotExist)

	// Original target should be untouched.
	content, err := os.ReadFile(filepath.Join(otherDir, "other.md"))
	require.NoError(t, err)
	assert.Equal(t, "other", string(content))
}

func TestBackupThirdPartySkillRegularFile(t *testing.T) {
	ctx := cmdio.MockDiscard(t.Context())
	tmp := t.TempDir()

	// Edge case: destDir is a file, not a directory.
	destDir := filepath.Join(tmp, "agent", "skills", "databricks")
	require.NoError(t, os.MkdirAll(filepath.Dir(destDir), 0o755))
	require.NoError(t, os.WriteFile(destDir, []byte("file"), 0o644))

	err := backupThirdPartySkill(ctx, destDir, "/some/canonical", "databricks", "Test Agent", true)
	require.NoError(t, err)

	_, err = os.Stat(destDir)
	assert.ErrorIs(t, err, fs.ErrNotExist)
}

func TestInstallSkillToDirFetchesFilesConcurrently(t *testing.T) {
	baseCtx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	ctx := cmdio.MockDiscard(baseCtx)

	orig := fetchFileFn
	t.Cleanup(func() { fetchFileFn = orig })

	started := make(chan string, 2)
	release := make(chan struct{})
	releaseOnce := sync.OnceFunc(func() { close(release) })
	t.Cleanup(releaseOnce)

	fetchFileFn = func(ctx context.Context, _, _, _, filePath string) ([]byte, error) {
		started <- filePath
		select {
		case <-release:
			return []byte(filePath), nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}

	destDir := filepath.Join(t.TempDir(), "databricks-test")
	errCh := make(chan error, 1)
	go func() {
		_, err := installSkillToDir(ctx, testSkillsRef, stableSkillsRepoPath, "databricks-test", destDir, []string{"one.md", "two.md"})
		errCh <- err
	}()

	fetched := make(map[string]bool, 2)
	for range 2 {
		select {
		case filePath := <-started:
			fetched[filePath] = true
		case <-ctx.Done():
			require.FailNow(t, "timed out waiting for concurrent fetches to start")
		}
	}
	assert.Equal(t, map[string]bool{"one.md": true, "two.md": true}, fetched)

	releaseOnce()
	require.NoError(t, <-errCh)

	one, err := os.ReadFile(filepath.Join(destDir, "one.md"))
	require.NoError(t, err)
	assert.Equal(t, "one.md", string(one))
	two, err := os.ReadFile(filepath.Join(destDir, "two.md"))
	require.NoError(t, err)
	assert.Equal(t, "two.md", string(two))
}

func TestInstallSkillToDirCancelsInFlightFetchesOnError(t *testing.T) {
	baseCtx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ctx := cmdio.MockDiscard(baseCtx)

	orig := fetchFileFn
	t.Cleanup(func() { fetchFileFn = orig })

	fetchErr := errors.New("fetch failed")
	blockedStarted := make(chan struct{})
	canceled := make(chan struct{})

	fetchFileFn = func(ctx context.Context, _, _, _, filePath string) ([]byte, error) {
		switch filePath {
		case "blocked.md":
			close(blockedStarted)
			<-ctx.Done()
			close(canceled)
			return nil, ctx.Err()
		case "fail.md":
			select {
			case <-blockedStarted:
				return nil, fetchErr
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		default:
			return []byte(filePath), nil
		}
	}

	destDir := filepath.Join(t.TempDir(), "databricks-test")
	errCh := make(chan error, 1)
	go func() {
		_, err := installSkillToDir(ctx, testSkillsRef, stableSkillsRepoPath, "databricks-test", destDir, []string{"blocked.md", "fail.md"})
		errCh <- err
	}()

	var err error
	select {
	case err = <-errCh:
	case <-time.After(5 * time.Second):
		cancel()
		select {
		case err := <-errCh:
			t.Logf("installSkillToDir returned after cancel: %v", err)
		case <-time.After(time.Second):
		}
		require.FailNow(t, "timed out waiting for errgroup cancellation")
	}
	require.ErrorIs(t, err, fetchErr)

	select {
	case <-canceled:
	default:
		require.Fail(t, "expected in-flight fetch to observe context cancellation")
	}
}

func TestInstallSkillToDirFetchErrorIncludesContextAndCleansTemp(t *testing.T) {
	ctx := cmdio.MockDiscard(t.Context())

	orig := fetchFileFn
	t.Cleanup(func() { fetchFileFn = orig })

	fetchErr := errors.New("HTTP 404")
	fetchFileFn = func(_ context.Context, _, _, _, _ string) ([]byte, error) {
		return nil, fetchErr
	}

	destDir := filepath.Join(t.TempDir(), "databricks-test")
	_, err := installSkillToDir(ctx, testSkillsRef, stableSkillsRepoPath, "databricks-test", destDir, []string{"assets/databricks.png"})
	require.ErrorIs(t, err, fetchErr)
	assert.Contains(t, err.Error(), stableSkillsRepoPath+"/databricks-test/assets/databricks.png")
	assert.Contains(t, err.Error(), testSkillsRef)

	_, statErr := os.Stat(destDir)
	assert.ErrorIs(t, statErr, fs.ErrNotExist)

	matches, globErr := filepath.Glob(filepath.Join(filepath.Dir(destDir), "."+filepath.Base(destDir)+"-*.tmp"))
	require.NoError(t, globErr)
	assert.Empty(t, matches)
}

func TestInstallSkillToDirFetchFailureKeepsExistingSkill(t *testing.T) {
	ctx := cmdio.MockDiscard(t.Context())

	orig := fetchFileFn
	t.Cleanup(func() { fetchFileFn = orig })

	fetchErr := errors.New("HTTP 404")
	fetchFileFn = func(_ context.Context, _, _, _, filePath string) ([]byte, error) {
		if filePath == "assets/databricks.png" {
			return nil, fetchErr
		}
		return []byte("new"), nil
	}

	destDir := filepath.Join(t.TempDir(), "databricks-test")
	require.NoError(t, os.MkdirAll(destDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(destDir, "SKILL.md"), []byte("old"), 0o644))

	_, err := installSkillToDir(ctx, testSkillsRef, stableSkillsRepoPath, "databricks-test", destDir, []string{"SKILL.md", "assets/databricks.png"})
	require.ErrorIs(t, err, fetchErr)

	content, err := os.ReadFile(filepath.Join(destDir, "SKILL.md"))
	require.NoError(t, err)
	assert.Equal(t, "old", string(content))
	_, err = os.Stat(filepath.Join(destDir, "assets", "databricks.png"))
	assert.ErrorIs(t, err, fs.ErrNotExist)
}

// failRenames makes renamePathFn fail permanently with a permission error for
// the renames fail selects and rename everything else.
func failRenames(t *testing.T, fail func(oldpath, newpath string) bool) {
	orig := renamePathFn
	t.Cleanup(func() { renamePathFn = orig })
	renamePathFn = func(oldpath, newpath string) error {
		if fail(oldpath, newpath) {
			return &os.LinkError{Op: "rename", Old: oldpath, New: newpath, Err: fs.ErrPermission}
		}
		return os.Rename(oldpath, newpath)
	}
}

func TestInstallSkillToDirMoveIntoPlaceFailureIsTyped(t *testing.T) {
	ctx := cmdio.MockDiscard(t.Context())
	setupFetchMock(t)
	parent := filepath.Join(t.TempDir(), "skills")
	destDir := filepath.Join(parent, "databricks-test")
	require.NoError(t, os.MkdirAll(destDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(destDir, "old.md"), []byte("old"), 0o644))

	// Only the rename of the temporary directory, which sits next to destDir,
	// fails; restoring the backup from its own directory works.
	failRenames(t, func(oldpath, newpath string) bool {
		return newpath == destDir && filepath.Dir(oldpath) == parent
	})

	_, err := installSkillToDir(ctx, testSkillsRef, stableSkillsRepoPath, "databricks-test", destDir, []string{"one.md"})
	require.Error(t, err)
	_, ok := errors.AsType[*MoveIntoPlaceError](err)
	assert.True(t, ok, "want a MoveIntoPlaceError, got %T", err)
	require.ErrorIs(t, err, fs.ErrPermission)
	assert.True(t, strings.HasPrefix(err.Error(), "failed to move skill into place: "), err.Error())

	content, err := os.ReadFile(filepath.Join(destDir, "old.md"))
	require.NoError(t, err)
	assert.Equal(t, "old", string(content))
	matches, err := filepath.Glob(filepath.Join(parent, ".*.tmp"))
	require.NoError(t, err)
	assert.Empty(t, matches)
}

func TestInstallSkillToDirMoveAsideFailureIsTyped(t *testing.T) {
	ctx := cmdio.MockDiscard(t.Context())
	setupFetchMock(t)
	parent := filepath.Join(t.TempDir(), "skills")
	destDir := filepath.Join(parent, "databricks-test")
	require.NoError(t, os.MkdirAll(destDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(destDir, "old.md"), []byte("old"), 0o644))

	failRenames(t, func(oldpath, _ string) bool { return oldpath == destDir })

	_, err := installSkillToDir(ctx, testSkillsRef, stableSkillsRepoPath, "databricks-test", destDir, []string{"one.md"})
	require.Error(t, err)
	_, ok := errors.AsType[*MoveIntoPlaceError](err)
	assert.True(t, ok, "want a MoveIntoPlaceError, got %T", err)
	require.ErrorIs(t, err, fs.ErrPermission)
	assert.True(t, strings.HasPrefix(err.Error(), "failed to move existing skill aside: "), err.Error())
	assert.FileExists(t, filepath.Join(destDir, "old.md"))
}

func TestReplaceDirWarnsWhenBackupRemovalFails(t *testing.T) {
	ctx := cmdio.MockDiscard(t.Context())
	setupFetchMock(t)
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelWarn}))
	ctx = log.NewContext(ctx, logger)

	parent := filepath.Join(t.TempDir(), "skills")
	destDir := filepath.Join(parent, "databricks-test")
	require.NoError(t, os.MkdirAll(destDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(destDir, "old.md"), []byte("old"), 0o644))

	orig := removeAllFn
	t.Cleanup(func() { removeAllFn = orig })
	removeAllFn = func(path string) error {
		if strings.Contains(filepath.Base(path), "-backup-") {
			return &fs.PathError{Op: "unlinkat", Path: path, Err: fs.ErrPermission}
		}
		return os.RemoveAll(path)
	}

	_, err := installSkillToDir(ctx, testSkillsRef, stableSkillsRepoPath, "databricks-test", destDir, []string{"one.md"})
	require.NoError(t, err)
	assert.FileExists(t, filepath.Join(destDir, "one.md"))
	assert.NoFileExists(t, filepath.Join(destDir, "old.md"))
	assert.Contains(t, logBuf.String(), "Failed to remove the previous version of the skill")
}

// --- InstallSkillsForAgents tests ---

func TestInstallSkillsForAgentsWritesState(t *testing.T) {
	tmp := setupTestHome(t)
	ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())
	setupFetchMock(t)
	t.Setenv("DATABRICKS_SKILLS_REF", testSkillsRef)

	src := &mockManifestSource{manifest: testManifest()}
	agent := testAgent(tmp)

	err := InstallSkillsForAgents(ctx, src, []*agents.Agent{agent}, InstallOptions{})
	require.NoError(t, err)

	globalDir := filepath.Join(tmp, ".databricks", "aitools", "skills")
	state, err := LoadState(globalDir)
	require.NoError(t, err)
	require.NotNil(t, state)
	assert.Equal(t, CurrentSchemaVersion, state.SchemaVersion)
	assert.Equal(t, testSkillsRef, state.Release)
	assert.Len(t, state.Skills, 2)
	assert.Equal(t, "0.1.0", state.Skills["databricks-sql"])
	assert.Equal(t, "0.1.0", state.Skills["databricks-jobs"])

	// File provenance is captured for the prune safeguard.
	require.Contains(t, state.Files, "databricks-sql/SKILL.md")
	assert.NotEmpty(t, state.Files["databricks-sql/SKILL.md"].SHA256)
	assert.Equal(t, testSkillsRef, state.Files["databricks-sql/SKILL.md"].Origin)

	// Per-skill progress now goes through a spinner, which is silent in this
	// non-interactive test, so only these plain lines remain.
	assert.Contains(t, stderr.String(), "Using skills version")
	assert.Contains(t, stderr.String(), "Fetching skills manifest...")
	assert.Contains(t, stderr.String(), "Installed 2 skills in ")
}

// KeepHandPlacedSkills refuses the install when an agent's skills directory has
// an entry named after a manifest skill that the install would move aside and
// that is not a link to or a copy of that skill in the global directory. An
// entry with any other name is left alone, so it installs.
func TestInstallSkillsForAgentsKeepsHandPlacedSkills(t *testing.T) {
	// canonical is what an install that did not finish left in the global
	// directory: the files the fetch mock serves.
	canonical := map[string]string{"SKILL.md": "# databricks-sql/SKILL.md", "references/a.md": "a"}

	tests := []struct {
		name string
		// setup prepares the agent's skills directory; canonicalDir is the
		// skill in the global directory, which exists only if setup made it.
		setup   func(t *testing.T, agentSkillsDir, canonicalDir string)
		refused bool
	}{
		{
			name: "own directory named after a manifest skill",
			setup: func(t *testing.T, agentSkillsDir, _ string) {
				writeFiles(t, filepath.Join(agentSkillsDir, "databricks-sql"), map[string]string{"NOTES.md": "my notes"})
			},
			refused: true,
		},
		{
			name: "own link named after a manifest skill",
			setup: func(t *testing.T, agentSkillsDir, _ string) {
				require.NoError(t, os.MkdirAll(agentSkillsDir, 0o755))
				if err := os.Symlink(t.TempDir(), filepath.Join(agentSkillsDir, "databricks-sql")); err != nil {
					t.Skipf("cannot create symlinks: %v", err)
				}
			},
			refused: true,
		},
		{
			name: "changed copy of a skill an earlier install left",
			setup: func(t *testing.T, agentSkillsDir, canonicalDir string) {
				writeFiles(t, canonicalDir, canonical)
				writeFiles(t, filepath.Join(agentSkillsDir, "databricks-sql"), map[string]string{"SKILL.md": "my skill"})
			},
			refused: true,
		},
		{
			name: "copy with a file of the user's",
			setup: func(t *testing.T, agentSkillsDir, canonicalDir string) {
				writeFiles(t, canonicalDir, canonical)
				writeFiles(t, filepath.Join(agentSkillsDir, "databricks-sql"), map[string]string{"SKILL.md": canonical["SKILL.md"], "NOTES.md": "my notes"})
			},
			refused: true,
		},
		{
			name: "link to a skill an earlier install left",
			setup: func(t *testing.T, agentSkillsDir, canonicalDir string) {
				writeFiles(t, canonicalDir, canonical)
				require.NoError(t, os.MkdirAll(agentSkillsDir, 0o755))
				if err := os.Symlink(canonicalDir, filepath.Join(agentSkillsDir, "databricks-sql")); err != nil {
					t.Skipf("cannot create symlinks: %v", err)
				}
			},
		},
		{
			name: "unfinished copy of a skill an earlier install left",
			setup: func(t *testing.T, agentSkillsDir, canonicalDir string) {
				writeFiles(t, canonicalDir, canonical)
				writeFiles(t, filepath.Join(agentSkillsDir, "databricks-sql"), map[string]string{"SKILL.md": canonical["SKILL.md"]})
			},
		},
		{
			name: "own skill not named after a manifest skill",
			setup: func(t *testing.T, agentSkillsDir, _ string) {
				writeFiles(t, filepath.Join(agentSkillsDir, "databricks-team-conventions"), map[string]string{"SKILL.md": "my skill"})
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tmp := setupTestHome(t)
			ctx := cmdio.MockDiscard(t.Context())
			setupFetchMock(t)
			t.Setenv("DATABRICKS_SKILLS_REF", testSkillsRef)
			agent := testAgent(tmp)
			agentSkillsDir := filepath.Join(tmp, ".test-agent", "skills")
			globalDir := filepath.Join(tmp, ".databricks", "aitools", "skills")
			tc.setup(t, agentSkillsDir, filepath.Join(globalDir, "databricks-sql"))
			before := snapshotDir(t, agentSkillsDir)

			err := InstallSkillsForAgents(ctx, &mockManifestSource{manifest: testManifest()}, []*agents.Agent{agent}, InstallOptions{KeepHandPlacedSkills: true})
			if !tc.refused {
				require.NoError(t, err)
				assert.DirExists(t, filepath.Join(agentSkillsDir, "databricks-jobs"))
				// The install leaves alone what is not named after its skills.
				after := snapshotDir(t, agentSkillsDir)
				for rel, content := range before {
					if name, _, _ := strings.Cut(filepath.ToSlash(rel), "/"); name != "databricks-sql" {
						assert.Equal(t, content, after[rel], rel)
					}
				}
				return
			}
			assert.ErrorAs(t, err, new(*RefusedError))
			// Nothing was written: no state, and the agent's directory is as
			// the user left it.
			state, err := LoadState(globalDir)
			require.NoError(t, err)
			assert.Nil(t, state)
			assert.Equal(t, before, snapshotDir(t, agentSkillsDir))
		})
	}
}

// One hand-placed entry refuses the install for every target agent, including
// one whose skills directory has nothing in the way: the install state records
// the skills for all of them at once.
func TestInstallSkillsForAgentsKeepsHandPlacedSkillsForEveryAgent(t *testing.T) {
	tmp := setupTestHome(t)
	ctx := cmdio.MockDiscard(t.Context())
	setupFetchMock(t)
	t.Setenv("DATABRICKS_SKILLS_REF", testSkillsRef)
	first := testAgent(tmp)
	second := &agents.Agent{
		Name:        "other-agent",
		DisplayName: "Other Agent",
		ConfigDir: func(_ context.Context) (string, error) {
			return filepath.Join(tmp, ".other-agent"), nil
		},
	}
	require.NoError(t, os.MkdirAll(filepath.Join(tmp, ".other-agent"), 0o755))
	firstSkillsDir := filepath.Join(tmp, ".test-agent", "skills")
	writeFiles(t, filepath.Join(firstSkillsDir, "databricks-sql"), map[string]string{"NOTES.md": "my notes"})
	before := snapshotDir(t, firstSkillsDir)

	err := InstallSkillsForAgents(ctx, &mockManifestSource{manifest: testManifest()}, []*agents.Agent{first, second}, InstallOptions{KeepHandPlacedSkills: true})
	assert.ErrorAs(t, err, new(*RefusedError))
	assert.ErrorContains(t, err, "databricks-sql skill in the skills directory of Test Agent")
	assert.Equal(t, before, snapshotDir(t, firstSkillsDir))
	assert.NoDirExists(t, filepath.Join(tmp, ".other-agent", "skills"))
	state, err := LoadState(filepath.Join(tmp, ".databricks", "aitools", "skills"))
	require.NoError(t, err)
	assert.Nil(t, state)
}

// KeepModified keeps a recorded skill whose files the user edited: it is not
// fetched again, its file records stay, and an agent that lacks it gets the
// edited files. A skill without edits is installed for that agent as without
// KeepModified.
func TestInstallSkillsForAgentsKeepsModifiedSkills(t *testing.T) {
	tmp := setupTestHome(t)
	ctx := cmdio.MockDiscard(t.Context())
	setupFetchMock(t)
	t.Setenv("DATABRICKS_SKILLS_REF", testSkillsRef)
	agentIn := func(dir string) *agents.Agent {
		require.NoError(t, os.MkdirAll(filepath.Join(tmp, dir), 0o755))
		return &agents.Agent{
			Name:        dir,
			DisplayName: dir,
			ConfigDir:   func(context.Context) (string, error) { return filepath.Join(tmp, dir), nil },
		}
	}
	first, second, later := testAgent(tmp), agentIn(".second-agent"), agentIn(".later-agent")
	src := &mockManifestSource{manifest: testManifest()}
	globalDir := filepath.Join(tmp, ".databricks", "aitools", "skills")

	// An earlier install gave the skills to two agents, as links.
	require.NoError(t, InstallSkillsForAgents(ctx, src, []*agents.Agent{first, second}, InstallOptions{}))
	if fi, err := os.Lstat(filepath.Join(tmp, ".test-agent", "skills", "databricks-sql")); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Skip("cannot create symlinks")
	}
	edited := filepath.Join(globalDir, "databricks-sql", "SKILL.md")
	require.NoError(t, os.WriteFile(edited, []byte("my edits"), 0o644))
	before, err := LoadState(globalDir)
	require.NoError(t, err)

	require.NoError(t, InstallSkillsForAgents(ctx, src, []*agents.Agent{first, second, later}, InstallOptions{KeepModified: true}))

	testutil.AssertFileContents(t, edited, "my edits")
	laterSkills := filepath.Join(tmp, ".later-agent", "skills")
	testutil.AssertFileContents(t, filepath.Join(laterSkills, "databricks-sql", "SKILL.md"), "my edits")
	testutil.AssertFileContents(t, filepath.Join(laterSkills, "databricks-jobs", "SKILL.md"), "# databricks-jobs/SKILL.md")
	after, err := LoadState(globalDir)
	require.NoError(t, err)
	assert.Equal(t, before.Files["databricks-sql/SKILL.md"], after.Files["databricks-sql/SKILL.md"])
	assert.Equal(t, before.Skills, after.Skills)
}

// A copy that differs from the global directory only because the user edited
// the skill is kept, not refused as hand-placed, when KeepModified keeps the
// skill: a later agent still gets it.
func TestInstallSkillsForAgentsKeepsModifiedSkillsNextToACopy(t *testing.T) {
	tmp := setupTestHome(t)
	ctx := cmdio.MockDiscard(t.Context())
	setupFetchMock(t)
	t.Setenv("DATABRICKS_SKILLS_REF", testSkillsRef)
	require.NoError(t, os.MkdirAll(filepath.Join(tmp, ".later-agent"), 0o755))
	first := testAgent(tmp)
	later := &agents.Agent{
		Name:        "later-agent",
		DisplayName: "Later Agent",
		ConfigDir:   func(context.Context) (string, error) { return filepath.Join(tmp, ".later-agent"), nil },
	}
	src := &mockManifestSource{manifest: testManifest()}
	globalDir := filepath.Join(tmp, ".databricks", "aitools", "skills")

	// An earlier install gave the skills to one agent, which gets copies.
	require.NoError(t, InstallSkillsForAgents(ctx, src, []*agents.Agent{first}, InstallOptions{}))
	firstCopy := filepath.Join(tmp, ".test-agent", "skills", "databricks-sql", "SKILL.md")
	original, err := os.ReadFile(firstCopy)
	require.NoError(t, err)
	edited := filepath.Join(globalDir, "databricks-sql", "SKILL.md")
	require.NoError(t, os.WriteFile(edited, []byte("my edits"), 0o644))

	require.NoError(t, InstallSkillsForAgents(ctx, src, []*agents.Agent{first, later}, InstallOptions{KeepModified: true, KeepHandPlacedSkills: true}))

	testutil.AssertFileContents(t, edited, "my edits")
	testutil.AssertFileContents(t, firstCopy, string(original))
	testutil.AssertFileContents(t, filepath.Join(tmp, ".later-agent", "skills", "databricks-sql", "SKILL.md"), "my edits")
}

func TestInstallSkillsForAgentsKeepsAHandPlacedLinkOfARecordedSkill(t *testing.T) {
	tmp := setupTestHome(t)
	ctx := cmdio.MockDiscard(t.Context())
	setupFetchMock(t)
	t.Setenv("DATABRICKS_SKILLS_REF", testSkillsRef)
	// The later agent is a registry agent: its entry is what makes the
	// recorded skill count as modified (see skillPrunable).
	var later *agents.Agent
	for _, a := range agents.Registry {
		if a.Name == agents.NamePi {
			later = a
		}
	}
	require.NotNil(t, later)
	first := testAgent(tmp)
	src := &mockManifestSource{manifest: testManifest()}

	// An earlier install gave the skills to one agent and recorded them. The
	// agent that shows up later has the user's own link named after one of
	// them, and its target is missing.
	require.NoError(t, InstallSkillsForAgents(ctx, src, []*agents.Agent{first}, InstallOptions{}))
	laterSkills, err := later.SkillsDir(ctx)
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(laterSkills, 0o755))
	own := filepath.Join(laterSkills, "databricks-sql")
	target := filepath.Join(tmp, "missing")
	if err := os.Symlink(target, own); err != nil {
		t.Skipf("cannot create symlinks: %v", err)
	}

	err = InstallSkillsForAgents(ctx, src, []*agents.Agent{first, later}, InstallOptions{KeepModified: true, KeepHandPlacedSkills: true})

	assert.ErrorAs(t, err, new(*RefusedError))
	got, err := os.Readlink(own)
	require.NoError(t, err)
	assert.Equal(t, target, got)
	assert.NoDirExists(t, filepath.Join(laterSkills, "databricks-jobs"))
}

// writeFiles writes files, keyed by their path relative to dir, under dir.
func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(dir, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
	}
}

// snapshotDir returns each entry under dir with its file contents or link
// target.
func snapshotDir(t *testing.T, dir string) map[string]string {
	t.Helper()
	entries := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		switch {
		case d.Type()&fs.ModeSymlink != 0:
			target, err := os.Readlink(path)
			if err != nil {
				return err
			}
			entries[rel] = "-> " + target
		case d.Type().IsRegular():
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			entries[rel] = string(data)
		}
		return nil
	})
	require.NoError(t, err)
	return entries
}

// --skills-only records the agents that could have had the plugin (their CLI
// is on PATH), so update keeps them on raw skills. An agent whose CLI is
// missing is not recorded: install suggests --skills-only for it, and update
// migrates it once the CLI is there. A later install without --skills-only
// keeps the record: it says nothing about the user's choice.
func TestInstallSkillsForAgentsRecordsSkillsOnlyAgents(t *testing.T) {
	tmp := setupTestHome(t)
	ctx := cmdio.MockDiscard(t.Context())
	setupFetchMock(t)
	t.Setenv("DATABRICKS_SKILLS_REF", testSkillsRef)
	src := &mockManifestSource{manifest: testManifest()}

	origLookPath := agents.LookPath
	t.Cleanup(func() { agents.LookPath = origLookPath })
	agents.LookPath = func(name string) (string, error) {
		if name == "plugin-agent-cli" {
			return filepath.Join("/usr/bin", name), nil
		}
		return "", exec.ErrNotFound
	}

	plain := testAgent(tmp)
	withPlugin := testAgent(tmp)
	withPlugin.Name = "plugin-agent"
	withPlugin.Binary = "plugin-agent-cli"
	withPlugin.Plugin = &agents.PluginSpec{}
	cliMissing := testAgent(tmp)
	cliMissing.Name = "cli-missing-agent"
	cliMissing.Binary = "cli-missing-agent-cli"
	cliMissing.Plugin = &agents.PluginSpec{}
	targets := []*agents.Agent{withPlugin, cliMissing, plain}
	globalDir := filepath.Join(tmp, ".databricks", "aitools", "skills")

	require.NoError(t, InstallSkillsForAgents(ctx, src, targets, InstallOptions{SkillsOnly: true}))
	state, err := LoadState(globalDir)
	require.NoError(t, err)
	assert.Equal(t, []string{"plugin-agent"}, state.SkillsOnlyAgents)

	require.NoError(t, InstallSkillsForAgents(ctx, src, targets, InstallOptions{}))
	state, err = LoadState(globalDir)
	require.NoError(t, err)
	assert.Equal(t, []string{"plugin-agent"}, state.SkillsOnlyAgents)
}

func setupSkillsFallback(t *testing.T, latestErr error) (ManifestSource, string) {
	t.Helper()
	setBuildVersion(t, "1.23.0")
	t.Setenv("DATABRICKS_SKILLS_REF", "")
	t.Setenv("DATABRICKS_FORCE_EMBEDDED_COMPAT", "false")
	t.Setenv("DATABRICKS_CACHE_ENABLED", "true")
	// The cached manifest tracks latest with the embedded release as its pin,
	// so a failed lookup and a missing manifest fall back to the same release.
	fallbackVersion, err := clicompat.ResolveEmbeddedAgentSkillsVersion()
	require.NoError(t, err)
	withCachedCompatLatest(t, fallbackVersion)
	stubLatestSkillsReleaseRef(t, "v9.9.9", latestErr)
	fallbackRef := "v" + fallbackVersion
	body, err := json.Marshal(testManifest())
	require.NoError(t, err)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/"+fallbackRef+"/manifest.json" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write(body)
	}))
	t.Cleanup(srv.Close)
	t.Setenv("DATABRICKS_SKILLS_BASE_URL", srv.URL)
	return &GitHubManifestSource{}, fallbackRef
}

func testSkillsFallbackVersions(t *testing.T, run func(context.Context, ManifestSource, []*agents.Agent) error) {
	t.Helper()
	for _, failure := range []struct {
		name      string
		latestErr error
	}{
		{name: "release lookup failed", latestErr: errors.New("HTTP 403 fetching latest skills release")},
		{name: "latest manifest missing"},
	} {
		t.Run(failure.name, func(t *testing.T) {
			for _, tc := range []struct {
				name          string
				installedRef  string
				pluginInstall bool
				legacyState   bool
				unknown       bool
				downgrade     bool
			}{
				{name: "newer fallback", installedRef: "v0.0.1"},
				{name: "equal fallback"},
				{name: "older fallback", installedRef: "v9.9.8", downgrade: true},
				{name: "older fallback after plugin install", installedRef: "v9.9.8", pluginInstall: true, downgrade: true},
				{name: "unknown installed release", installedRef: "main", unknown: true},
				{name: "unknown release after plugin install", installedRef: "main", pluginInstall: true, unknown: true},
				{name: "legacy state after plugin install", installedRef: "v9.9.8", pluginInstall: true, legacyState: true, unknown: true},
			} {
				t.Run(tc.name, func(t *testing.T) {
					tmp := setupTestHome(t)
					ctx := cmdio.MockDiscard(t.Context())
					setupFetchMock(t)
					src, fallbackRef := setupSkillsFallback(t, failure.latestErr)
					installedRef := tc.installedRef
					if installedRef == "" {
						installedRef = fallbackRef
					}
					t.Setenv("DATABRICKS_SKILLS_REF", installedRef)
					targetAgents := []*agents.Agent{testAgent(tmp)}
					installedManifest := testManifest()
					switch {
					case tc.downgrade || tc.unknown:
						installedManifest.Skills["databricks-sql"] = SkillMeta{Version: "0.2.0", Files: []string{"SKILL.md"}}
						installedManifest.Skills["databricks-new"] = SkillMeta{Version: "0.1.0", Files: []string{"SKILL.md"}}
					case tc.installedRef != "":
						installedManifest.Skills["databricks-sql"] = SkillMeta{Version: "0.0.9", Files: []string{"SKILL.md"}}
					}
					require.NoError(t, InstallSkillsForAgents(ctx, &mockManifestSource{manifest: installedManifest}, targetAgents, InstallOptions{}))
					baseDir := filepath.Join(tmp, ".databricks", "aitools", "skills")
					if tc.legacyState {
						state, err := LoadState(baseDir)
						require.NoError(t, err)
						state.Files = nil
						require.NoError(t, SaveState(baseDir, state))
					}
					if tc.pluginInstall {
						require.NoError(t, RecordPluginInstalls(ctx, ScopeGlobal, map[string]PluginRecord{
							"claude-code": {Plugin: "databricks", Version: DisplaySkillsVersion(fallbackRef)},
						}, fallbackRef))
					}
					statePath := filepath.Join(baseDir, stateFileName)
					before, err := os.ReadFile(statePath)
					require.NoError(t, err)

					t.Setenv("DATABRICKS_SKILLS_REF", "")
					err = run(ctx, src, targetAgents)
					switch {
					case tc.downgrade:
						require.ErrorContains(t, err, "refusing to downgrade skills from 9.9.8 to "+DisplaySkillsVersion(fallbackRef))
						require.ErrorContains(t, err, "DATABRICKS_SKILLS_REF="+fallbackRef)
					case tc.unknown && failure.latestErr != nil:
						require.ErrorIs(t, err, failure.latestErr)
					case tc.unknown:
						require.ErrorIs(t, err, clicompat.ErrNotFound)
					default:
						require.NoError(t, err)
						state, err := LoadState(baseDir)
						require.NoError(t, err)
						assert.Equal(t, fallbackRef, state.Release)
						assert.Equal(t, map[string]string{"databricks-sql": "0.1.0", "databricks-jobs": "0.1.0"}, state.Skills)
						return
					}

					after, err := os.ReadFile(statePath)
					require.NoError(t, err)
					assert.Equal(t, before, after, "rejected fallback must not rewrite install state")
					for name := range installedManifest.Skills {
						for _, dir := range []string{baseDir, filepath.Join(tmp, ".test-agent", "skills")} {
							content, err := os.ReadFile(filepath.Join(dir, name, "SKILL.md"))
							require.NoError(t, err)
							assert.Equal(t, "# "+name+"/SKILL.md", string(content))
						}
					}
				})
			}
		})
	}
}

func TestInstallSkillsForAgentsFallbackVersions(t *testing.T) {
	testSkillsFallbackVersions(t, func(ctx context.Context, src ManifestSource, targetAgents []*agents.Agent) error {
		return InstallSkillsForAgents(ctx, src, targetAgents, InstallOptions{})
	})
}

func testSkillsRefSelection(t *testing.T, run func(context.Context, ManifestSource, []*agents.Agent) error) {
	t.Helper()
	for _, tc := range []struct {
		name         string
		installedRef string
		selectedRef  string
		envPin       bool
		compatPin    bool
		wantErr      bool
		// keepInstalled marks a selection that keeps the installed release.
		keepInstalled bool
		// allowDowngrade sets allow_downgrade on the compatibility pin.
		allowDowngrade bool
	}{
		{name: "environment pin", installedRef: "v9.9.8", selectedRef: testSkillsRef, envPin: true},
		// An older CLI on the machine can rewrite the shared cache without
		// use_latest, so an older compatibility pin must not downgrade.
		{name: "older compatibility pin", installedRef: "v9.9.8", selectedRef: testSkillsRef, compatPin: true, keepInstalled: true},
		// allow_downgrade is the remote rollback of a bad release.
		{name: "older compatibility pin that allows a downgrade", installedRef: "v9.9.8", selectedRef: testSkillsRef, compatPin: true, allowDowngrade: true},
		{name: "newer compatibility pin", installedRef: testSkillsRef, selectedRef: "v9.9.8", compatPin: true},
		{name: "latest after branch", installedRef: "main", selectedRef: "v9.9.9"},
		{name: "older latest release", installedRef: "v9.9.8", selectedRef: testSkillsRef, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tmp := setupTestHome(t)
			ctx := cmdio.MockDiscard(t.Context())
			setupFetchMock(t)
			t.Setenv("DATABRICKS_SKILLS_REF", tc.installedRef)
			targetAgents := []*agents.Agent{testAgent(tmp)}
			installedManifest := testManifest()
			version := "0.2.0"
			if tc.installedRef == "main" {
				version = "0.0.9"
			}
			installedManifest.Skills["databricks-sql"] = SkillMeta{Version: version, Files: []string{"SKILL.md"}}
			require.NoError(t, InstallSkillsForAgents(ctx, &mockManifestSource{manifest: installedManifest}, targetAgents, InstallOptions{}))

			t.Setenv("DATABRICKS_SKILLS_REF", "")
			switch {
			case tc.envPin:
				t.Setenv("DATABRICKS_SKILLS_REF", tc.selectedRef)
			case tc.compatPin && tc.allowDowngrade:
				withCachedCompatEntry(t, fmt.Sprintf(`{"appkit":"0.24.0","skills":%q,"allow_downgrade":true}`, DisplaySkillsVersion(tc.selectedRef)))
			case tc.compatPin:
				withCachedCompat(t, DisplaySkillsVersion(tc.selectedRef))
			default:
				withCachedCompat(t, clicompat.AgentSkillsLatest)
			}
			stubLatestSkillsReleaseRef(t, tc.selectedRef, nil)
			err := run(ctx, &mockManifestSource{manifest: testManifest()}, targetAgents)
			if tc.wantErr {
				require.ErrorContains(t, err, "refusing to downgrade skills")
			} else {
				require.NoError(t, err)
			}
			state, err := LoadState(filepath.Join(tmp, ".databricks", "aitools", "skills"))
			require.NoError(t, err)
			switch {
			case tc.wantErr:
				assert.Equal(t, tc.installedRef, state.Release)
				assert.Equal(t, version, state.Skills["databricks-sql"])
			case tc.keepInstalled:
				assert.Equal(t, tc.installedRef, state.Release)
			default:
				assert.Equal(t, tc.selectedRef, state.Release)
				assert.Equal(t, "0.1.0", state.Skills["databricks-sql"])
			}
		})
	}
}

func TestInstallSkillsForAgentsRefSelection(t *testing.T) {
	testSkillsRefSelection(t, func(ctx context.Context, src ManifestSource, targetAgents []*agents.Agent) error {
		return InstallSkillsForAgents(ctx, src, targetAgents, InstallOptions{})
	})
}

func TestCheckSkillsDowngrade(t *testing.T) {
	for _, tc := range []struct {
		name         string
		installedRef string
		ref          string
		wantErr      bool
	}{
		{name: "fresh install", ref: "v0.2.30"},
		{name: "same release", installedRef: "v0.2.30", ref: "v0.2.30"},
		{name: "numeric upgrade", installedRef: "v0.2.9", ref: "v0.2.30"},
		{name: "numeric downgrade", installedRef: "v0.2.30", ref: "v0.2.9", wantErr: true},
		{name: "prerelease upgrade", installedRef: "v0.2.30-rc.1", ref: "v0.2.30"},
		{name: "prerelease downgrade", installedRef: "v0.2.30", ref: "v0.2.30-rc.1", wantErr: true},
		{name: "build metadata", installedRef: "v0.2.30+test", ref: "v0.2.30"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := checkSkillsDowngrade(tc.installedRef, tc.ref, false)
			if tc.wantErr {
				require.ErrorContains(t, err, "refusing to downgrade skills")
				// The message names the fix; callers add no generic step to it.
				assert.ErrorAs(t, err, new(*RefusedError))
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestInstallSkillsForAgentsFallbackForFreshInstall(t *testing.T) {
	for _, pluginOnly := range []bool{false, true} {
		for _, missingManifest := range []bool{false, true} {
			t.Run(fmt.Sprintf("pluginOnly=%t/missingManifest=%t", pluginOnly, missingManifest), func(t *testing.T) {
				tmp := setupTestHome(t)
				ctx := cmdio.MockDiscard(t.Context())
				setupFetchMock(t)
				if pluginOnly {
					require.NoError(t, RecordPluginInstalls(ctx, ScopeGlobal, map[string]PluginRecord{
						"claude-code": {Plugin: "databricks", Version: "9.9.8"},
					}, "v9.9.8"))
				}
				var latestErr error
				if !missingManifest {
					latestErr = errors.New("HTTP 403 fetching latest skills release")
				}
				src, fallbackRef := setupSkillsFallback(t, latestErr)
				require.NoError(t, InstallSkillsForAgents(ctx, src, []*agents.Agent{testAgent(tmp)}, InstallOptions{}))
				state, err := LoadState(filepath.Join(tmp, ".databricks", "aitools", "skills"))
				require.NoError(t, err)
				require.NotNil(t, state)
				assert.Equal(t, fallbackRef, state.Release)
				assert.Len(t, state.Skills, 2)
				if pluginOnly {
					assert.Contains(t, state.Plugins, "claude-code")
				}
			})
		}
	}
}

func TestInstallSkillsForAgentsPreservesLegacySkillsOnFallback(t *testing.T) {
	tmp := setupTestHome(t)
	ctx := cmdio.MockDiscard(t.Context())
	baseDir := filepath.Join(tmp, ".databricks", "aitools", "skills")
	skillDir := filepath.Join(baseDir, "databricks-sql")
	require.NoError(t, os.MkdirAll(skillDir, 0o755))
	skillPath := filepath.Join(skillDir, "SKILL.md")
	require.NoError(t, os.WriteFile(skillPath, []byte("installed skill"), 0o644))
	latestErr := errors.New("network down")
	src, _ := setupSkillsFallback(t, latestErr)

	err := InstallSkillsForAgents(ctx, src, []*agents.Agent{testAgent(tmp)}, InstallOptions{})
	require.ErrorIs(t, err, latestErr)
	content, err := os.ReadFile(skillPath)
	require.NoError(t, err)
	assert.Equal(t, "installed skill", string(content))
	assert.NoFileExists(t, filepath.Join(baseDir, stateFileName))
}

func TestInstallPurgesStaleFileRecordsOnRefetch(t *testing.T) {
	tmp := setupTestHome(t)
	ctx := cmdio.MockDiscard(t.Context())
	setupFetchMock(t)
	t.Setenv("DATABRICKS_SKILLS_REF", testSkillsRef)

	agent := testAgent(tmp)
	globalDir := filepath.Join(tmp, ".databricks", "aitools", "skills")

	// v1: the skill ships two files.
	m1 := &Manifest{Version: "1", Skills: map[string]SkillMeta{
		"databricks-sql": {Version: "0.1.0", Files: []string{"a.md", "b.md"}},
	}}
	require.NoError(t, InstallSkillsForAgents(ctx, &mockManifestSource{manifest: m1}, []*agents.Agent{agent}, InstallOptions{SpecificSkills: []string{"databricks-sql"}}))
	st, err := LoadState(globalDir)
	require.NoError(t, err)
	require.Contains(t, st.Files, "databricks-sql/a.md")
	require.Contains(t, st.Files, "databricks-sql/b.md")

	// v2 drops b.md. Refetching must purge the stale record.
	t.Setenv("DATABRICKS_SKILLS_REF", "v0.2.0")
	m2 := &Manifest{Version: "2", Skills: map[string]SkillMeta{
		"databricks-sql": {Version: "0.2.0", Files: []string{"a.md"}},
	}}
	require.NoError(t, InstallSkillsForAgents(ctx, &mockManifestSource{manifest: m2}, []*agents.Agent{agent}, InstallOptions{SpecificSkills: []string{"databricks-sql"}}))
	st2, err := LoadState(globalDir)
	require.NoError(t, err)
	assert.Contains(t, st2.Files, "databricks-sql/a.md")
	assert.NotContains(t, st2.Files, "databricks-sql/b.md")
}

func TestInstallSkillForSingleWritesState(t *testing.T) {
	tmp := setupTestHome(t)
	ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())
	setupFetchMock(t)
	t.Setenv("DATABRICKS_SKILLS_REF", testSkillsRef)

	src := &mockManifestSource{manifest: testManifest()}
	agent := testAgent(tmp)

	err := InstallSkillsForAgents(ctx, src, []*agents.Agent{agent}, InstallOptions{
		SpecificSkills: []string{"databricks-sql"},
	})
	require.NoError(t, err)

	globalDir := filepath.Join(tmp, ".databricks", "aitools", "skills")
	state, err := LoadState(globalDir)
	require.NoError(t, err)
	require.NotNil(t, state)
	assert.Len(t, state.Skills, 1)
	assert.Equal(t, "0.1.0", state.Skills["databricks-sql"])

	assert.Contains(t, stderr.String(), "Installed 1 skill in ")
}

func TestInstallSkillsSpecificNotFound(t *testing.T) {
	tmp := setupTestHome(t)
	ctx := cmdio.MockDiscard(t.Context())
	setupFetchMock(t)
	t.Setenv("DATABRICKS_SKILLS_REF", testSkillsRef)

	src := &mockManifestSource{manifest: testManifest()}
	agent := testAgent(tmp)

	err := InstallSkillsForAgents(ctx, src, []*agents.Agent{agent}, InstallOptions{
		SpecificSkills: []string{"nonexistent"},
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), `skill "nonexistent" not found`)
}

func TestExperimentalSkillsSkippedByDefault(t *testing.T) {
	tmp := setupTestHome(t)
	ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())
	setupFetchMock(t)
	t.Setenv("DATABRICKS_SKILLS_REF", testSkillsRef)

	manifest := testManifest()
	manifest.Skills["databricks-iceberg"] = SkillMeta{
		Version: "0.1.0",
		Files:   []string{"SKILL.md"},
		RepoDir: experimentalRepoPath,
	}

	src := &mockManifestSource{manifest: manifest}
	agent := testAgent(tmp)

	err := InstallSkillsForAgents(ctx, src, []*agents.Agent{agent}, InstallOptions{})
	require.NoError(t, err)

	globalDir := filepath.Join(tmp, ".databricks", "aitools", "skills")
	state, err := LoadState(globalDir)
	require.NoError(t, err)
	// Only non-experimental skills should be installed.
	assert.Len(t, state.Skills, 2)
	assert.NotContains(t, state.Skills, "databricks-iceberg")

	assert.Contains(t, stderr.String(), "Installed 2 skills in ")
}

func TestExperimentalSkillsIncludedWithFlag(t *testing.T) {
	tmp := setupTestHome(t)
	ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())
	setupFetchMock(t)
	t.Setenv("DATABRICKS_SKILLS_REF", testSkillsRef)

	manifest := testManifest()
	manifest.Skills["databricks-iceberg"] = SkillMeta{
		Version: "0.1.0",
		Files:   []string{"SKILL.md"},
		RepoDir: experimentalRepoPath,
	}

	src := &mockManifestSource{manifest: manifest}
	agent := testAgent(tmp)

	err := InstallSkillsForAgents(ctx, src, []*agents.Agent{agent}, InstallOptions{
		IncludeExperimental: true,
	})
	require.NoError(t, err)

	globalDir := filepath.Join(tmp, ".databricks", "aitools", "skills")
	state, err := LoadState(globalDir)
	require.NoError(t, err)
	assert.Len(t, state.Skills, 3)
	assert.Contains(t, state.Skills, "databricks-iceberg")
	assert.True(t, state.IncludeExperimental)

	assert.Contains(t, stderr.String(), "Installed 3 skills in ")
}

func TestMinCLIVersionSkipWithWarningForInstallAll(t *testing.T) {
	tmp := setupTestHome(t)
	ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())
	setupFetchMock(t)
	t.Setenv("DATABRICKS_SKILLS_REF", testSkillsRef)
	setBuildVersion(t, "0.200.0")

	// Capture log output to verify the warning.
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelWarn}))
	ctx = log.NewContext(ctx, logger)

	manifest := testManifest()
	manifest.Skills["databricks-future"] = SkillMeta{
		Version:   "0.1.0",
		Files:     []string{"SKILL.md"},
		MinCLIVer: "0.300.0",
	}

	src := &mockManifestSource{manifest: manifest}
	agent := testAgent(tmp)

	err := InstallSkillsForAgents(ctx, src, []*agents.Agent{agent}, InstallOptions{})
	require.NoError(t, err)

	globalDir := filepath.Join(tmp, ".databricks", "aitools", "skills")
	state, err := LoadState(globalDir)
	require.NoError(t, err)
	// The high-version skill should be skipped.
	assert.Len(t, state.Skills, 2)
	assert.NotContains(t, state.Skills, "databricks-future")

	assert.Contains(t, stderr.String(), "Installed 2 skills in ")
	assert.Contains(t, logBuf.String(), "requires CLI version 0.300.0")
}

func TestMinCLIVersionHardErrorForInstallSingle(t *testing.T) {
	tmp := setupTestHome(t)
	ctx := cmdio.MockDiscard(t.Context())
	setupFetchMock(t)
	t.Setenv("DATABRICKS_SKILLS_REF", testSkillsRef)
	setBuildVersion(t, "0.200.0")

	manifest := testManifest()
	manifest.Skills["databricks-future"] = SkillMeta{
		Version:   "0.1.0",
		Files:     []string{"SKILL.md"},
		MinCLIVer: "0.300.0",
	}

	src := &mockManifestSource{manifest: manifest}
	agent := testAgent(tmp)

	err := InstallSkillsForAgents(ctx, src, []*agents.Agent{agent}, InstallOptions{
		SpecificSkills: []string{"databricks-future"},
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "requires CLI version 0.300.0")
	assert.Contains(t, err.Error(), "running 0.200.0")
}

func TestIdempotentSecondInstallSkips(t *testing.T) {
	tmp := setupTestHome(t)
	ctx := cmdio.MockDiscard(t.Context())
	setupFetchMock(t)
	t.Setenv("DATABRICKS_SKILLS_REF", testSkillsRef)

	src := &mockManifestSource{manifest: testManifest()}
	agent := testAgent(tmp)

	// First install.
	err := InstallSkillsForAgents(ctx, src, []*agents.Agent{agent}, InstallOptions{})
	require.NoError(t, err)

	// Track fetch calls on second install.
	fetchCalls := 0
	orig := fetchFileFn
	t.Cleanup(func() { fetchFileFn = orig })
	fetchFileFn = func(_ context.Context, _, _, skillName, filePath string) ([]byte, error) {
		fetchCalls++
		return []byte("# " + skillName + "/" + filePath), nil
	}

	// Second install with same version.
	err = InstallSkillsForAgents(ctx, src, []*agents.Agent{agent}, InstallOptions{})
	require.NoError(t, err)

	// No files should be fetched since everything is up to date.
	assert.Equal(t, 0, fetchCalls)
}

func TestIdempotentInstallUpdatesNewVersions(t *testing.T) {
	tmp := setupTestHome(t)
	ctx := cmdio.MockDiscard(t.Context())
	setupFetchMock(t)
	t.Setenv("DATABRICKS_SKILLS_REF", testSkillsRef)

	src := &mockManifestSource{manifest: testManifest()}
	agent := testAgent(tmp)

	// First install.
	err := InstallSkillsForAgents(ctx, src, []*agents.Agent{agent}, InstallOptions{})
	require.NoError(t, err)

	// Update manifest with a new version for one skill.
	updatedManifest := testManifest()
	updatedManifest.Skills["databricks-sql"] = SkillMeta{
		Version: "0.2.0",
		Files:   []string{"SKILL.md"},
	}
	src2 := &mockManifestSource{manifest: updatedManifest}

	// Track which skills are fetched.
	var fetchedSkills []string
	orig := fetchFileFn
	t.Cleanup(func() { fetchFileFn = orig })
	fetchFileFn = func(_ context.Context, _, _, skillName, filePath string) ([]byte, error) {
		fetchedSkills = append(fetchedSkills, skillName)
		return []byte("# " + skillName + "/" + filePath), nil
	}

	// Second install with updated manifest.
	err = InstallSkillsForAgents(ctx, src2, []*agents.Agent{agent}, InstallOptions{})
	require.NoError(t, err)

	// Only databricks-sql should be re-fetched (version changed from 0.1.0 to 0.2.0).
	// databricks-jobs keeps version 0.1.0 and should be skipped by the idempotency check.
	assert.Contains(t, fetchedSkills, "databricks-sql")
	assert.NotContains(t, fetchedSkills, "databricks-jobs")

	globalDir := filepath.Join(tmp, ".databricks", "aitools", "skills")
	state, err := LoadState(globalDir)
	require.NoError(t, err)
	assert.Equal(t, testSkillsRef, state.Release)
	assert.Equal(t, "0.2.0", state.Skills["databricks-sql"])
}

func TestLegacyTargetedInstallBlockedFromLegacyDir(t *testing.T) {
	tmp := setupTestHome(t)
	ctx := cmdio.MockDiscard(t.Context())
	setupFetchMock(t)
	t.Setenv("DATABRICKS_SKILLS_REF", testSkillsRef)

	// Skills in the legacy location (~/.databricks/agent-skills), no state file.
	legacyDir := filepath.Join(tmp, ".databricks", "agent-skills")
	require.NoError(t, os.MkdirAll(filepath.Join(legacyDir, "databricks-sql"), 0o755))

	src := &mockManifestSource{manifest: testManifest()}
	agent := testAgent(tmp)

	// A targeted install must be blocked when a legacy install is detected via
	// the legacy dir, mirroring the canonical-dir case.
	err := InstallSkillsForAgents(ctx, src, []*agents.Agent{agent}, InstallOptions{
		SpecificSkills: []string{"databricks-sql"},
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "legacy install detected")
	assert.ErrorAs(t, err, new(*RefusedError))
}

func TestIdempotentInstallReinstallsForNewAgent(t *testing.T) {
	tmp := setupTestHome(t)
	ctx := cmdio.MockDiscard(t.Context())
	setupFetchMock(t)
	t.Setenv("DATABRICKS_SKILLS_REF", testSkillsRef)

	src := &mockManifestSource{manifest: testManifest()}
	agent1 := testAgent(tmp)

	// First install for agent1.
	err := InstallSkillsForAgents(ctx, src, []*agents.Agent{agent1}, InstallOptions{})
	require.NoError(t, err)

	// Create a second agent.
	agent2Dir := filepath.Join(tmp, ".second-agent")
	require.NoError(t, os.MkdirAll(agent2Dir, 0o755))
	agent2 := &agents.Agent{
		Name:        "second-agent",
		DisplayName: "Second Agent",
		ConfigDir: func(_ context.Context) (string, error) {
			return agent2Dir, nil
		},
	}

	// Track fetch calls for second install (with both agents).
	fetchCalls := 0
	orig := fetchFileFn
	t.Cleanup(func() { fetchFileFn = orig })
	fetchFileFn = func(_ context.Context, _, _, skillName, filePath string) ([]byte, error) {
		fetchCalls++
		return []byte("# " + skillName + "/" + filePath), nil
	}

	// Second install with both agents, same version.
	err = InstallSkillsForAgents(ctx, src, []*agents.Agent{agent1, agent2}, InstallOptions{})
	require.NoError(t, err)

	// Skills should be re-fetched because agent2 doesn't have them yet.
	assert.Positive(t, fetchCalls, "should re-install skills for new agent")

	// Verify agent2 got the skills.
	agent2SkillsDir := filepath.Join(agent2Dir, "skills")
	_, err = os.Stat(filepath.Join(agent2SkillsDir, "databricks-sql"))
	assert.NoError(t, err, "agent2 should have databricks-sql")
}

func TestInstallSkillsForAgentsReportsAgentWithUnwritableSkillsDir(t *testing.T) {
	tests := []struct {
		name       string
		withOther  bool
		wantPrints bool
	}{
		// One agent gets copies of the skill files.
		{name: "only agent", withOther: false, wantPrints: false},
		// Two agents get symlinks; the other agent still gets the skills.
		{name: "with another agent", withOther: true, wantPrints: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tmp := setupTestHome(t)
			ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())
			setupFetchMock(t)
			t.Setenv("DATABRICKS_SKILLS_REF", testSkillsRef)

			// A file where the skills directory belongs cannot be written to on
			// any OS, unlike a directory without write permission on Windows.
			broken := testAgent(tmp)
			require.NoError(t, os.WriteFile(filepath.Join(tmp, ".test-agent", "skills"), nil, 0o644))
			targets := []*agents.Agent{broken}
			otherDir := filepath.Join(tmp, ".other-agent")
			if tc.withOther {
				require.NoError(t, os.MkdirAll(otherDir, 0o755))
				targets = append(targets, &agents.Agent{
					Name:        "other-agent",
					DisplayName: "Other Agent",
					ConfigDir:   func(context.Context) (string, error) { return otherDir, nil },
				})
			}

			err := InstallSkillsForAgents(ctx, &mockManifestSource{manifest: testManifest()}, targets, InstallOptions{})

			agentsErr, ok := errors.AsType[*AgentSkillsError](err)
			require.True(t, ok, "want *AgentSkillsError, got %v", err)
			require.Len(t, agentsErr.Failures, 1)
			assert.Equal(t, broken, agentsErr.Failures[0].Agent)
			assert.Equal(t, 2, agentsErr.Failures[0].Skills)
			assert.Contains(t, agentsErr.Failures[0].Reason(), "could not install 2 skills: ")

			// The skills are installed and recorded for the agents that got them.
			state, err := LoadState(filepath.Join(tmp, ".databricks", "aitools", "skills"))
			require.NoError(t, err)
			require.NotNil(t, state)
			assert.Len(t, state.Skills, 2)
			if tc.withOther {
				assert.FileExists(t, filepath.Join(otherDir, "skills", "databricks-sql", "SKILL.md"))
			}
			assert.Equal(t, tc.wantPrints, strings.Contains(stderr.String(), "Installed 2 skills in "))
		})
	}
}

// An agent that got some of the skills counts toward the summary, and its
// failure names how many skills it is missing.
func TestInstallSkillsForAgentsReportsAgentMissingSomeSkills(t *testing.T) {
	tmp := setupTestHome(t)
	ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())
	setupFetchMock(t)
	t.Setenv("DATABRICKS_SKILLS_REF", testSkillsRef)

	// A skill of another tool is in the way of databricks-jobs, and it cannot
	// be moved aside.
	agent := testAgent(tmp)
	inTheWay := filepath.Join(tmp, ".test-agent", "skills", "databricks-jobs")
	require.NoError(t, os.MkdirAll(inTheWay, 0o755))
	orig := renamePathFn
	t.Cleanup(func() { renamePathFn = orig })
	renamePathFn = func(oldpath, newpath string) error {
		if oldpath == inTheWay {
			return &os.LinkError{Op: "rename", Old: oldpath, New: newpath, Err: fs.ErrPermission}
		}
		return os.Rename(oldpath, newpath)
	}

	err := InstallSkillsForAgents(ctx, &mockManifestSource{manifest: testManifest()}, []*agents.Agent{agent}, InstallOptions{})

	agentsErr, ok := errors.AsType[*AgentSkillsError](err)
	require.True(t, ok, "want *AgentSkillsError, got %v", err)
	require.Len(t, agentsErr.Failures, 1)
	f := agentsErr.Failures[0]
	assert.True(t, f.Partial())
	assert.Equal(t, 1, f.Skills)
	assert.Equal(t, 2, f.Total)
	assert.True(t, strings.HasPrefix(f.Notice(), "Test Agent is missing 1 of 2 skills: "), f.Notice())
	assert.FileExists(t, filepath.Join(tmp, ".test-agent", "skills", "databricks-sql", "SKILL.md"))
	assert.Contains(t, stderr.String(), "Installed 2 skills in ")
}

func TestLegacyTargetedInstallBlocked(t *testing.T) {
	tmp := setupTestHome(t)
	ctx := cmdio.MockDiscard(t.Context())
	setupFetchMock(t)
	t.Setenv("DATABRICKS_SKILLS_REF", testSkillsRef)

	// Create skills on disk at canonical location but no state file (legacy).
	globalDir := filepath.Join(tmp, ".databricks", "aitools", "skills")
	require.NoError(t, os.MkdirAll(filepath.Join(globalDir, "databricks-sql"), 0o755))

	src := &mockManifestSource{manifest: testManifest()}
	agent := testAgent(tmp)

	// Targeted install should fail on legacy setup.
	err := InstallSkillsForAgents(ctx, src, []*agents.Agent{agent}, InstallOptions{
		SpecificSkills: []string{"databricks-sql"},
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "legacy install detected")
}

func TestLegacyFullInstallAllowed(t *testing.T) {
	tmp := setupTestHome(t)
	ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())
	setupFetchMock(t)
	t.Setenv("DATABRICKS_SKILLS_REF", testSkillsRef)

	// Create skills on disk at canonical location but no state file (legacy).
	globalDir := filepath.Join(tmp, ".databricks", "aitools", "skills")
	require.NoError(t, os.MkdirAll(filepath.Join(globalDir, "databricks-sql"), 0o755))

	src := &mockManifestSource{manifest: testManifest()}
	agent := testAgent(tmp)

	// Full install (no SpecificSkills) should succeed and rebuild state silently.
	err := InstallSkillsForAgents(ctx, src, []*agents.Agent{agent}, InstallOptions{})
	require.NoError(t, err)

	assert.Contains(t, stderr.String(), "Installed 2 skills in ")

	state, err := LoadState(globalDir)
	require.NoError(t, err)
	require.NotNil(t, state)
	assert.Len(t, state.Skills, 2)
}

// The recovery step for a corrupt state file is to move it aside and install
// all skills: with skills on disk and no state, a targeted install is refused.
func TestCorruptStateRecoveryNeedsFullInstall(t *testing.T) {
	tmp := setupTestHome(t)
	ctx := cmdio.MockDiscard(t.Context())
	setupFetchMock(t)
	t.Setenv("DATABRICKS_SKILLS_REF", testSkillsRef)

	globalDir := filepath.Join(tmp, ".databricks", "aitools", "skills")
	require.NoError(t, os.MkdirAll(filepath.Join(globalDir, "databricks-sql"), 0o755))
	statePath := filepath.Join(globalDir, ".state.json")
	require.NoError(t, os.WriteFile(statePath, []byte("{not json"), 0o644))

	src := &mockManifestSource{manifest: testManifest()}
	agent := testAgent(tmp)
	targeted := InstallOptions{SpecificSkills: []string{"databricks-sql"}}

	err := InstallSkillsForAgents(ctx, src, []*agents.Agent{agent}, targeted)
	_, ok := errors.AsType[*StateError](err)
	require.True(t, ok, "want *StateError, got %v", err)

	require.NoError(t, os.Rename(statePath, statePath+".bak"))
	err = InstallSkillsForAgents(ctx, src, []*agents.Agent{agent}, targeted)
	require.ErrorContains(t, err, "legacy install detected")

	require.NoError(t, InstallSkillsForAgents(ctx, src, []*agents.Agent{agent}, InstallOptions{}))
	state, err := LoadState(globalDir)
	require.NoError(t, err)
	require.NotNil(t, state)
	assert.Len(t, state.Skills, 2)
}

// --- Project scope tests ---

func testProjectAgent(tmpHome string) *agents.Agent {
	return &agents.Agent{
		Name:                  "test-project-agent",
		DisplayName:           "Test Project Agent",
		SupportsProjectSkills: true,
		ProjectConfigDir:      ".test-project-agent",
		ConfigDir: func(_ context.Context) (string, error) {
			return filepath.Join(tmpHome, ".test-project-agent"), nil
		},
	}
}

func TestInstallProjectScopeWritesState(t *testing.T) {
	tmp := setupTestHome(t)
	ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())
	setupFetchMock(t)
	t.Setenv("DATABRICKS_SKILLS_REF", testSkillsRef)

	// Use project dir as cwd.
	projectDir := filepath.Join(tmp, "myproject")
	require.NoError(t, os.MkdirAll(projectDir, 0o755))
	t.Chdir(projectDir)

	src := &mockManifestSource{manifest: testManifest()}
	agent := testProjectAgent(tmp)

	err := InstallSkillsForAgents(ctx, src, []*agents.Agent{agent}, InstallOptions{Scope: ScopeProject})
	require.NoError(t, err)

	projectSkillsDir := filepath.Join(projectDir, ".databricks", "aitools", "skills")
	state, err := LoadState(projectSkillsDir)
	require.NoError(t, err)
	require.NotNil(t, state)
	assert.Equal(t, ScopeProject, state.Scope)
	assert.Equal(t, testSkillsRef, state.Release)
	assert.Len(t, state.Skills, 2)

	assert.Contains(t, stderr.String(), "Installed 2 skills in "+filepath.ToSlash(projectSkillsDir)+".")
}

func TestInstallProjectScopeCreatesSymlinks(t *testing.T) {
	tmp := setupTestHome(t)
	ctx := cmdio.MockDiscard(t.Context())
	setupFetchMock(t)
	t.Setenv("DATABRICKS_SKILLS_REF", testSkillsRef)

	projectDir := filepath.Join(tmp, "myproject")
	require.NoError(t, os.MkdirAll(projectDir, 0o755))
	t.Chdir(projectDir)

	// Use os.Getwd() to match the path the installer sees (macOS may resolve symlinks).
	cwd, err := os.Getwd()
	require.NoError(t, err)

	src := &mockManifestSource{manifest: testManifest()}
	agent := testProjectAgent(tmp)

	err = InstallSkillsForAgents(ctx, src, []*agents.Agent{agent}, InstallOptions{Scope: ScopeProject})
	require.NoError(t, err)

	// Check that agent's project skills dir has relative symlinks.
	agentSkillDir := filepath.Join(projectDir, ".test-project-agent", "skills")
	for _, skill := range []string{"databricks-sql", "databricks-jobs"} {
		link := filepath.Join(agentSkillDir, skill)
		fi, err := os.Lstat(link)
		require.NoError(t, err, "symlink should exist for %s", skill)
		assert.NotEqual(t, os.FileMode(0), fi.Mode()&os.ModeSymlink, "should be a symlink for %s", skill)

		target, err := os.Readlink(link)
		require.NoError(t, err)
		// Project scope should use relative symlinks for portability.
		expectedRel := filepath.Join("..", "..", ".databricks", "aitools", "skills", skill)
		assert.Equal(t, expectedRel, target)

		// Verify the symlink resolves to a valid directory with the expected content.
		resolved, err := filepath.EvalSymlinks(link)
		require.NoError(t, err)
		expectedResolved, err := filepath.EvalSymlinks(filepath.Join(cwd, ".databricks", "aitools", "skills", skill))
		require.NoError(t, err)
		assert.Equal(t, expectedResolved, resolved)
	}
}

func TestInstallProjectScopeFiltersIncompatibleAgents(t *testing.T) {
	tmp := setupTestHome(t)
	ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())
	setupFetchMock(t)
	t.Setenv("DATABRICKS_SKILLS_REF", testSkillsRef)

	projectDir := filepath.Join(tmp, "myproject")
	require.NoError(t, os.MkdirAll(projectDir, 0o755))
	t.Chdir(projectDir)

	src := &mockManifestSource{manifest: testManifest()}

	compatibleAgent := testProjectAgent(tmp)
	incompatibleAgent := &agents.Agent{
		Name:        "no-project-agent",
		DisplayName: "No Project Agent",
		ConfigDir: func(_ context.Context) (string, error) {
			return filepath.Join(tmp, ".no-project-agent"), nil
		},
	}

	err := InstallSkillsForAgents(ctx, src, []*agents.Agent{compatibleAgent, incompatibleAgent}, InstallOptions{Scope: ScopeProject})
	require.NoError(t, err)

	assert.Contains(t, stderr.String(), "Skipped No Project Agent: does not support project-scoped skills.")
	assert.Contains(t, stderr.String(), "Installed 2 skills in ")
}

func TestInstallProjectScopeZeroCompatibleAgentsReturnsError(t *testing.T) {
	tmp := setupTestHome(t)
	ctx := cmdio.MockDiscard(t.Context())
	setupFetchMock(t)
	t.Setenv("DATABRICKS_SKILLS_REF", testSkillsRef)

	projectDir := filepath.Join(tmp, "myproject")
	require.NoError(t, os.MkdirAll(projectDir, 0o755))
	t.Chdir(projectDir)

	src := &mockManifestSource{manifest: testManifest()}

	// Only provide agents that don't support project scope.
	globalOnlyAgent := &agents.Agent{
		Name:        "no-project-agent",
		DisplayName: "No Project Agent",
		ConfigDir: func(_ context.Context) (string, error) {
			return filepath.Join(tmp, ".no-project-agent"), nil
		},
	}

	err := InstallSkillsForAgents(ctx, src, []*agents.Agent{globalOnlyAgent}, InstallOptions{Scope: ScopeProject})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no agents support project-scoped skills")
	assert.Contains(t, err.Error(), "No Project Agent")
}

func TestInstallKeepsNameWhenRepoDirChanges(t *testing.T) {
	tmp := setupTestHome(t)
	// Pin the ref so the install doesn't look up the latest release on GitHub.
	t.Setenv("DATABRICKS_SKILLS_REF", testSkillsRef)
	ctx := cmdio.MockDiscard(t.Context())
	agent := testAgent(tmp)
	var fetchedFrom []string
	orig := fetchFileFn
	t.Cleanup(func() { fetchFileFn = orig })
	fetchFileFn = func(_ context.Context, _, repoDir, skillName, filePath string) ([]byte, error) {
		fetchedFrom = append(fetchedFrom, filepath.Join(repoDir, skillName, filePath))
		return []byte("# " + skillName + "/" + filePath), nil
	}

	stableManifest := &Manifest{
		Version: "1",
		Skills: map[string]SkillMeta{
			"databricks-jobs": {Version: "0.1.0", Files: []string{"SKILL.md"}},
		},
	}
	require.NoError(t, InstallSkillsForAgents(
		ctx, &mockManifestSource{manifest: stableManifest},
		[]*agents.Agent{agent}, InstallOptions{},
	))

	globalDir := filepath.Join(tmp, ".databricks", "aitools", "skills")
	require.DirExists(t, filepath.Join(globalDir, "databricks-jobs"))
	assert.Contains(t, fetchedFrom, filepath.Join(stableSkillsRepoPath, "databricks-jobs", "SKILL.md"))
	fetchedFrom = nil

	experimentalManifest := &Manifest{
		Version: "1",
		Skills: map[string]SkillMeta{
			"databricks-jobs": {Version: "0.1.0", Files: []string{"SKILL.md"}, RepoDir: experimentalRepoPath},
		},
	}
	require.NoError(t, InstallSkillsForAgents(
		ctx, &mockManifestSource{manifest: experimentalManifest},
		[]*agents.Agent{agent}, InstallOptions{IncludeExperimental: true},
	))

	state, err := LoadState(globalDir)
	require.NoError(t, err)
	assert.Equal(t, "0.1.0", state.Skills["databricks-jobs"])
	assert.Equal(t, experimentalRepoPath, state.RepoDirs["databricks-jobs"])
	assert.DirExists(t, filepath.Join(globalDir, "databricks-jobs"))
	assert.Contains(t, fetchedFrom, filepath.Join(experimentalRepoPath, "databricks-jobs", "SKILL.md"))
}

func TestProjectScopeCapabilitiesSetCorrectly(t *testing.T) {
	type capabilities struct{ plugin, skills bool }
	expected := map[string]capabilities{
		"claude-code": {plugin: true, skills: true},
		"cursor":      {},
		"codex":       {skills: true},
		"opencode":    {},
		"copilot":     {},
		"antigravity": {},
		"pi":          {skills: true},
		"gemini":      {skills: true},
		"goose":       {skills: true},
		"kiro":        {skills: true},
	}

	for _, agent := range agents.Registry {
		want, ok := expected[agent.Name]
		require.True(t, ok, "missing expected entry for %s", agent.Name)
		assert.Equal(t, want.plugin, agent.SupportsProjectPlugin, "SupportsProjectPlugin for %s", agent.Name)
		assert.Equal(t, want.skills, agent.SupportsProjectSkills, "SupportsProjectSkills for %s", agent.Name)
	}
}

func TestResolveReleaseDefaultsToLatest(t *testing.T) {
	// cli-compat tracks latest, so we resolve the skills repo's latest release
	// tag rather than tracking the default branch. Both spellings track it: the
	// "latest" sentinel of older manifests and "use_latest" next to a pin.
	t.Setenv("DATABRICKS_SKILLS_REF", "")
	stubLatestSkillsReleaseRef(t, "v0.2.8", nil)
	for name, cache := range map[string]func(*testing.T){
		"latest sentinel": func(t *testing.T) { withCachedCompat(t, clicompat.AgentSkillsLatest) },
		"use_latest":      func(t *testing.T) { withCachedCompatLatest(t, "0.1.0") },
	} {
		t.Run(name, func(t *testing.T) {
			cache(t)

			rel, err := skills.ResolveRelease(t.Context(), "", true)
			require.NoError(t, err)
			assert.Equal(t, "v0.2.8", rel.Ref)
			assert.False(t, rel.Pinned, "tracking latest is not an explicit pin")
			assert.NoError(t, rel.LookupErr)
		})
	}
}

func TestResolveReleaseDefaultManifest(t *testing.T) {
	var m clicompat.Manifest
	require.NoError(t, json.Unmarshal(build.CLICompatManifestJSON, &m))

	// Whether a range tracks latest and its pin come from the embedded manifest,
	// so routine skills bumps need no test changes.
	for _, version := range []string{"0.299.2", "1.0.0", "1.19.9", "1.20.0", "1.21.0", "1.21.9", "1.22.0", "1.23.0", "0.0.0-dev+test"} {
		entry, err := clicompat.Resolve(m, version)
		require.NoError(t, err)
		latest := entry.UseLatest || entry.AgentSkills == clicompat.AgentSkillsLatest

		for _, offline := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/offline=%t", version, offline), func(t *testing.T) {
				t.Setenv("DATABRICKS_SKILLS_REF", "")
				setBuildVersion(t, version)
				cacheDir := t.TempDir()
				t.Setenv("DATABRICKS_CACHE_DIR", cacheDir)
				require.NoError(t, os.WriteFile(filepath.Join(cacheDir, "compat-manifest.json"), build.CLICompatManifestJSON, 0o600))
				var latestErr error
				if offline {
					latestErr = errors.New("HTTP 403 fetching latest skills release")
				}
				stubLatestSkillsReleaseRef(t, "v9.9.9", latestErr)

				rel, err := skills.ResolveRelease(t.Context(), "", true)
				require.NoError(t, err)
				switch {
				case latest && offline:
					assert.Equal(t, clicompat.NewestRelease(entry.AgentSkills, build.AgentSkillsFallbackVersion()), rel.Ref)
					assert.False(t, rel.Pinned)
					assert.ErrorIs(t, rel.LookupErr, latestErr)
				case latest:
					assert.Equal(t, "v9.9.9", rel.Ref)
					assert.False(t, rel.Pinned)
					assert.NoError(t, rel.LookupErr)
				default:
					assert.Equal(t, "v"+entry.AgentSkills, rel.Ref)
					assert.True(t, rel.Pinned)
					assert.NoError(t, rel.LookupErr)
				}
			})
		}
	}
}

func TestResolveReleaseLatestReleaseLookupFails(t *testing.T) {
	setBuildVersion(t, "1.22.0")
	t.Setenv("DATABRICKS_SKILLS_REF", "")
	latestErr := errors.New("network down")
	stubLatestSkillsReleaseRef(t, "", latestErr)
	// The embedded manifest pins this CLI, and a development build knows no
	// release from build time, so the embedded pin is the floor of the fallback.
	embedded, err := clicompat.ResolveEmbeddedAgentSkillsVersion()
	require.NoError(t, err)
	embeddedRef := "v" + embedded

	for _, tc := range []struct {
		name         string
		pin          string // "" for the "latest" sentinel
		installedRef string
		wantRef      string
	}{
		{name: "sentinel falls back to the embedded release", wantRef: embeddedRef},
		{name: "older pin falls back to the embedded release", pin: "0.0.1", wantRef: embeddedRef},
		{name: "newer pin wins", pin: "9.9.9", wantRef: "v9.9.9"},
		{name: "newer installed release wins", pin: "0.0.1", installedRef: "v9.9.8", wantRef: "v9.9.8"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.pin == "" {
				withCachedCompat(t, clicompat.AgentSkillsLatest)
			} else {
				withCachedCompatLatest(t, tc.pin)
			}

			rel, err := skills.ResolveRelease(t.Context(), tc.installedRef, true)
			require.NoError(t, err, "a failed lookup falls back instead of failing")
			assert.Equal(t, tc.wantRef, rel.Ref)
			assert.False(t, rel.Pinned, "the fallback is not a pin")
			assert.ErrorIs(t, rel.LookupErr, latestErr)

			// Without the fallback, the lookup error is returned.
			_, err = skills.ResolveRelease(t.Context(), tc.installedRef, false)
			require.ErrorIs(t, err, latestErr)
		})
	}
}

func TestFetchSkillsManifestWithFallback(t *testing.T) {
	const missingRef = "v9.9.9"
	setBuildVersion(t, "1.22.0")
	fallbackVersion, err := clicompat.ResolveEmbeddedAgentSkillsVersion()
	require.NoError(t, err)
	fallbackRef := "v" + fallbackVersion

	tests := []struct {
		name          string
		status        int
		allowFallback bool
		wantRef       string
		wantErr       bool
	}{
		{name: "latest manifest missing", status: http.StatusNotFound, allowFallback: true, wantRef: fallbackRef},
		{name: "explicit pin missing", status: http.StatusNotFound, wantRef: missingRef, wantErr: true},
		{name: "server error", status: http.StatusInternalServerError, allowFallback: true, wantRef: missingRef, wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			body, err := json.Marshal(testManifest())
			require.NoError(t, err)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/"+fallbackRef+"/manifest.json" {
					w.WriteHeader(tc.status)
					return
				}
				_, _ = w.Write(body)
			}))
			defer srv.Close()
			t.Setenv("DATABRICKS_SKILLS_BASE_URL", srv.URL)

			manifest, ref, err := FetchSkillsManifestWithFallback(
				cmdio.MockDiscard(t.Context()), &GitHubManifestSource{}, missingRef, tc.allowFallback,
			)
			assert.Equal(t, tc.wantRef, ref)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, "1", manifest.Version)
		})
	}
}

func TestResolveReleaseEnvEscapeHatch(t *testing.T) {
	t.Setenv("DATABRICKS_SKILLS_REF", "v9.9.9")

	rel, err := skills.ResolveRelease(t.Context(), "", true)
	require.NoError(t, err)
	assert.Equal(t, Release{Ref: "v9.9.9", Pinned: true}, rel, "an explicit ref is a pin")
}

func TestResolveReleasePinnedByCliCompat(t *testing.T) {
	// cli-compat reports a concrete version: the remote safety valve pinning this
	// CLI (e.g. after a future breaking change).
	t.Setenv("DATABRICKS_SKILLS_REF", "")
	withCachedCompat(t, "0.1.5")

	rel, err := skills.ResolveRelease(t.Context(), "", true)
	require.NoError(t, err, "ResolveRelease should succeed via cached manifest")
	assert.Equal(t, Release{Ref: "v0.1.5", Pinned: true}, rel, "a cli-compat pin is explicit")
}

func TestDisplaySkillsVersion(t *testing.T) {
	assert.Equal(t, "0.2.5", DisplaySkillsVersion("v0.2.5"))
	assert.Equal(t, "0.2.5", DisplaySkillsVersion("0.2.5"))
	assert.Equal(t, "latest", DisplaySkillsVersion("latest"))
}

// withCachedCompat pre-populates the cli-compat cache so resolution is offline
// and deterministic (a fresh local cache is tier 1, ahead of the network). A
// single "0.0.0" entry matches every CLI version, including dev test builds.
func withCachedCompat(t *testing.T, skills string) {
	t.Helper()
	withCachedCompatEntry(t, fmt.Sprintf(`{"appkit":"0.24.0","skills":%q}`, skills))
}

// withCachedCompatEntry is withCachedCompat for a manifest whose single entry is
// the given JSON object.
func withCachedCompatEntry(t *testing.T, entry string) {
	t.Helper()
	cacheDir := t.TempDir()
	t.Setenv("DATABRICKS_CACHE_DIR", cacheDir)
	require.NoError(t, os.WriteFile(filepath.Join(cacheDir, "compat-manifest.json"), []byte(`{"0.0.0":`+entry+`}`), 0o644))
}

// withCachedCompatLatest is withCachedCompat for a manifest that tracks the
// latest release, with fallback as the release to fall back to.
func withCachedCompatLatest(t *testing.T, fallback string) {
	t.Helper()
	withCachedCompatEntry(t, fmt.Sprintf(`{"appkit":"0.24.0","skills":%q,"use_latest":true}`, fallback))
}

func TestFetchLatestSkillsReleaseRef(t *testing.T) {
	for _, tc := range []struct {
		name      string
		published bool
	}{
		{name: "published release", published: true},
		// The version file runs ahead of the tags while a release is cut.
		{name: "release without a tag yet"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var paths []string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				paths = append(paths, r.URL.Path)
				switch {
				case r.URL.Path == "/main/metaplugin/version.meta.json":
					_, _ = w.Write([]byte(`{"current_version": "0.2.57", "next_version": "0.2.58"}`))
				case tc.published:
					_, _ = w.Write([]byte(`{}`))
				default:
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			t.Cleanup(server.Close)
			t.Setenv("DATABRICKS_SKILLS_BASE_URL", server.URL)

			ref, err := skills.FetchLatestSkillsReleaseRef(t.Context())
			// The version file the skills release workflow writes, read from
			// the host that serves the skill files rather than the
			// rate-limited GitHub API, then the release's manifest.
			assert.Equal(t, []string{"/main/metaplugin/version.meta.json", "/v0.2.57/manifest.json"}, paths)
			if tc.published {
				require.NoError(t, err)
				assert.Equal(t, "v0.2.57", ref)
				return
			}
			ferr, ok := errors.AsType[*FetchError](err)
			require.True(t, ok, "want *FetchError, got %T", err)
			assert.Equal(t, FetchStageRelease, ferr.Stage, "an untagged release is a failed lookup, so the fallback runs")
		})
	}
}

func TestFetchLatestSkillsReleaseRefRateLimited(t *testing.T) {
	tests := []struct {
		name        string
		header      map[string]string
		status      int
		rateLimited bool
	}{
		{name: "403 with no remaining requests", status: http.StatusForbidden, header: map[string]string{"X-RateLimit-Remaining": "0"}, rateLimited: true},
		{name: "403 secondary limit", status: http.StatusForbidden, header: map[string]string{"Retry-After": "60"}, rateLimited: true},
		{name: "429", status: http.StatusTooManyRequests, rateLimited: true},
		// A proxy or access policy denying the request is not a rate limit.
		{name: "plain 403", status: http.StatusForbidden, rateLimited: false},
		{name: "403 with requests left", status: http.StatusForbidden, header: map[string]string{"X-RateLimit-Remaining": "12"}, rateLimited: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				for k, v := range tc.header {
					w.Header().Set(k, v)
				}
				w.WriteHeader(tc.status)
			}))
			t.Cleanup(server.Close)
			t.Setenv("DATABRICKS_SKILLS_BASE_URL", server.URL)

			_, err := skills.FetchLatestSkillsReleaseRef(t.Context())
			ferr, ok := errors.AsType[*FetchError](err)
			require.True(t, ok, "want *FetchError, got %T", err)
			assert.Equal(t, FetchStageRelease, ferr.Stage)
			assert.Equal(t, tc.status, ferr.StatusCode)
			assert.Equal(t, tc.rateLimited, ferr.RateLimited)
		})
	}
}

func TestFetchLatestSkillsReleaseRefUnusableResponse(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		{name: "HTML page", body: "<html>login</html>"},
		{name: "empty body", body: ""},
		{name: "empty current_version", body: `{"current_version": ""}`},
		{name: "invalid version", body: `{"current_version": "not-a-version"}`},
		// Tracking latest must never install a prerelease.
		{name: "prerelease", body: `{"current_version": "0.3.0-rc.1"}`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(tc.body))
			}))
			t.Cleanup(server.Close)
			t.Setenv("DATABRICKS_SKILLS_BASE_URL", server.URL)

			_, err := skills.FetchLatestSkillsReleaseRef(t.Context())
			ferr, ok := errors.AsType[*FetchError](err)
			require.True(t, ok, "want *FetchError, got %T", err)
			assert.Equal(t, FetchStageRelease, ferr.Stage)
			assert.Equal(t, http.StatusOK, ferr.StatusCode)
		})
	}
}

func TestFetchErrorsCarryStage(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(server.Close)
	t.Setenv("DATABRICKS_SKILLS_BASE_URL", server.URL)

	_, err := (&GitHubManifestSource{}).FetchManifest(t.Context(), "v1")
	ferr, ok := errors.AsType[*FetchError](err)
	require.True(t, ok, "want *FetchError, got %T", err)
	assert.Equal(t, FetchStageManifest, ferr.Stage)
	assert.Equal(t, http.StatusServiceUnavailable, ferr.StatusCode)
	assert.False(t, ferr.RateLimited)

	_, err = fetchSkillFile(t.Context(), "v1", "skills", "s", "SKILL.md")
	ferr, ok = errors.AsType[*FetchError](err)
	require.True(t, ok, "want *FetchError, got %T", err)
	assert.Equal(t, FetchStageFile, ferr.Stage)
}

func TestFetchSkillFileEscapesFileName(t *testing.T) {
	var gotPath, gotEscapedPath string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotEscapedPath = r.URL.EscapedPath()
		_, _ = w.Write([]byte("skill content"))
	}))
	t.Cleanup(server.Close)
	t.Setenv("DATABRICKS_SKILLS_BASE_URL", server.URL)

	data, err := fetchSkillFile(t.Context(), "v1.0.0", "", "databricks-sql", "references/a#b%20c.md")
	require.NoError(t, err)
	assert.Equal(t, "skill content", string(data))
	assert.Equal(t, "/v1.0.0/"+stableSkillsRepoPath+"/databricks-sql/references/a#b%20c.md", gotPath)
	assert.Equal(t, "/v1.0.0/"+stableSkillsRepoPath+"/databricks-sql/references/a%23b%2520c.md", gotEscapedPath)
}

func TestFetchSkillFileEscapesSkillName(t *testing.T) {
	var gotPath, gotEscapedPath string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotEscapedPath = r.URL.EscapedPath()
		_, _ = w.Write([]byte("skill content"))
	}))
	t.Cleanup(server.Close)
	t.Setenv("DATABRICKS_SKILLS_BASE_URL", server.URL)

	data, err := fetchSkillFile(t.Context(), "v1.0.0", "", "c#-tools", "SKILL.md")
	require.NoError(t, err)
	assert.Equal(t, "skill content", string(data))
	assert.Equal(t, "/v1.0.0/"+stableSkillsRepoPath+"/c#-tools/SKILL.md", gotPath)
	assert.Equal(t, "/v1.0.0/"+stableSkillsRepoPath+"/c%23-tools/SKILL.md", gotEscapedPath)
}

// A release whose every skill is filtered out installs nothing and says so, so
// the command can fail instead of reporting a successful install.
func TestInstallSkillsForAgentsWithNoSkillToInstall(t *testing.T) {
	tmp := setupTestHome(t)
	ctx := cmdio.MockDiscard(t.Context())
	setupFetchMock(t)
	t.Setenv("DATABRICKS_SKILLS_REF", "v0.1.0")
	src := &mockManifestSource{manifest: &Manifest{
		Version:   "1",
		UpdatedAt: "2024-01-01",
		Skills: map[string]SkillMeta{
			"databricks-preview": {Version: "0.1.0", Files: []string{"SKILL.md"}, RepoDir: experimentalRepoPath},
		},
	}}

	err := InstallSkillsForAgents(ctx, src, []*agents.Agent{testAgent(tmp)}, InstallOptions{})
	require.ErrorIs(t, err, ErrNoSkillsResolved)
	globalDir, err := GlobalSkillsDir(ctx)
	require.NoError(t, err)
	state, err := LoadState(globalDir)
	require.NoError(t, err)
	assert.Nil(t, state, "nothing was installed, so no state is written")
}

// apps init installs skills as an optional step, so a release with no skill
// this CLI can install is nothing to do for it, not a failure.
func TestInstallAfterAppsInitYesWithNoSkillToInstall(t *testing.T) {
	tmp := setupTestHome(t)
	clearAgentDirOverrides(t)
	require.NoError(t, os.MkdirAll(filepath.Join(tmp, ".claude"), 0o755))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/test-ref/manifest.json" {
			http.NotFound(w, r)
			return
		}
		_, _ = io.WriteString(w, `{"version": "2", "skills": {"databricks-preview": {"version": "1.0.0", "files": ["SKILL.md"], "repo_dir": "experimental"}}}`)
	}))
	t.Cleanup(srv.Close)
	t.Setenv("DATABRICKS_SKILLS_REF", "test-ref")
	t.Setenv("DATABRICKS_SKILLS_BASE_URL", srv.URL)

	ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())
	require.NoError(t, InstallAfterAppsInitYes(ctx))
	assert.Contains(t, stderr.String(), NoSkillsResolvedMessage)
}

// apps init prints each agent that did not get the skills with a step to fix
// it, after the summary of the agents that got them, instead of a warning that
// names neither.
func TestInstallAfterAppsInitYesReportsAgentThatGotNoSkills(t *testing.T) {
	tmp := setupTestHome(t)
	clearAgentDirOverrides(t)
	require.NoError(t, os.MkdirAll(filepath.Join(tmp, ".claude"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(tmp, ".cursor"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(tmp, ".cursor", "skills"), nil, 0o644))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/test-ref/manifest.json" {
			http.NotFound(w, r)
			return
		}
		_, _ = io.WriteString(w, `{"version": "2", "skills": {"databricks-sql": {"version": "1.0.0", "files": ["SKILL.md"], "repo_dir": "skills"}}}`)
	}))
	t.Cleanup(srv.Close)
	t.Setenv("DATABRICKS_SKILLS_REF", "test-ref")
	t.Setenv("DATABRICKS_SKILLS_BASE_URL", srv.URL)
	setupFetchMock(t)

	ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())
	require.NoError(t, InstallAfterAppsInitYes(ctx))

	assert.FileExists(t, filepath.Join(tmp, ".claude", "skills", "databricks-sql", "SKILL.md"))
	out := stderr.String()
	assert.Contains(t, out, "Installed 1 skill in ")
	assert.Contains(t, out, "Skipped Cursor: could not install 1 skill: ")
	// The step is the one `databricks aitools install` prints (not the old
	// generic "Fix the error above"), and it re-runs the install for that agent.
	assert.NotContains(t, out, "Fix the error above")
	assert.Contains(t, out, "install --scope=global --agents=cursor --skills-only")
	assert.Less(t, strings.Index(out, "Installed 1 skill in "), strings.Index(out, "Skipped Cursor: "))
}

// An agent that already has the databricks plugin keeps it and gets no skill
// files next to it, which would show every skill twice; the other agents get
// the skills, and the user is not told to remove the working plugin.
func TestInstallAfterAppsInitYesSkipsAnAgentWithThePlugin(t *testing.T) {
	tmp := setupTestHome(t)
	clearAgentDirOverrides(t)
	fakeBinsOnPath(t)
	require.NoError(t, os.MkdirAll(filepath.Join(tmp, ".cursor"), 0o755))
	writeClaudeManifestRecord(t, tmp, "user", "")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/test-ref/manifest.json" {
			http.NotFound(w, r)
			return
		}
		_, _ = io.WriteString(w, `{"version": "2", "skills": {"databricks-sql": {"version": "1.0.0", "files": ["SKILL.md"], "repo_dir": "skills"}}}`)
	}))
	t.Cleanup(srv.Close)
	t.Setenv("DATABRICKS_SKILLS_REF", "test-ref")
	t.Setenv("DATABRICKS_SKILLS_BASE_URL", srv.URL)
	setupFetchMock(t)

	ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())
	require.NoError(t, InstallAfterAppsInitYes(ctx))

	assert.NoDirExists(t, filepath.Join(tmp, ".claude", "skills"))
	assert.FileExists(t, filepath.Join(tmp, ".cursor", "skills", "databricks-sql", "SKILL.md"))
	out := stderr.String()
	assert.Contains(t, out, "Installing Databricks skills for Cursor...")
	assert.Contains(t, out, "Skipped Claude Code: already has the databricks plugin; skill files next to it would show every skill twice")
	assert.NotContains(t, out, "remove the plugin first")
}

// A stale plugin record (removed via the agent's own CLI) is dropped when
// apps init installs skill files for that agent.
func TestInstallAfterAppsInitYesDropsStalePluginRecord(t *testing.T) {
	tmp := setupTestHome(t)
	clearAgentDirOverrides(t)
	fakeBinsOnPath(t)
	require.NoError(t, RecordPluginInstalls(t.Context(), ScopeGlobal, map[string]PluginRecord{
		agents.NameClaudeCode: {Marketplace: "claude-plugins-official", Plugin: "databricks"},
	}, "test-ref"))
	require.NoError(t, os.MkdirAll(filepath.Join(tmp, ".claude", "plugins"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(tmp, ".claude", "plugins", "installed_plugins.json"), []byte(`{"plugins":{}}`), 0o600))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/test-ref/manifest.json" {
			http.NotFound(w, r)
			return
		}
		_, _ = io.WriteString(w, `{"version": "2", "skills": {"databricks-sql": {"version": "1.0.0", "files": ["SKILL.md"], "repo_dir": "skills"}}}`)
	}))
	t.Cleanup(srv.Close)
	t.Setenv("DATABRICKS_SKILLS_REF", "test-ref")
	t.Setenv("DATABRICKS_SKILLS_BASE_URL", srv.URL)
	setupFetchMock(t)

	ctx, _ := cmdio.NewTestContextWithStderr(t.Context())
	require.NoError(t, InstallAfterAppsInitYes(ctx))

	assert.FileExists(t, filepath.Join(tmp, ".claude", "skills", "databricks-sql", "SKILL.md"))
	dir, err := GlobalSkillsDir(ctx)
	require.NoError(t, err)
	state, err := LoadState(dir)
	require.NoError(t, err)
	assert.NotContains(t, state.Plugins, agents.NameClaudeCode)
}

// A top-level failure (such as manifest fetch) returns the recovery step.
func TestInstallAfterAppsInitYesTopLevelFailureIncludesRecoveryStep(t *testing.T) {
	tmp := setupTestHome(t)
	clearAgentDirOverrides(t)
	require.NoError(t, os.MkdirAll(filepath.Join(tmp, ".cursor"), 0o755))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)
	t.Setenv("DATABRICKS_SKILLS_REF", "test-ref")
	t.Setenv("DATABRICKS_SKILLS_BASE_URL", srv.URL)

	ctx, _ := cmdio.NewTestContextWithStderr(t.Context())
	err := InstallAfterAppsInitYes(ctx)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "install --scope=global --skills-only")
}

// The skills install of apps init fails at once while another process holds
// the run lock, naming the command that installs the skills alone.
func TestInstallAfterAppsInitYesFailsWhileTheRunLockIsHeld(t *testing.T) {
	ctx := env.WithUserHomeDir(t.Context(), t.TempDir())
	unlock, ok := consent.TryLock(ctx)
	require.True(t, ok)
	t.Cleanup(unlock)

	err := InstallAfterAppsInitYes(ctx)
	assert.EqualError(t, err, "another Databricks AI tools installation or update is already running; to install the skills when it finishes, run: databricks aitools install --scope=global --skills-only")
}

// The install stores the consent that the "yes" gives, and records itself in
// the execution of apps init, so the auto-updater does nothing after the
// command; the next command runs it.
func TestInstallAfterAppsInitYesRecordsTheInstall(t *testing.T) {
	testutil.SetAgentEnv(t)
	tmp := setupTestHome(t)
	clearAgentDirOverrides(t)
	require.NoError(t, os.MkdirAll(filepath.Join(tmp, ".cursor"), 0o755))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/test-ref/manifest.json" {
			http.NotFound(w, r)
			return
		}
		_, _ = io.WriteString(w, `{"version": "2", "skills": {"databricks-sql": {"version": "1.0.0", "files": ["SKILL.md"], "repo_dir": "skills"}}}`)
	}))
	t.Cleanup(srv.Close)
	t.Setenv("DATABRICKS_SKILLS_REF", "test-ref")
	t.Setenv("DATABRICKS_SKILLS_BASE_URL", srv.URL)
	setupFetchMock(t)
	ctx := env.Set(t.Context(), "DATABRICKS_AITOOLS_AUTO_INSTALL_CLI_VERSION", "1.30.0")
	ctx = dbr.MockRuntime(ctx, dbr.Environment{})
	ctx = telemetry.WithNewLogger(cmdio.MockDiscard(ctx))
	execution := WithInstallRecord(ctx)

	require.NoError(t, InstallAfterAppsInitYes(execution))
	require.FileExists(t, filepath.Join(tmp, ".cursor", "skills", "databricks-sql", "SKILL.md"))
	state, err := consent.Load(ctx)
	require.NoError(t, err)
	assert.Equal(t, consent.Given, state.Consent())
	assert.Equal(t, []protos.AitoolsConsentEvent{{
		Occasion: protos.AitoolsConsentOccasionAppsInitQuestion,
		Answer:   protos.AitoolsConsentAnswerConsented,
		Previous: protos.AitoolsStoredConsentUnknown,
	}}, consentEventsOf(ctx))

	lookups := 0
	u := AutoUpdater{GateOn: func(context.Context, string) (bool, error) {
		lookups++
		return false, nil
	}}
	assert.NoError(t, u.Run(execution))
	assert.Equal(t, 0, lookups, "the run after apps init looked the gate up")
	assert.NoError(t, u.Run(WithInstallRecord(ctx)))
	assert.Equal(t, 1, lookups, "the run after the next command did not look the gate up")
}

// TestLegacyTargetedInstallBlockedWithMCPOnlyState checks that MCP records in the state file do not
// count as tracked skills, so skills on disk without a skills record still block a targeted install.
func TestLegacyTargetedInstallBlockedWithMCPOnlyState(t *testing.T) {
	tmp := setupTestHome(t)
	ctx := cmdio.MockDiscard(t.Context())
	setupFetchMock(t)
	t.Setenv("DATABRICKS_SKILLS_REF", testSkillsRef)

	globalDir := filepath.Join(tmp, ".databricks", "aitools", "skills")
	require.NoError(t, os.MkdirAll(filepath.Join(globalDir, "databricks-sql"), 0o755))
	require.NoError(t, SaveMCPState(globalDir, &MCPState{Servers: []MCPEntry{{Name: "github-logfood"}}}))

	src := &mockManifestSource{manifest: testManifest()}
	err := InstallSkillsForAgents(ctx, src, []*agents.Agent{testAgent(tmp)}, InstallOptions{
		SpecificSkills: []string{"databricks-sql"},
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "legacy install detected")
}

// TestInstallSpecificSkillWithEmptyStateFile checks that an empty state file, as an update that pruned
// every skill leaves, does not count as a legacy install, so a targeted install still runs.
func TestInstallSpecificSkillWithEmptyStateFile(t *testing.T) {
	tmp := setupTestHome(t)
	ctx := cmdio.MockDiscard(t.Context())
	setupFetchMock(t)
	t.Setenv("DATABRICKS_SKILLS_REF", testSkillsRef)
	globalDir := filepath.Join(tmp, ".databricks", "aitools", "skills")
	require.NoError(t, os.MkdirAll(filepath.Join(globalDir, "databricks-old"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(globalDir, ".state.json"), []byte(`{"schema_version": 2, "skills": {}}`+"\n"), 0o600))

	err := InstallSkillsForAgents(ctx, &mockManifestSource{manifest: testManifest()}, []*agents.Agent{testAgent(tmp)}, InstallOptions{
		SpecificSkills: []string{"databricks-sql"},
	})
	require.NoError(t, err)
}

// A scope with only plugins has no skills release, so its plugin records name
// the installed release that a compatibility pin is compared with. A scope with
// skills ignores them.
func TestResolveInstalledReleaseCountsPluginRecords(t *testing.T) {
	setupTestHome(t)
	t.Setenv("DATABRICKS_SKILLS_REF", "")
	withCachedCompat(t, "0.2.0")
	ctx := t.Context()

	rel, err := ResolveInstalledRelease(ctx, ScopeGlobal)
	require.NoError(t, err)
	assert.Equal(t, "v0.2.0", rel.Ref, "with nothing installed the pin applies")

	dir, err := GlobalSkillsDir(ctx)
	require.NoError(t, err)
	require.NoError(t, SaveState(dir, &InstallState{
		SchemaVersion: 2,
		Plugins:       map[string]PluginRecord{agents.NameCodex: {Plugin: "databricks", Version: "0.9.0"}},
	}))
	rel, err = ResolveInstalledRelease(ctx, ScopeGlobal)
	require.NoError(t, err)
	assert.Equal(t, "v0.9.0", rel.Ref)

	// A scope with skills is compared by its skills release alone, as update
	// compares it. An older CLI's update labeled the plugins of every scope
	// with the newest release of both, so the record can be newer.
	require.NoError(t, SaveState(dir, &InstallState{
		SchemaVersion: 2,
		Release:       "v0.5.0",
		Skills:        map[string]string{"databricks": "1.0.0"},
		Plugins:       map[string]PluginRecord{agents.NameCodex: {Plugin: "databricks", Version: "0.9.0"}},
	}))
	rel, err = ResolveInstalledRelease(ctx, ScopeGlobal)
	require.NoError(t, err)
	assert.Equal(t, "v0.5.0", rel.Ref)
}

// A recorded release that is not a full semver, such as "v1.2", still counts
// for the downgrade check: its display form does not decide how it is parsed.
func TestInstalledSkillsReleaseParsesShortRecordedRelease(t *testing.T) {
	state := &InstallState{Release: "v1.2", Skills: map[string]string{"alpha": "1"}}
	ref, allowFallback := installedSkillsRelease(state)
	assert.Equal(t, "v1.2.0", ref)
	assert.True(t, allowFallback)
}
