package fileset

import (
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/databricks/cli/libs/vfs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func collectRelativePaths(files []File) []string {
	var relativePaths []string
	for _, f := range files {
		relativePaths = append(relativePaths, f.Relative)
	}
	return relativePaths
}

func TestGlobFileset(t *testing.T) {
	root := vfs.MustNew("./")
	entries, err := root.ReadDir(".")
	require.NoError(t, err)

	// Remove testdata folder from entries
	entries = slices.DeleteFunc(entries, func(de fs.DirEntry) bool {
		return de.Name() == "testdata"
	})

	g, err := NewGlobSet(root, []string{
		"./*.go",
	})
	require.NoError(t, err)

	files, err := g.Files()
	require.NoError(t, err)

	require.Len(t, entries, len(files))
	for _, f := range files {
		exists := slices.ContainsFunc(entries, func(de fs.DirEntry) bool {
			return de.Name() == path.Base(f.Relative)
		})
		require.True(t, exists)
	}

	g, err = NewGlobSet(root, []string{
		"./*.js",
	})
	require.NoError(t, err)

	files, err = g.Files()
	require.NoError(t, err)
	require.Empty(t, files)
}

func TestGlobFilesetWithRelativeRoot(t *testing.T) {
	root := vfs.MustNew("../set")
	entries, err := root.ReadDir(".")
	require.NoError(t, err)

	g, err := NewGlobSet(root, []string{
		"./*.go",
	})
	require.NoError(t, err)

	files, err := g.Files()
	require.NoError(t, err)
	require.Len(t, entries, len(files))
}

func TestGlobFilesetRecursively(t *testing.T) {
	root := vfs.MustNew("../git")
	var entries []string
	err := fs.WalkDir(root, "testdata", func(path string, d fs.DirEntry, err error) error {
		if !d.IsDir() {
			entries = append(entries, path)
		}
		return nil
	})
	require.NoError(t, err)

	g, err := NewGlobSet(root, []string{
		"testdata/*",
	})
	require.NoError(t, err)

	files, err := g.Files()
	require.NoError(t, err)
	require.ElementsMatch(t, entries, collectRelativePaths(files))
}

func TestGlobFilesetDir(t *testing.T) {
	root := vfs.MustNew("../git")
	var entries []string
	err := fs.WalkDir(root, "testdata/a", func(path string, d fs.DirEntry, err error) error {
		if !d.IsDir() {
			entries = append(entries, path)
		}
		return nil
	})
	require.NoError(t, err)

	g, err := NewGlobSet(root, []string{
		"testdata/a",
	})
	require.NoError(t, err)

	files, err := g.Files()
	require.NoError(t, err)
	require.ElementsMatch(t, entries, collectRelativePaths(files))
}

func TestGlobFilesetDoubleQuotesWithFilePatterns(t *testing.T) {
	root := vfs.MustNew("../git")
	var entries []string
	err := fs.WalkDir(root, "testdata", func(path string, d fs.DirEntry, err error) error {
		if strings.HasSuffix(path, ".txt") {
			entries = append(entries, path)
		}
		return nil
	})
	require.NoError(t, err)

	g, err := NewGlobSet(root, []string{
		"testdata/**/*.txt",
	})
	require.NoError(t, err)

	files, err := g.Files()
	require.NoError(t, err)
	require.ElementsMatch(t, entries, collectRelativePaths(files))
}

func TestGlobFilesetUnreadableDir(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("chmod does not restrict reads on Windows")
	}
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "a.txt"), nil, 0o644))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, ".databricks", "bundle", "dev"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".databricks", "bundle", "dev", "s.json"), nil, 0o644))
	require.NoError(t, os.Mkdir(filepath.Join(dir, "locked"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "locked", "b.txt"), nil, 0o644))
	require.NoError(t, os.Chmod(filepath.Join(dir, "locked"), 0o000))
	t.Cleanup(func() { _ = os.Chmod(filepath.Join(dir, "locked"), 0o755) })
	if _, err := os.ReadDir(filepath.Join(dir, "locked")); err == nil {
		t.Skip("running with permission to read any directory")
	}
	root := vfs.MustNew(dir)

	// Patterns anchored outside the unreadable directory cannot select a file in it.
	for _, patterns := range [][]string{{"/a.txt"}, {".databricks/bundle/dev/*.*"}, {"/a.txt", "other/*.txt"}, {"/a.txt "}, {"/a.txt", "!/locked/b.txt"}} {
		g, err := NewGlobSet(root, patterns)
		require.NoError(t, err)
		files, err := g.Files()
		assert.NoError(t, err, patterns)
		assert.Len(t, files, 1, patterns)
	}

	// Patterns that can select a file in it still fail the listing.
	for _, patterns := range [][]string{{"*.txt"}, {"b.txt"}, {"locked/*.txt"}, {"/a.txt", "**/*.txt"}, {"/lock*"}, {"/locked "}, {"/"}, {"/locked/ "}, {"/l+cked/b.txt"}, {"/a|locked/b.txt"}} {
		g, err := NewGlobSet(root, patterns)
		require.NoError(t, err)
		_, err = g.Files()
		assert.ErrorIs(t, err, fs.ErrPermission, patterns)
	}

	// A plain fileset still reports the directory it cannot read.
	_, err := New(root).Files()
	assert.ErrorIs(t, err, fs.ErrPermission)
}

func TestGlobMatcher(t *testing.T) {
	m := NewGlobMatcher([]string{"*.go", "./dist/", "/top.txt"})
	for _, p := range []string{"a.go", "x/y/a.go", "dist/a.whl", "top.txt"} {
		assert.True(t, m.Matches(p), p)
	}
	for _, p := range []string{"a.py", "x/top.txt", "distx/a.whl"} {
		assert.False(t, m.Matches(p), p)
	}
	assert.False(t, NewGlobMatcher(nil).Matches("a.go"))

	// Matching agrees with the files a glob set lists.
	root := vfs.MustNew("./testdata")
	patterns := []string{"*.txt", "dir1/"}
	g, err := NewGlobSet(root, patterns)
	require.NoError(t, err)
	files, err := g.Files()
	require.NoError(t, err)
	require.NotEmpty(t, files)
	m = NewGlobMatcher(patterns)
	for _, f := range files {
		assert.True(t, m.Matches(f.Relative), f.Relative)
	}
}

// A negation that names the root or leaves it selects and unselects nothing inside it.
// path.Clean used to cancel the "!" with the first "..", which made "!../../a" the
// positive "a". It also clamps a ".." at a leading "/", which would make "!/../../*"
// the "!/*" that unselects every path.
func TestGlobNegationOutsideRoot(t *testing.T) {
	root := vfs.MustNew("./testdata")
	for _, negation := range []string{"!../a", "!../../a", "!./../a", "!./../../a", "!../../*", "!/", "!/.", "!./", "!/../*", "!/../../*", "!/../../dir1/a"} {
		patterns := []string{"dir1/*", negation}

		// As sync.include: only the files that "dir1/*" selects are listed.
		g, err := NewGlobSet(root, patterns)
		require.NoError(t, err)
		files, err := g.Files()
		require.NoError(t, err)
		assert.ElementsMatch(t, []string{"dir1/a", "dir1/b"}, collectRelativePaths(files), negation)

		// As sync.exclude: the matcher matches the same paths.
		m := NewGlobMatcher(patterns)
		for _, p := range []string{"dir1/a", "dir1/b"} {
			assert.True(t, m.Matches(p), "%s: %s", negation, p)
		}
		for _, p := range []string{"a", "dir2/a", "x/y/a"} {
			assert.False(t, m.Matches(p), "%s: %s", negation, p)
		}
	}
}

// A negation that starts with "./" is rooted like one that starts with "/". path.Clean
// would turn "!./config.yaml" into "!config.yaml", which unselects it at any depth.
func TestGlobNegationRooted(t *testing.T) {
	for _, negation := range []string{"!./config.yaml", "!/config.yaml"} {
		m := NewGlobMatcher([]string{"*", negation})
		assert.False(t, m.Matches("config.yaml"), negation)
		assert.True(t, m.Matches("sub/config.yaml"), negation)
	}

	m := NewGlobMatcher([]string{"*", "!config.yaml"})
	assert.False(t, m.Matches("config.yaml"))
	assert.False(t, m.Matches("sub/config.yaml"))
}

// patternCanMatchUnder mirrors how go-gitignore anchors and compiles patterns. Check that
// the patterns it rules out really match nothing under the directory, so a change in
// go-gitignore fails here instead of silently dropping files.
func TestPatternCanMatchUnderAgreesWithGitignore(t *testing.T) {
	paths := []string{"locked/b.txt", "locked/x/b.txt", "locked/dist/a.whl", "locked/a.txt", "locked/.databricks/bundle/dev/s.json", "locked/other/c.txt"}
	for _, pattern := range []string{"/a.txt", "/a.txt ", "/my project/.databricks/bundle/dev/*.*", "other/*.txt", "dist/*.whl", ".databricks/bundle/dev/*.*", "/dist/", "/x/y/*.txt", "!/locked/b.txt", "/a-b_c.txt", "/l?cked/b.txt", "# locked", "#locked/b.txt", "/src/**/*.py", "src/**/*.py", "/src/**", "/x/**/y/b.txt"} {
		assert.False(t, patternCanMatchUnder(pattern, "locked"), pattern)
		matcher := newIncluder([]string{pattern})
		for _, p := range paths {
			assert.True(t, matcher.ignore(p), "%s matches %s", pattern, p)
		}
	}
	// "/l/***" matches "locked/b.txt": go-gitignore joins "**" to the previous segment.
	assert.False(t, newIncluder([]string{"/l/***"}).ignore("locked/b.txt"))
	for _, pattern := range []string{"*.txt", "b.txt", "x/b.txt", "/locked", "locked/*.txt", "/lock*", "/", "**/*.txt", "/l+cked/b.txt", "/a|locked/b.txt", "/l/***", "/locked/**", "l/**.*", " #locked/*.txt", "/\uFFFDlocked/b.txt", "/**/b.txt", "**/*.txt", "/l**/b.txt"} {
		assert.True(t, patternCanMatchUnder(pattern, "locked"), pattern)
	}
}

func TestIncluderIgnoreDirectory(t *testing.T) {
	i := newIncluder([]string{".databricks/bundle/dev/*.*"})
	for dir, want := range map[string]bool{
		".":                        false,
		".databricks":              false,
		".databricks/bundle":       false,
		".databricks/bundle/dev":   false,
		".databricks/bundle/dev/x": false,
		".venv":                    true,
		"src":                      true,
		".databricks/other":        true,
	} {
		got, err := i.IgnoreDirectory(dir)
		require.NoError(t, err)
		assert.Equal(t, want, got, dir)
	}
}

// TestPatternCanMatchUnderExhaustive checks the skip rule against go-gitignore's matcher
// for every pattern built from up to four tokens: a pattern that rules a directory out
// must not match any path under it.
func TestPatternCanMatchUnderExhaustive(t *testing.T) {
	tokens := []string{"a", "b", "/a", "*", "*.", "**", "/", ".", "!", " #", "?", "+"}
	dirs := []string{"a", "b", "ab", "a/b", "b/a", "a.b", "#a", "a b", "a+b"}
	tails := []string{"a", "b", "a.b", "x.", "x./y", "a/b", "b/a/a"}

	patterns := []string{""}
	for range 4 {
		var next []string
		for _, p := range patterns {
			for _, tok := range tokens {
				next = append(next, p+tok)
			}
		}
		patterns = append(patterns, next...)
	}

	for _, pattern := range patterns {
		matcher := newIncluder([]string{pattern})
		for _, dir := range dirs {
			if matcher.canMatchUnder(dir) {
				continue
			}
			for _, tail := range tails {
				p := dir + "/" + tail
				if matcher.matches(p) {
					t.Errorf("pattern %q: directory %q is skipped, but the pattern matches %q", pattern, dir, p)
				}
			}
		}
	}
}
