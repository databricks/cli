package selection_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/databricks/cli/acceptance/internal/selection"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseCommitMessage(t *testing.T) {
	msg := "empty commit to run tests\n" +
		"\n" +
		"aws: TestAccept/bundle/resources/jobs\n" +
		"cloud: TestAccept/bundle/resources/pipelines   \n" +
		"  gcp:TestAccept/a TestAccept/b\t\n" +
		"azure:   TestAccept/c/DMS=true\r\n" +
		"dbr: TestAccept/unknown/prefix\n" +
		"AWS: TestAccept/uppercase/prefix\n" +
		"see aws: TestAccept/not/at/line/start\n" +
		"aws: fix flaky TestAccept retries\n" +
		"  gcp: `TestAccept/backticks`  \n" +
		"Co-authored-by: Someone <someone@example.com>\n" +
		"aws:\n"

	names, rejected := selection.ParseCommitMessage(msg)
	assert.Equal(t, []selection.CommitName{
		{Cloud: "aws", Name: "TestAccept/bundle/resources/jobs"},
		{Cloud: "cloud", Name: "TestAccept/bundle/resources/pipelines"},
		{Cloud: "gcp", Name: "TestAccept/a"},
		{Cloud: "gcp", Name: "TestAccept/b"},
		{Cloud: "azure", Name: "TestAccept/c/DMS=true"},
	}, names)
	// Lines with a cloud prefix that are not read as names are reported, trimmed.
	assert.Equal(t, []string{
		"aws: fix flaky TestAccept retries",
		"gcp: `TestAccept/backticks`",
	}, rejected)
}

func TestParseCommitMessageNoMatches(t *testing.T) {
	for _, msg := range []string{
		"",
		"Fix a bug\n\nThe aws: prefix is mentioned mid-line only.\n",
		"dbr: TestAccept/x\naws:\n",
	} {
		names, rejected := selection.ParseCommitMessage(msg)
		assert.Empty(t, names, msg)
		assert.Empty(t, rejected, msg)
	}

	names, rejected := selection.ParseCommitMessage("cloud: make TestAccept faster\n")
	assert.Empty(t, names)
	assert.Equal(t, []string{"cloud: make TestAccept faster"}, rejected)
}

func TestNamesForCloud(t *testing.T) {
	names := []selection.CommitName{
		{Cloud: "aws", Name: "TestAccept/a"},
		{Cloud: "cloud", Name: "TestAccept/b"},
		{Cloud: "gcp", Name: "TestAccept/c"},
		{Cloud: "azure", Name: "TestAccept/d"},
		{Cloud: "gcp", Name: "TestAccept/b"},
	}
	assert.Equal(t, []string{"TestAccept/a", "TestAccept/b"}, selection.NamesForCloud(names, "aws"))
	assert.Equal(t, []string{"TestAccept/b", "TestAccept/c"}, selection.NamesForCloud(names, "gcp"))
	assert.Equal(t, []string{"TestAccept/b", "TestAccept/d"}, selection.NamesForCloud(names, "azure"))
	// A local run selects the tests named for any cloud.
	assert.Equal(t, []string{"TestAccept/a", "TestAccept/b", "TestAccept/c", "TestAccept/d"}, selection.NamesForCloud(names, ""))
	assert.Empty(t, selection.NamesForCloud(nil, "aws"))
}

func TestResolveNames(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "cmd", "version"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "cmd", "version", "out.test.toml"), []byte("EnvMatrix.DMS = [\"\", \"true\"]\nEnvMatrix.X = [\"1\", \"2\"]\n"), 0o600))

	testDirs := map[string]bool{
		"bundle/resources/jobs":            true,
		"bundle/resources/jobs/update":     true,
		"bundle/resources/jobsx":           true,
		"bundle/resources/pipelines/basic": true,
		"cmd/version":                      true,
	}

	named, unmatched := selection.ResolveNames(root, []string{
		// A dir and everything under it, but not a sibling that shares the prefix.
		"TestAccept/bundle/resources/jobs",
		// A path that is not itself a test dir selects the dirs under it.
		"TestAccept/bundle/resources/pipelines/",
		// A variant of a dir.
		"TestAccept/cmd/version/DMS=true/X=1",
		"TestAccept/cmd/version/DMS=",
		"TestAccept/bundle/nothing",
		"TestAccept/cmd/version/notavariant",
		// A misspelled key or value matches no variant.
		"TestAccept/cmd/version/DSM=true",
		"TestAccept/cmd/version/DMS=ture",
		// A dir without a matrix has no variants to name.
		"TestAccept/bundle/resources/jobsx/DMS=true",
		"TestAcceptance/cmd/version",
		"TestFoo",
	}, testDirs)

	assert.Equal(t, selection.Named{
		// selection.Named by its own name, so exact; the dir under it only by a prefix.
		"bundle/resources/jobs":            {Filters: [][]string{nil}, Exact: true},
		"bundle/resources/jobs/update":     {Filters: [][]string{nil}},
		"bundle/resources/pipelines/basic": {Filters: [][]string{nil}},
		"cmd/version":                      {Filters: [][]string{{"DMS=true", "X=1"}, {"DMS="}}, Exact: true},
	}, named)
	assert.Equal(t, []string{
		"TestAccept/bundle/nothing",
		"TestAccept/cmd/version/notavariant",
		"TestAccept/cmd/version/DSM=true",
		"TestAccept/cmd/version/DMS=ture",
		"TestAccept/bundle/resources/jobsx/DMS=true",
		"TestAcceptance/cmd/version",
		"TestFoo",
	}, unmatched)

	all, unmatched := selection.ResolveNames(root, []string{"TestAccept"}, testDirs)
	assert.Len(t, all, len(testDirs))
	assert.Empty(t, unmatched)
	for dir := range testDirs {
		assert.False(t, all.Exact(dir), dir)
	}

	// A prefix name and an exact name for the same dir: the exact one wins.
	both, _ := selection.ResolveNames(root, []string{"TestAccept/cmd", "TestAccept/cmd/version"}, testDirs)
	assert.True(t, both.Exact("cmd/version"))
}

// writeFiles writes files, by path relative to root, with their contents.
func writeFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for path, contents := range files {
		path = filepath.Join(root, filepath.FromSlash(path))
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(contents), 0o600))
	}
}

func TestResolveNamesInvariant(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"bundle/invariant/test.toml":          "EnvMatrix.INPUT_CONFIG = [\"a.yml.tmpl\", \"b.yml.tmpl\"]\n",
		"bundle/invariant/no_drift/test.toml": "EnvMatrix.READPLAN = [\"\", \"1\"]\n",
		"bundle/invariant/migrate/test.toml":  "EnvMatrix.DMS = [\"\"]\n",
	})
	testDirs := map[string]bool{"bundle/invariant/no_drift": true, "bundle/invariant/migrate": true}

	named, unmatched := selection.ResolveNames(root, []string{
		"TestInvariant/no_drift/INPUT_CONFIG=a.yml.tmpl",
		"TestInvariant/migrate",
		// The name a suite had when TestAccept ran it.
		"TestAccept/bundle/invariant/migrate",
		"TestAccept/bundle/invariant/no_drift/INPUT_CONFIG=a.yml.tmpl",
		"TestInvariant/no_drift/INPUT_CONFIG=c.yml.tmpl",
		"TestInvariant/nope",
		"TestInvariantVariants",
	}, testDirs)
	assert.Equal(t, selection.Named{
		"bundle/invariant/no_drift": {Filters: [][]string{{"INPUT_CONFIG=a.yml.tmpl"}}, Exact: true},
		"bundle/invariant/migrate":  {Filters: [][]string{nil}, Exact: true},
	}, named)
	assert.Equal(t, []string{
		"TestAccept/bundle/invariant/migrate",
		"TestAccept/bundle/invariant/no_drift/INPUT_CONFIG=a.yml.tmpl",
		"TestInvariant/no_drift/INPUT_CONFIG=c.yml.tmpl",
		"TestInvariant/nope",
		"TestInvariantVariants",
	}, unmatched)

	// A bare TestInvariant selects every suite, like a bare TestAccept every test.
	all, unmatched := selection.ResolveNames(root, []string{"TestInvariant"}, testDirs)
	assert.Equal(t, selection.Named{
		"bundle/invariant/no_drift": {Filters: [][]string{nil}},
		"bundle/invariant/migrate":  {Filters: [][]string{nil}},
	}, all)
	assert.Empty(t, unmatched)

	// Among the dirs of both tests, a TestAccept name selects only TestAccept's, so a bare
	// TestAccept leaves the suites out, and a TestInvariant name only the suites.
	both := map[string]bool{"bundle/jobs": true, "bundle/invariant/no_drift": true}
	accept, unmatched := selection.ResolveNames(root, []string{"TestAccept", "TestAccept/bundle"}, both)
	assert.Equal(t, selection.Named{"bundle/jobs": {Filters: [][]string{nil, nil}}}, accept)
	assert.Empty(t, unmatched)
	suites, unmatched := selection.ResolveNames(root, []string{"TestInvariant"}, both)
	assert.Equal(t, selection.Named{"bundle/invariant/no_drift": {Filters: [][]string{nil}}}, suites)
	assert.Empty(t, unmatched)

	assert.Equal(t, "TestInvariant/no_drift", selection.TestName("bundle/invariant/no_drift"))
	assert.Equal(t, "TestAccept/bundle/resources/jobs", selection.TestName("bundle/resources/jobs"))
}

func TestRenamedInvariantName(t *testing.T) {
	for name, want := range map[string]string{
		"TestAccept/bundle/invariant":                                    "TestInvariant",
		"TestAccept/bundle/invariant/no_drift":                           "TestInvariant/no_drift",
		"TestAccept/bundle/invariant/no_drift/DMS=/INPUT_CONFIG=job.yml": "TestInvariant/no_drift/DMS=/INPUT_CONFIG=job.yml",
	} {
		got, ok := selection.RenamedInvariantName(name)
		assert.True(t, ok, name)
		assert.Equal(t, want, got)
	}
	for _, name := range []string{"TestAccept", "TestAccept/bundle", "TestAccept/bundle/invariants", "TestInvariant/no_drift"} {
		_, ok := selection.RenamedInvariantName(name)
		assert.False(t, ok, name)
	}
}

func TestFromCommitMessageSplitsSuites(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skipf("git not available: %v", err)
	}
	t.Chdir(t.TempDir())
	writeFiles(t, "acceptance", map[string]string{
		"bundle/jobs/script":                  "",
		"bundle/invariant/no_drift/test.toml": "EnvMatrix.READPLAN = [\"\", \"1\"]\n",
	})
	runSelectionGit(t, "init", "-q", "-b", "main")
	runSelectionGit(t, "commit", "-q", "--allow-empty", "-m", "run\n\naws: TestInvariant/no_drift TestAccept/bundle/jobs TestAccept/nope TestAccept/bundle/invariant/no_drift")

	// Each suite selects its own tests and warns only about the name that runs nowhere.
	accept, err := selection.FromCommitMessage("acceptance", map[string]bool{"bundle/jobs": true}, "aws")
	require.NoError(t, err)
	assert.Equal(t, selection.Named{"bundle/jobs": {Filters: [][]string{nil}, Exact: true}}, accept.Named)
	assert.Equal(t, []string{"TestAccept/bundle/jobs"}, accept.Matched)
	assert.Equal(t, []string{"TestAccept/nope"}, accept.Unmatched)
	assert.Equal(t, []string{"TestAccept/bundle/invariant/no_drift"}, accept.Renamed)

	invariant, err := selection.FromCommitMessage("acceptance", map[string]bool{"bundle/invariant/no_drift": true}, "aws")
	require.NoError(t, err)
	assert.Equal(t, selection.Named{"bundle/invariant/no_drift": {Filters: [][]string{nil}, Exact: true}}, invariant.Named)
	assert.Equal(t, []string{"TestInvariant/no_drift"}, invariant.Matched)
	assert.Equal(t, []string{"TestAccept/nope"}, invariant.Unmatched)
	assert.Equal(t, []string{"TestAccept/bundle/invariant/no_drift"}, invariant.Renamed)
}

func TestNamedMatches(t *testing.T) {
	named := selection.Named{
		"all":     {Filters: [][]string{nil}},
		"variant": {Filters: [][]string{{"DMS=true", "X=1"}, {"DMS="}}, Exact: true},
	}
	assert.True(t, named.Has("all"))
	assert.False(t, named.Has("other"))
	assert.False(t, named.Exact("all"))
	assert.True(t, named.Exact("variant"))
	assert.False(t, named.Exact("other"))

	assert.True(t, named.Matches("all", []string{"DMS=true"}))
	assert.True(t, named.Matches("variant", []string{"DMS=true", "X=1"}))
	assert.True(t, named.Matches("variant", []string{"DMS=", "X=2"}))
	// Each name's filters hold together: DMS=true alone was not named with X=2.
	assert.False(t, named.Matches("variant", []string{"DMS=true", "X=2"}))
	assert.False(t, named.Matches("other", nil))

	var empty selection.Named
	assert.False(t, empty.Has("all"))
	assert.False(t, empty.Exact("all"))
	assert.False(t, empty.Matches("all", nil))
}

func TestCommitSelectionWarnings(t *testing.T) {
	commit := selection.CommitSelection{
		Unmatched: []string{"TestAccept/nope"},
		Renamed:   []string{"TestAccept/bundle/invariant/no_drift"},
		Rejected:  []string{"aws: `TestAccept/x`"},
	}
	assert.Equal(t, []string{
		`"TestAccept/nope" in the last commit message matches no acceptance test`,
		`"TestAccept/bundle/invariant/no_drift" in the last commit message matches no acceptance test: the invariant suites run in TestInvariant, use "TestInvariant/no_drift"`,
		"ignoring \"aws: `TestAccept/x`\" in the last commit message: every word after the cloud prefix must be a test name such as TestAccept/<path> or TestInvariant/<suite>",
	}, commit.Warnings())
	assert.Empty(t, selection.CommitSelection{}.Warnings())
}

func TestLastCommitMessage(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skipf("git not available: %v", err)
	}
	t.Chdir(t.TempDir())

	git := func(args ...string) string {
		t.Helper()
		return runSelectionGit(t, args...)
	}

	git("init", "-q", "-b", "main")
	require.NoError(t, os.WriteFile("a.txt", []byte("a"), 0o600))
	git("add", "a.txt")
	git("commit", "-q", "-m", "base")
	base := git("rev-parse", "HEAD")

	git("checkout", "-q", "-b", "feature")
	git("commit", "-q", "--allow-empty", "-m", "run tests\n\naws: TestAccept/x")
	msg, err := selection.LastCommitMessage()
	require.NoError(t, err)
	assert.Equal(t, "run tests\n\naws: TestAccept/x", strings.TrimSpace(msg))
	head := git("rev-parse", "HEAD")

	// The merge commit GitHub creates for refs/pull/N/merge: the message of the PR's head
	// commit is read instead of "Merge <head> into <base>".
	git("checkout", "-q", "main")
	git("commit", "-q", "--allow-empty", "-m", "main advances")
	git("merge", "-q", "--no-ff", "feature", "-m", "Merge "+head[:40]+" into "+base[:40])
	msg, err = selection.LastCommitMessage()
	require.NoError(t, err)
	assert.Equal(t, "run tests\n\naws: TestAccept/x", strings.TrimSpace(msg))

	// Any other merge commit is the last commit itself.
	git("checkout", "-q", "feature")
	git("merge", "-q", "--no-ff", "main", "-m", "Merge branch 'main' into feature")
	msg, err = selection.LastCommitMessage()
	require.NoError(t, err)
	assert.Equal(t, "Merge branch 'main' into feature", strings.TrimSpace(msg))
}
