package artifacts

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// tarEntries reads a gzipped tarball and returns entry name -> content.
func tarEntries(t *testing.T, b []byte) map[string]string {
	t.Helper()
	gzr, err := gzip.NewReader(bytes.NewReader(b))
	require.NoError(t, err)
	tr := tar.NewReader(gzr)
	out := map[string]string{}
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		require.NoError(t, err)
		body, err := io.ReadAll(tr)
		require.NoError(t, err)
		out[hdr.Name] = string(body)
	}
	return out
}

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "git %v: %s", args, out)
}

// TestTarballFromGitArchivesRef verifies git mode archives the committed tree with
// entries named relative to the artifact's path (here the repo root, so no prefix).
func TestTarballFromGitArchivesRef(t *testing.T) {
	repo := t.TempDir()
	runGit(t, repo, "init", "-q")
	runGit(t, repo, "config", "user.email", "t@example.com")
	runGit(t, repo, "config", "user.name", "t")
	// Keep line endings verbatim so the content check doesn't depend on the runner's
	// core.autocrlf (true by default on the Windows CI image).
	runGit(t, repo, "config", "core.autocrlf", "false")
	require.NoError(t, os.WriteFile(filepath.Join(repo, "train.py"), []byte("print('x')\n"), 0o644))
	runGit(t, repo, "add", "-A")
	runGit(t, repo, "commit", "-qm", "init")

	b := &bundle.Bundle{SyncRootPath: repo}
	a := &config.Artifact{Path: repo, Git: &config.ArtifactGit{Commit: "HEAD"}}

	var buf bytes.Buffer
	require.NoError(t, tarballFromGit(t.Context(), b, a, &buf))

	// path == repo root, so the entry is relative to it (no injected prefix).
	entries := tarEntries(t, buf.Bytes())
	require.Contains(t, entries, "train.py")
	assert.Equal(t, "print('x')", strings.TrimSpace(entries["train.py"]))
}

func TestTarballFromGitRequiresRef(t *testing.T) {
	b := &bundle.Bundle{SyncRootPath: t.TempDir()}
	a := &config.Artifact{Path: b.SyncRootPath, Git: &config.ArtifactGit{}}
	err := tarballFromGit(t.Context(), b, a, io.Discard)
	require.ErrorContains(t, err, "git.commit or git.branch")
}

// The tarball is content-addressed on upload, so the same tree must always compress to
// the same bytes. We now gzip with parallel pgzip; this guards that its output stays
// deterministic (pgzip only parallelizes across fixed-size blocks, so core count doesn't
// leak into the bytes) and that it decompresses cleanly.
func TestTarballFromGitIsReproducible(t *testing.T) {
	repo := t.TempDir()
	runGit(t, repo, "init", "-q")
	runGit(t, repo, "config", "user.email", "t@example.com")
	runGit(t, repo, "config", "user.name", "t")
	runGit(t, repo, "config", "core.autocrlf", "false")
	require.NoError(t, os.WriteFile(filepath.Join(repo, "train.py"), []byte("print('x')\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(repo, "big.txt"), bytes.Repeat([]byte("compress me\n"), 200000), 0o644))
	runGit(t, repo, "add", "-A")
	runGit(t, repo, "commit", "-qm", "init")

	b := &bundle.Bundle{SyncRootPath: repo}
	a := &config.Artifact{Path: repo, Git: &config.ArtifactGit{Commit: "HEAD"}}

	var buf1, buf2 bytes.Buffer
	require.NoError(t, tarballFromGit(t.Context(), b, a, &buf1))
	require.NoError(t, tarballFromGit(t.Context(), b, a, &buf2))

	assert.Equal(t, buf1.Bytes(), buf2.Bytes(), "identical tree must compress to identical bytes")
	// Round-trips through gzip and carries the packed file.
	assert.Equal(t, "print('x')", strings.TrimSpace(tarEntries(t, buf1.Bytes())["train.py"]))
}

// TestTarballFromGitSubdirIsReproducible covers a `path` below the repository root:
// entries are relative to `path` and carry the commit time, not the current time,
// so rebuilding the same commit gives the same bytes.
func TestTarballFromGitSubdirIsReproducible(t *testing.T) {
	repo := t.TempDir()
	runGit(t, repo, "init", "-q")
	runGit(t, repo, "config", "user.email", "t@example.com")
	runGit(t, repo, "config", "user.name", "t")
	runGit(t, repo, "config", "core.autocrlf", "false")
	src := filepath.Join(repo, "proj", "src")
	require.NoError(t, os.MkdirAll(src, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(src, "main.py"), []byte("print('x')\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(repo, "unrelated.py"), []byte("print('y')\n"), 0o644))
	runGit(t, repo, "add", "-A")
	commitTime := time.Unix(1700000000, 0)
	cmd := exec.Command("git", "commit", "-qm", "init")
	cmd.Dir = repo
	cmd.Env = append(os.Environ(), "GIT_COMMITTER_DATE=@1700000000 +0000", "GIT_AUTHOR_DATE=@1700000000 +0000")
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "git commit: %s", out)

	b := &bundle.Bundle{SyncRootPath: filepath.Join(repo, "proj")}
	a := &config.Artifact{Path: src, Git: &config.ArtifactGit{Commit: "HEAD"}}

	var buf bytes.Buffer
	require.NoError(t, tarballFromGit(t.Context(), b, a, &buf))

	gzr, err := gzip.NewReader(bytes.NewReader(buf.Bytes()))
	require.NoError(t, err)
	tr := tar.NewReader(gzr)
	var names []string
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		require.NoError(t, err)
		if hdr.Typeflag == tar.TypeXGlobalHeader {
			continue
		}
		names = append(names, hdr.Name)
		assert.True(t, commitTime.Equal(hdr.ModTime), "%s: mtime %v, want commit time %v", hdr.Name, hdr.ModTime, commitTime)
	}
	assert.Equal(t, []string{"main.py"}, names)
}

// TestTarballFromGitRejectsPathMissingFromRef: git archive run from a directory the
// ref doesn't contain succeeds with an empty archive, which must not be uploaded.
func TestTarballFromGitRejectsPathMissingFromRef(t *testing.T) {
	repo := t.TempDir()
	runGit(t, repo, "init", "-q")
	runGit(t, repo, "config", "user.email", "t@example.com")
	runGit(t, repo, "config", "user.name", "t")
	require.NoError(t, os.WriteFile(filepath.Join(repo, "README"), []byte("x\n"), 0o644))
	runGit(t, repo, "add", "-A")
	runGit(t, repo, "commit", "-qm", "init")
	src := filepath.Join(repo, "src")
	require.NoError(t, os.MkdirAll(src, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(src, "main.py"), []byte("print('x')\n"), 0o644))

	b := &bundle.Bundle{SyncRootPath: repo}
	a := &config.Artifact{Path: src, Git: &config.ArtifactGit{Commit: "HEAD"}}

	var buf bytes.Buffer
	err := tarballFromGit(t.Context(), b, a, &buf)
	assert.ErrorContains(t, err, "is not in the tree of HEAD")
}

// TestTarballFromGitReportsUnknownRef: a ref that doesn't resolve keeps git's own
// error rather than the "not in the tree" one meant for a missing path.
func TestTarballFromGitReportsUnknownRef(t *testing.T) {
	repo := t.TempDir()
	runGit(t, repo, "init", "-q")
	runGit(t, repo, "config", "user.email", "t@example.com")
	runGit(t, repo, "config", "user.name", "t")
	require.NoError(t, os.WriteFile(filepath.Join(repo, "README"), []byte("x\n"), 0o644))
	runGit(t, repo, "add", "-A")
	runGit(t, repo, "commit", "-qm", "init")

	b := &bundle.Bundle{SyncRootPath: repo}
	a := &config.Artifact{Path: repo, Git: &config.ArtifactGit{Branch: "no-such-branch"}}

	var buf bytes.Buffer
	err := tarballFromGit(t.Context(), b, a, &buf)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "git archive no-such-branch")
	assert.NotContains(t, err.Error(), "is not in the tree")
}

// newTestTarballOutput creates root/dist/code.tgz (the output of an earlier build) and
// a temp file next to it, and returns the matcher for them.
func newTestTarballOutput(t *testing.T, root, out string) *tarballOutput {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "dist"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "src"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "dist", "code.tgz"), nil, 0o644))
	tmp, err := os.CreateTemp(filepath.Join(root, "dist"), "code.tgz.*.tmp")
	require.NoError(t, err)
	require.NoError(t, tmp.Close())
	return newTarballOutput(out)
}

func TestTarballOutputMatches(t *testing.T) {
	root := t.TempDir()
	o := newTestTarballOutput(t, root, filepath.Join(root, "dist", "code.tgz"))
	tmps, err := filepath.Glob(filepath.Join(root, "dist", "code.tgz.*.tmp"))
	require.NoError(t, err)
	require.Len(t, tmps, 1)
	for _, name := range []string{
		"dist/code.tgz.123.tmp",
		"dist/code.tgz.notes.tmp",
		"dist/code.tgz..tmp",
		"src/code.tgz",
		"src/code.tgz.123.tmp",
		"src/main.py",
	} {
		require.NoError(t, os.WriteFile(filepath.Join(root, filepath.FromSlash(name)), nil, 0o644))
	}

	tests := []struct {
		name string
		file string
		want bool
	}{
		{
			name: "output file",
			file: "dist/code.tgz",
			want: true,
		},
		{
			// Fails if os.CreateTemp stops naming temp files <base>.<digits>.tmp.
			name: "temp file named by os.CreateTemp",
			file: filepath.ToSlash(strings.TrimPrefix(tmps[0], root+string(filepath.Separator))),
			want: true,
		},
		{
			name: "temp file left by an interrupted build",
			file: "dist/code.tgz.123.tmp",
			want: true,
		},
		{
			name: "user file with a non-numeric middle",
			file: "dist/code.tgz.notes.tmp",
			want: false,
		},
		{
			name: "user file with an empty middle",
			file: "dist/code.tgz..tmp",
			want: false,
		},
		{
			name: "output name in another directory",
			file: "src/code.tgz",
			want: false,
		},
		{
			name: "temp file name in another directory",
			file: "src/code.tgz.123.tmp",
			want: false,
		},
		{
			name: "source file",
			file: "src/main.py",
			want: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := o.matches(filepath.Join(root, filepath.FromSlash(tt.file)))
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

// TestTarballOutputMatchesOtherCase checks that where the filesystem ignores case
// (default macOS and Windows) a `files` source spelled with different case than the
// files on disk is still recognized, and that where it doesn't, a user file whose name
// differs from the output only in case is still packed.
func TestTarballOutputMatchesOtherCase(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(root, "dist"), 0o755))
	if _, err := os.Stat(filepath.Join(root, "DIST")); err == nil {
		o := newTestTarballOutput(t, root, filepath.Join(root, "DIST", "CODE.TGZ"))
		require.NoError(t, os.WriteFile(filepath.Join(root, "dist", "code.tgz.123.tmp"), nil, 0o644))
		for _, name := range []string{"code.tgz", "code.tgz.123.tmp"} {
			got, err := o.matches(filepath.Join(root, "dist", name))
			require.NoError(t, err)
			assert.True(t, got, name)
		}
		return
	}
	o := newTestTarballOutput(t, root, filepath.Join(root, "dist", "code.tgz"))
	for _, name := range []string{"CODE.TGZ", "CODE.TGZ.42.tmp"} {
		file := filepath.Join(root, "dist", name)
		require.NoError(t, os.WriteFile(file, nil, 0o644))
		got, err := o.matches(file)
		require.NoError(t, err)
		assert.False(t, got, name)
	}
}
