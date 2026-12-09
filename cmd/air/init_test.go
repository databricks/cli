package aircmd

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/flags"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type testTarEntry struct {
	name     string
	typeflag byte
	mode     int64
	body     string
	linkname string
}

func tarFile(name, body string) testTarEntry {
	return testTarEntry{name: name, typeflag: tar.TypeReg, mode: 0o644, body: body}
}

func tarDir(name string) testTarEntry {
	return testTarEntry{name: name + "/", typeflag: tar.TypeDir, mode: 0o755}
}

// buildCookbookTarball builds a tarball laid out like GitHub's: a global header
// with the commit, then every entry below one top-level directory.
func buildCookbookTarball(t *testing.T, entries ...testTarEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	require.NoError(t, tw.WriteHeader(&tar.Header{
		Typeflag:   tar.TypeXGlobalHeader,
		Name:       "pax_global_header",
		PAXRecords: map[string]string{"comment": "0123456789abcdef"},
		Format:     tar.FormatPAX,
	}))
	require.NoError(t, tw.WriteHeader(&tar.Header{Typeflag: tar.TypeDir, Name: "ai-runtime-cookbook-main/", Mode: 0o755}))
	for _, e := range entries {
		hdr := &tar.Header{
			Typeflag: e.typeflag,
			Name:     "ai-runtime-cookbook-main/" + e.name,
			Mode:     e.mode,
			Linkname: e.linkname,
		}
		if e.typeflag == tar.TypeReg {
			hdr.Size = int64(len(e.body))
		}
		require.NoError(t, tw.WriteHeader(hdr))
		if e.typeflag == tar.TypeReg {
			_, err := tw.Write([]byte(e.body))
			require.NoError(t, err)
		}
	}
	require.NoError(t, tw.Close())
	require.NoError(t, gz.Close())
	return buf.Bytes()
}

// testCookbook has a nested recipe, a recipe below a group, a name used twice
// and a directory without a workload.yaml.
func testCookbook(t *testing.T) []byte {
	return buildCookbookTarball(t,
		tarDir("language-models"),
		tarDir("language-models/sft"),
		tarFile("language-models/sft/workload.yaml", "command: python train.py\n"),
		testTarEntry{name: "language-models/sft/run.sh", typeflag: tar.TypeReg, mode: 0o755, body: "#!/bin/sh\n"},
		tarDir("language-models/sft/configs"),
		tarFile("language-models/sft/configs/small.yaml", "size: small\n"),
		tarDir("getting-started/ray/data"),
		tarFile("getting-started/ray/data/workload.yaml", "command: python data.py\n"),
		tarFile("getting-started/ray/README.md", "Ray\n"),
		tarFile("vision/train/workload.yaml", "command: a\n"),
		tarFile("audio/train/workload.yaml", "command: b\n"),
		tarFile("docs/README.md", "docs\n"),
		tarFile("README.md", "cookbook\n"),
	)
}

func readTestArchive(t *testing.T, data []byte) *cookbookArchive {
	t.Helper()
	archive, err := readCookbookArchive(data)
	require.NoError(t, err)
	return archive
}

func TestIsSafeCookbookPath(t *testing.T) {
	for _, p := range []string{"sft", "language-models/sft", "getting-started/ray/data", "a.b", "..a", "a..", "with space"} {
		assert.True(t, isSafeCookbookPath(p), p)
	}
	for _, p := range []string{"", "/sft", "sft/", "a//b", "./sft", "a/./b", "..", "a/../b", "a/..", `a\b`, `C:\sft`, "a\nb", "a\x00b", "a\tb"} {
		assert.False(t, isSafeCookbookPath(p), "%q", p)
	}
}

func TestResolveRecipe(t *testing.T) {
	archive := readTestArchive(t, testCookbook(t))
	for _, tc := range []struct {
		recipe string
		want   string
	}{
		{"sft", "language-models/sft"},
		{"data", "getting-started/ray/data"},
		{"language-models/sft", "language-models/sft"},
		{"vision/train", "vision/train"},
		{"getting-started/ray/data", "getting-started/ray/data"},
	} {
		got, err := archive.resolve(tc.recipe)
		require.NoError(t, err, tc.recipe)
		assert.Equal(t, tc.want, got, tc.recipe)
	}
}

func TestResolveRecipeErrors(t *testing.T) {
	archive := readTestArchive(t, testCookbook(t))
	for _, tc := range []struct {
		recipe string
		want   string
	}{
		{"train", `recipe "train" is ambiguous: audio/train, vision/train; use a cookbook-relative path`},
		{"nope", `recipe "nope" was not found in the AI Runtime Cookbook`},
		// A directory without a workload.yaml is not a recipe a bare name finds.
		{"docs", `recipe "docs" was not found in the AI Runtime Cookbook`},
		{"ray", `recipe "ray" was not found in the AI Runtime Cookbook`},
		{"language-models/nope", `recipe "language-models/nope" was not found in the AI Runtime Cookbook`},
		// A qualified path names a directory only by its full path.
		{"models/sft", `recipe "models/sft" was not found in the AI Runtime Cookbook`},
	} {
		_, err := archive.resolve(tc.recipe)
		assert.EqualError(t, err, tc.want, tc.recipe)
	}
}

func TestCheckRecipeWithoutWorkload(t *testing.T) {
	archive := readTestArchive(t, testCookbook(t))
	dir, err := archive.resolve("getting-started/ray")
	require.NoError(t, err)
	assert.EqualError(t, archive.check("getting-started/ray", dir), `recipe "getting-started/ray" does not contain a workload.yaml`)

	// A file is not a recipe directory.
	dir, err = archive.resolve("docs/README.md")
	require.NoError(t, err)
	assert.EqualError(t, archive.check("docs/README.md", dir), `recipe "docs/README.md" does not contain a workload.yaml`)
}

func TestCheckRecipeRejectsLinksAndSpecialFiles(t *testing.T) {
	for _, tc := range []struct {
		name  string
		entry testTarEntry
	}{
		{"symlink", testTarEntry{name: "r/sft/data", typeflag: tar.TypeSymlink, linkname: "/etc"}},
		{"symlinked workload", testTarEntry{name: "r/sft/workload.yaml", typeflag: tar.TypeSymlink, linkname: "../other.yaml"}},
		{"hardlink", testTarEntry{name: "r/sft/passwd", typeflag: tar.TypeLink, linkname: "etc/passwd"}},
		{"fifo", testTarEntry{name: "r/sft/pipe", typeflag: tar.TypeFifo}},
		{"device", testTarEntry{name: "r/sft/dev", typeflag: tar.TypeChar}},
		{"traversal", tarFile("r/sft/../../escape.txt", "x")},
		{"empty segment", tarFile("r/sft//x.txt", "x")},
		{"backslash", tarFile(`r/sft/a\b.txt`, "x")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			archive := readTestArchive(t, buildCookbookTarball(t,
				tarFile("r/sft/workload.yaml", "command: a\n"),
				tc.entry,
			))
			dir, err := archive.resolve("r/sft")
			require.NoError(t, err)
			assert.EqualError(t, archive.check("r/sft", dir), `recipe "r/sft" contains unsupported links or special files`)
		})
	}
}

func TestCheckRecipeIgnoresEntriesOutsideIt(t *testing.T) {
	archive := readTestArchive(t, buildCookbookTarball(t,
		tarFile("r/sft/workload.yaml", "command: a\n"),
		testTarEntry{name: "r/other/link", typeflag: tar.TypeSymlink, linkname: "/etc"},
		testTarEntry{name: "r/sftx/link", typeflag: tar.TypeSymlink, linkname: "/etc"},
	))
	dir, err := archive.resolve("sft")
	require.NoError(t, err)
	assert.NoError(t, archive.check("sft", dir))
}

// A bare name matched through a path that leaves its directory is rejected,
// not resolved to the directory the path cleans to.
func TestResolveRecipeByNameKeepsStoredPath(t *testing.T) {
	archive := readTestArchive(t, buildCookbookTarball(t,
		tarFile("evil/../sft/workload.yaml", "command: a\n"),
	))
	dir, err := archive.resolve("sft")
	require.NoError(t, err)
	assert.Equal(t, "evil/../sft", dir)
	assert.EqualError(t, archive.check("sft", dir), `recipe "sft" contains unsupported links or special files`)
}

func TestReadCookbookArchiveRejectsInvalidData(t *testing.T) {
	_, err := readCookbookArchive([]byte("not a tarball"))
	assert.Error(t, err)
}

func TestRecipeRunCommand(t *testing.T) {
	profile := "my-profile"
	spaced := "my profile"
	control := "a\nb"
	for _, tc := range []struct {
		goos    string
		profile *string
		want    string
		ok      bool
	}{
		{"linux", nil, "databricks air run --file language-models/sft/workload.yaml", true},
		{"linux", &profile, "databricks air run --file language-models/sft/workload.yaml -p my-profile", true},
		{"linux", &spaced, "databricks air run --file language-models/sft/workload.yaml -p 'my profile'", true},
		{"windows", &spaced, `databricks air run --file language-models/sft/workload.yaml -p "my profile"`, true},
		{"linux", &control, "", false},
	} {
		got, ok := recipeRunCommand(tc.goos, "language-models/sft", tc.profile)
		assert.Equal(t, tc.ok, ok)
		assert.Equal(t, tc.want, got)
	}

	got, ok := recipeRunCommand("linux", "my recipes/sft", nil)
	assert.True(t, ok)
	assert.Equal(t, "databricks air run --file 'my recipes/sft/workload.yaml'", got)
}

func TestSkillInstallArgsMatchHelpCommand(t *testing.T) {
	assert.Equal(t, skillInstallCommand, "databricks aitools install "+strings.Join(skillInstallArgs, " "))
}

// stubSkillInstaller replaces the installer, which would otherwise detect the
// host's coding agents and fetch skills from GitHub. It returns the call count.
func stubSkillInstaller(t *testing.T, err error) *int {
	t.Helper()
	calls := 0
	original := installAIRuntimeSkill
	installAIRuntimeSkill = func(*cobra.Command) error {
		calls++
		return err
	}
	t.Cleanup(func() { installAIRuntimeSkill = original })
	return &calls
}

// serveCookbook serves body at the tarball URL and counts the requests.
func serveCookbook(t *testing.T, status int, body []byte) (string, *atomic.Int32) {
	t.Helper()
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.WriteHeader(status)
		_, _ = w.Write(body)
	}))
	t.Cleanup(server.Close)
	return server.URL + "/cookbook.tar.gz", &requests
}

type initRun struct {
	stdout string
	stderr string
	err    error
}

// runInit runs `air init` below a stand-in for the root command, which defines
// the --output and --profile flags init reads, in a fresh working directory.
func runInit(t *testing.T, ctx context.Context, args ...string) initRun {
	t.Helper()
	var stdout, stderr bytes.Buffer
	ctx = cmdio.InContext(ctx, cmdio.NewIO(ctx, flags.OutputText, nil, &stdout, &stderr, "", ""))

	output := flags.OutputText
	rootCmd := &cobra.Command{Use: "databricks", SilenceErrors: true, SilenceUsage: true}
	rootCmd.PersistentFlags().VarP(&output, "output", "o", "")
	rootCmd.PersistentFlags().StringP("profile", "p", "", "")
	rootCmd.AddCommand(newInitCommand())
	rootCmd.SetOut(&stdout)
	rootCmd.SetErr(&stderr)
	rootCmd.SetArgs(append([]string{"init"}, args...))
	err := rootCmd.ExecuteContext(ctx)
	return initRun{stdout: stdout.String(), stderr: stderr.String(), err: err}
}

func initContext(t *testing.T, url string) context.Context {
	t.Chdir(t.TempDir())
	return env.Set(t.Context(), cookbookTarballURLEnv, url)
}

func TestInitWithoutRecipe(t *testing.T) {
	url, requests := serveCookbook(t, http.StatusOK, testCookbook(t))
	calls := stubSkillInstaller(t, nil)

	run := runInit(t, initContext(t, url), "-p", "ignored")
	require.NoError(t, run.err)
	assert.Equal(t, 1, *calls)
	assert.Zero(t, requests.Load())
	assert.Equal(t, "Welcome to AI Runtime!\nExplore the AI Runtime Cookbook for inspiration: https://github.com/databricks-solutions/ai-runtime-cookbook\n", run.stdout)
	assert.Empty(t, run.stderr)
}

func TestInitWithRecipe(t *testing.T) {
	url, requests := serveCookbook(t, http.StatusOK, testCookbook(t))
	calls := stubSkillInstaller(t, nil)

	run := runInit(t, initContext(t, url), "--recipe", "sft")
	require.NoError(t, run.err)
	assert.Equal(t, 1, *calls)
	assert.Equal(t, int32(1), requests.Load())
	assert.Equal(t, "Downloading recipe \"sft\"...\n", run.stderr)
	assert.Equal(t, `Welcome to AI Runtime!
Explore the AI Runtime Cookbook for inspiration: https://github.com/databricks-solutions/ai-runtime-cookbook
Recipe downloaded to language-models/sft
Run the recipe:
  databricks air run --file language-models/sft/workload.yaml
`, run.stdout)

	data, err := os.ReadFile(filepath.Join("language-models", "sft", "workload.yaml"))
	require.NoError(t, err)
	assert.Equal(t, "command: python train.py\n", string(data))
	data, err = os.ReadFile(filepath.Join("language-models", "sft", "configs", "small.yaml"))
	require.NoError(t, err)
	assert.Equal(t, "size: small\n", string(data))
	if runtime.GOOS != "windows" {
		info, err := os.Stat(filepath.Join("language-models", "sft", "run.sh"))
		require.NoError(t, err)
		assert.NotZero(t, info.Mode().Perm()&0o100, "run.sh lost its executable bit")
		info, err = os.Stat(filepath.Join("language-models", "sft", "workload.yaml"))
		require.NoError(t, err)
		assert.Zero(t, info.Mode().Perm()&0o111)
	}
	// Only the recipe is written.
	entries, err := os.ReadDir(".")
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, "language-models", entries[0].Name())
}

func TestInitWithRecipeAndProfile(t *testing.T) {
	url, _ := serveCookbook(t, http.StatusOK, testCookbook(t))
	stubSkillInstaller(t, nil)

	run := runInit(t, initContext(t, url), "--recipe", "getting-started/ray/data", "-p", "my profile")
	require.NoError(t, run.err)
	want := "databricks air run --file getting-started/ray/data/workload.yaml -p 'my profile'"
	if runtime.GOOS == "windows" {
		want = `databricks air run --file getting-started/ray/data/workload.yaml -p "my profile"`
	}
	assert.Contains(t, run.stdout, "Recipe downloaded to getting-started/ray/data\nRun the recipe:\n  "+want+"\n")
}

func TestInitProfileFromEnvironmentIsNotPrinted(t *testing.T) {
	url, _ := serveCookbook(t, http.StatusOK, testCookbook(t))
	stubSkillInstaller(t, nil)

	ctx := env.Set(initContext(t, url), "DATABRICKS_CONFIG_PROFILE", "env-profile")
	run := runInit(t, ctx, "--recipe", "sft")
	require.NoError(t, run.err)
	assert.Contains(t, run.stdout, "  databricks air run --file language-models/sft/workload.yaml\n")
	assert.NotContains(t, run.stdout, " -p ")
}

func TestInitRejectsBeforeSideEffects(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"json", []string{"--recipe", "sft", "-o", "json"}, "--output json is not supported by databricks air init"},
		{"json without recipe", []string{"--output", "json"}, "--output json is not supported by databricks air init"},
		{"empty recipe", []string{"--recipe", ""}, "--recipe must not be empty"},
		{"empty recipe with equals", []string{"--recipe="}, "--recipe must not be empty"},
		{"absolute", []string{"--recipe", "/etc"}, `invalid recipe "/etc": use a recipe name or cookbook-relative path`},
		{"traversal", []string{"--recipe", "../sft"}, `invalid recipe "../sft": use a recipe name or cookbook-relative path`},
		{"dot", []string{"--recipe", "."}, `invalid recipe ".": use a recipe name or cookbook-relative path`},
		{"backslash", []string{"--recipe", `language-models\sft`}, `invalid recipe "language-models\\sft": use a recipe name or cookbook-relative path`},
		{"trailing slash", []string{"--recipe", "language-models/sft/"}, `invalid recipe "language-models/sft/": use a recipe name or cookbook-relative path`},
		{"control", []string{"--recipe", "sft\n"}, `invalid recipe "sft\n": use a recipe name or cookbook-relative path`},
		{"positional", []string{"sft"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			url, requests := serveCookbook(t, http.StatusOK, testCookbook(t))
			calls := stubSkillInstaller(t, nil)

			run := runInit(t, initContext(t, url), tc.args...)
			require.Error(t, run.err)
			if tc.want != "" {
				assert.EqualError(t, run.err, tc.want)
			}
			assert.Zero(t, *calls)
			assert.Zero(t, requests.Load())
			assert.Empty(t, run.stdout)
			entries, err := os.ReadDir(".")
			require.NoError(t, err)
			assert.Empty(t, entries)
		})
	}
}

func TestInitRecipeErrorsSkipInstaller(t *testing.T) {
	for _, tc := range []struct {
		recipe string
		want   string
	}{
		{"nope", `recipe "nope" was not found in the AI Runtime Cookbook`},
		{"train", `recipe "train" is ambiguous: audio/train, vision/train; use a cookbook-relative path`},
		{"getting-started/ray", `recipe "getting-started/ray" does not contain a workload.yaml`},
	} {
		t.Run(tc.recipe, func(t *testing.T) {
			url, _ := serveCookbook(t, http.StatusOK, testCookbook(t))
			calls := stubSkillInstaller(t, nil)

			run := runInit(t, initContext(t, url), "--recipe", tc.recipe)
			assert.EqualError(t, run.err, tc.want)
			assert.Zero(t, *calls)
			assert.Empty(t, run.stdout)
		})
	}
}

func TestInitDestinationExists(t *testing.T) {
	url, _ := serveCookbook(t, http.StatusOK, testCookbook(t))
	calls := stubSkillInstaller(t, nil)
	ctx := initContext(t, url)
	require.NoError(t, os.MkdirAll(filepath.Join("language-models", "sft"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join("language-models", "sft", "notes.txt"), []byte("mine"), 0o644))

	run := runInit(t, ctx, "--recipe", "sft")
	assert.EqualError(t, run.err, "recipe destination already exists: language-models/sft")
	assert.Zero(t, *calls)
	data, err := os.ReadFile(filepath.Join("language-models", "sft", "notes.txt"))
	require.NoError(t, err)
	assert.Equal(t, "mine", string(data))
	_, err = os.Stat(filepath.Join("language-models", "sft", "workload.yaml"))
	assert.ErrorIs(t, err, os.ErrNotExist)
}

func TestInitExistingParentIsKept(t *testing.T) {
	url, _ := serveCookbook(t, http.StatusOK, testCookbook(t))
	stubSkillInstaller(t, nil)
	ctx := initContext(t, url)
	require.NoError(t, os.MkdirAll(filepath.Join("language-models", "other"), 0o755))

	run := runInit(t, ctx, "--recipe", "sft")
	require.NoError(t, run.err)
	assert.DirExists(t, filepath.Join("language-models", "other"))
	assert.FileExists(t, filepath.Join("language-models", "sft", "workload.yaml"))
}

// The test override may name a local tarball instead of a URL, relative to the
// working directory.
func TestInitWithLocalCookbook(t *testing.T) {
	stubSkillInstaller(t, nil)
	ctx := initContext(t, "cookbook.tar.gz")
	require.NoError(t, os.WriteFile("cookbook.tar.gz", testCookbook(t), 0o644))

	run := runInit(t, ctx, "--recipe", "sft")
	require.NoError(t, run.err)
	assert.Contains(t, run.stdout, "Recipe downloaded to language-models/sft\n")
	assert.FileExists(t, filepath.Join("language-models", "sft", "workload.yaml"))
}

func TestInitWithMissingLocalCookbook(t *testing.T) {
	calls := stubSkillInstaller(t, nil)

	run := runInit(t, initContext(t, "missing.tar.gz"), "--recipe", "sft")
	require.Error(t, run.err)
	assert.True(t, strings.HasPrefix(run.err.Error(), "failed to download the AI Runtime Cookbook: "), run.err.Error())
	assert.ErrorIs(t, run.err, os.ErrNotExist)
	assert.Zero(t, *calls)
}

func TestInitDownloadFailure(t *testing.T) {
	t.Run("http status", func(t *testing.T) {
		url, _ := serveCookbook(t, http.StatusInternalServerError, []byte("boom"))
		calls := stubSkillInstaller(t, nil)

		run := runInit(t, initContext(t, url), "--recipe", "sft")
		assert.EqualError(t, run.err, "failed to download the AI Runtime Cookbook: HTTP 500 from "+url)
		assert.Zero(t, *calls)
	})

	t.Run("unreachable", func(t *testing.T) {
		server := httptest.NewServer(http.NotFoundHandler())
		url := server.URL + "/cookbook.tar.gz"
		server.Close()
		calls := stubSkillInstaller(t, nil)

		run := runInit(t, initContext(t, url), "--recipe", "sft")
		require.Error(t, run.err)
		assert.True(t, strings.HasPrefix(run.err.Error(), "failed to download the AI Runtime Cookbook: "), run.err.Error())
		assert.Zero(t, *calls)
	})

	t.Run("not a tarball", func(t *testing.T) {
		url, _ := serveCookbook(t, http.StatusOK, []byte("<html>captive portal</html>"))
		calls := stubSkillInstaller(t, nil)

		run := runInit(t, initContext(t, url), "--recipe", "sft")
		require.Error(t, run.err)
		assert.True(t, strings.HasPrefix(run.err.Error(), "failed to download the AI Runtime Cookbook: "), run.err.Error())
		assert.Zero(t, *calls)
	})
}

func TestInitInstallerFailureWritesNothing(t *testing.T) {
	url, _ := serveCookbook(t, http.StatusOK, testCookbook(t))
	installErr := errors.New("nothing was installed")
	calls := stubSkillInstaller(t, installErr)

	run := runInit(t, initContext(t, url), "--recipe", "sft")
	assert.ErrorIs(t, run.err, installErr)
	assert.Equal(t, 1, *calls)
	assert.Empty(t, run.stdout)
	entries, err := os.ReadDir(".")
	require.NoError(t, err)
	assert.Empty(t, entries)
}

func TestInitWriteFailureRemovesCreatedDirectories(t *testing.T) {
	// The second copy of a file cannot be created, as files are never
	// overwritten.
	url, _ := serveCookbook(t, http.StatusOK, buildCookbookTarball(t,
		tarFile("group/sft/workload.yaml", "command: a\n"),
		tarFile("group/sft/workload.yaml", "command: b\n"),
	))
	stubSkillInstaller(t, nil)

	run := runInit(t, initContext(t, url), "--recipe", "sft")
	require.Error(t, run.err)
	assert.True(t, strings.HasPrefix(run.err.Error(), `failed to write recipe "sft": `), run.err.Error())
	assert.Empty(t, run.stdout)
	entries, err := os.ReadDir(".")
	require.NoError(t, err)
	assert.Empty(t, entries)
}

func rayWorkload(includes ...string) string {
	var workload strings.Builder
	workload.WriteString("code_source:\n  root_path: ..\n")
	if len(includes) > 0 {
		workload.WriteString("  include_paths:\n")
		for _, p := range includes {
			workload.WriteString("    - " + p + "\n")
		}
	}
	workload.WriteString("command: bash ray_bootstrap.sh\n")
	return workload.String()
}

// rayCookbook has two recipes that package a bootstrap script from their
// parent directory, as the cookbook's getting-started/ray recipes do.
func rayCookbook(t *testing.T, entries ...testTarEntry) []byte {
	return rayCookbookWithData(t, rayWorkload("ray_bootstrap.sh", "data"), entries...)
}

// rayCookbookWithData is rayCookbook with dataWorkload as the data recipe's
// workload.yaml.
func rayCookbookWithData(t *testing.T, dataWorkload string, entries ...testTarEntry) []byte {
	base := []testTarEntry{
		tarDir("getting-started"),
		tarDir("getting-started/ray"),
		{name: "getting-started/ray/ray_bootstrap.sh", typeflag: tar.TypeReg, mode: 0o755, body: "#!/bin/sh\n"},
		tarFile("getting-started/ray/README.md", "Ray\n"),
		tarDir("getting-started/ray/data"),
		tarFile("getting-started/ray/data/workload.yaml", dataWorkload),
		tarFile("getting-started/ray/data/hello.py", "print('data')\n"),
		tarDir("getting-started/ray/train"),
		tarFile("getting-started/ray/train/workload.yaml", rayWorkload("ray_bootstrap.sh", "train")),
		tarFile("getting-started/ray/train/train.py", "print('train')\n"),
		tarFile("language-models/sft/workload.yaml", "code_source:\n  root_path: .\n"),
	}
	return buildCookbookTarball(t, append(base, entries...)...)
}

func TestRecipeSupportPaths(t *testing.T) {
	for _, tc := range []struct {
		name     string
		workload string
		want     []string
	}{
		{"include outside the recipe", rayWorkload("ray_bootstrap.sh", "data"), []string{"getting-started/ray/ray_bootstrap.sh"}},
		{"project_root prefix", "code_source:\n  root_path: project_root/..\n  include_paths: [ray_bootstrap.sh]\n", []string{"getting-started/ray/ray_bootstrap.sh"}},
		{"legacy snapshot block", "code_source:\n  snapshot:\n    root_path: ..\n    include_paths: [ray_bootstrap.sh]\n", []string{"getting-started/ray/ray_bootstrap.sh"}},
		{"whole root without include_paths", rayWorkload(), []string{
			"getting-started/ray",
			"getting-started/ray/README.md",
			"getting-started/ray/ray_bootstrap.sh",
			"getting-started/ray/train",
			"getting-started/ray/train/train.py",
			"getting-started/ray/train/workload.yaml",
		}},
		{"a pattern selects the whole root", rayWorkload("'*.sh'"), []string{
			"getting-started/ray",
			"getting-started/ray/README.md",
			"getting-started/ray/ray_bootstrap.sh",
			"getting-started/ray/train",
			"getting-started/ray/train/train.py",
			"getting-started/ray/train/workload.yaml",
		}},
		{"root inside the recipe", "code_source:\n  root_path: .\n", nil},
		{"no code_source", "command: python hello.py\n", nil},
		{"malformed yaml", "code_source: [\n", nil},
		// air run rejects these itself; the recipe is copied on its own.
		{"include with traversal", "code_source:\n  root_path: ..\n  include_paths: [../x]\n", nil},
		{"environment variable root", "code_source:\n  root_path: $HOME/ray\n", nil},
		{"absolute root", "code_source:\n  root_path: /ray\n", nil},
		{"home root", "code_source:\n  root_path: ~/ray\n", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			archive := readTestArchive(t, rayCookbookWithData(t, tc.workload))
			got, err := archive.recipeSupportPaths("data", "getting-started/ray/data")
			require.NoError(t, err)
			assert.ElementsMatch(t, tc.want, slices.Collect(maps.Keys(got)))
		})
	}
}

func TestRecipeSupportPathsRejectsUnsafeEntries(t *testing.T) {
	t.Run("root above the cookbook", func(t *testing.T) {
		archive := readTestArchive(t, buildCookbookTarball(t,
			tarFile("group/sft/workload.yaml", "code_source:\n  root_path: ../../..\n"),
		))
		_, err := archive.recipeSupportPaths("sft", "group/sft")
		assert.EqualError(t, err, `recipe "sft" contains unsupported links or special files`)
	})
	t.Run("symlink in an include", func(t *testing.T) {
		archive := readTestArchive(t, buildCookbookTarball(t,
			tarFile("group/sft/workload.yaml", "code_source:\n  root_path: ..\n  include_paths: [shared, sft]\n"),
			testTarEntry{name: "group/shared", typeflag: tar.TypeSymlink, linkname: "/etc"},
		))
		_, err := archive.recipeSupportPaths("sft", "group/sft")
		assert.EqualError(t, err, `recipe "sft" contains unsupported links or special files`)
	})
	t.Run("traversal below the root", func(t *testing.T) {
		archive := readTestArchive(t, buildCookbookTarball(t,
			tarFile("group/sft/workload.yaml", "code_source:\n  root_path: ..\n"),
			tarFile("group/../escape.txt", "x"),
		))
		_, err := archive.recipeSupportPaths("sft", "group/sft")
		assert.EqualError(t, err, `recipe "sft" contains unsupported links or special files`)
	})
}

func TestInitCopiesSupportFiles(t *testing.T) {
	url, _ := serveCookbook(t, http.StatusOK, rayCookbook(t))
	stubSkillInstaller(t, nil)

	run := runInit(t, initContext(t, url), "--recipe", "data")
	require.NoError(t, run.err)
	assert.Contains(t, run.stdout, "Recipe downloaded to getting-started/ray/data\nRun the recipe:\n  databricks air run --file getting-started/ray/data/workload.yaml\n")
	assert.FileExists(t, filepath.Join("getting-started", "ray", "data", "hello.py"))
	assert.FileExists(t, filepath.Join("getting-started", "ray", "ray_bootstrap.sh"))
	assert.NoFileExists(t, filepath.Join("getting-started", "ray", "README.md"))
	assert.NoDirExists(t, filepath.Join("getting-started", "ray", "train"))
	if runtime.GOOS != "windows" {
		info, err := os.Stat(filepath.Join("getting-started", "ray", "ray_bootstrap.sh"))
		require.NoError(t, err)
		assert.NotZero(t, info.Mode().Perm()&0o100)
	}
}

func TestInitCopiesWholeRootWithoutIncludePaths(t *testing.T) {
	url, _ := serveCookbook(t, http.StatusOK, rayCookbookWithData(t, rayWorkload()))
	stubSkillInstaller(t, nil)

	run := runInit(t, initContext(t, url), "--recipe", "data")
	require.NoError(t, run.err)
	assert.FileExists(t, filepath.Join("getting-started", "ray", "README.md"))
	assert.FileExists(t, filepath.Join("getting-started", "ray", "train", "train.py"))
	assert.NoDirExists(t, "language-models")
}

func TestInitSharesIdenticalSupportFiles(t *testing.T) {
	url, _ := serveCookbook(t, http.StatusOK, rayCookbook(t))
	calls := stubSkillInstaller(t, nil)
	ctx := initContext(t, url)

	require.NoError(t, runInit(t, ctx, "--recipe", "data").err)
	run := runInit(t, ctx, "--recipe", "train")
	require.NoError(t, run.err)
	assert.Equal(t, 2, *calls)
	assert.FileExists(t, filepath.Join("getting-started", "ray", "train", "train.py"))
	data, err := os.ReadFile(filepath.Join("getting-started", "ray", "ray_bootstrap.sh"))
	require.NoError(t, err)
	assert.Equal(t, "#!/bin/sh\n", string(data))
}

func TestInitDifferingSupportFileFailsBeforeInstall(t *testing.T) {
	url, _ := serveCookbook(t, http.StatusOK, rayCookbook(t))
	calls := stubSkillInstaller(t, nil)
	ctx := initContext(t, url)
	require.NoError(t, os.MkdirAll(filepath.Join("getting-started", "ray"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join("getting-started", "ray", "ray_bootstrap.sh"), []byte("mine\n"), 0o644))

	run := runInit(t, ctx, "--recipe", "data")
	assert.EqualError(t, run.err, "recipe destination already exists: getting-started/ray/ray_bootstrap.sh")
	assert.Zero(t, *calls)
	assert.NoDirExists(t, filepath.Join("getting-started", "ray", "data"))
	data, err := os.ReadFile(filepath.Join("getting-started", "ray", "ray_bootstrap.sh"))
	require.NoError(t, err)
	assert.Equal(t, "mine\n", string(data))
}

func TestInitWriteFailureRemovesSupportFiles(t *testing.T) {
	// The recipe's second workload.yaml cannot be created, after the support
	// file outside it was written.
	url, _ := serveCookbook(t, http.StatusOK, buildCookbookTarball(t,
		tarFile("group/bootstrap.sh", "#!/bin/sh\n"),
		tarFile("group/sft/workload.yaml", "code_source:\n  root_path: ..\n  include_paths: [bootstrap.sh, sft]\n"),
		tarFile("group/sft/workload.yaml", "code_source:\n  root_path: ..\n  include_paths: [bootstrap.sh, sft]\n"),
	))
	stubSkillInstaller(t, nil)
	ctx := initContext(t, url)
	// The group directory exists, so the support file must be removed itself.
	require.NoError(t, os.Mkdir("group", 0o755))

	run := runInit(t, ctx, "--recipe", "sft")
	require.Error(t, run.err)
	entries, err := os.ReadDir("group")
	require.NoError(t, err)
	assert.Empty(t, entries)
}
