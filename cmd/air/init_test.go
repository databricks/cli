package aircmd

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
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

	"github.com/databricks/cli/libs/aitools/installer"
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
	if runtime.GOOS == "windows" {
		// Windows reserves these names in every directory.
		for _, p := range []string{"NUL", "a/CON"} {
			assert.False(t, isSafeCookbookPath(p), "%q", p)
		}
	}
}

func TestResolveRecipe(t *testing.T) {
	archive := readTestArchive(t, testCookbook(t))
	for _, tc := range []struct {
		recipe string
		want   string
	}{
		{
			recipe: "sft",
			want:   "language-models/sft",
		},
		{
			recipe: "data",
			want:   "getting-started/ray/data",
		},
		{
			recipe: "language-models/sft",
			want:   "language-models/sft",
		},
		{
			recipe: "vision/train",
			want:   "vision/train",
		},
		{
			recipe: "getting-started/ray/data",
			want:   "getting-started/ray/data",
		},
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
		{
			recipe: "train",
			want:   `recipe "train" is ambiguous: audio/train, vision/train; use a cookbook-relative path`,
		},
		{
			recipe: "nope",
			want:   `recipe "nope" was not found in the AI Runtime Cookbook`,
		},
		// A directory without a workload.yaml is not a recipe a bare name finds.
		{
			recipe: "docs",
			want:   `recipe "docs" was not found in the AI Runtime Cookbook`,
		},
		{
			recipe: "ray",
			want:   `recipe "ray" was not found in the AI Runtime Cookbook`,
		},
		{
			recipe: "language-models/nope",
			want:   `recipe "language-models/nope" was not found in the AI Runtime Cookbook`,
		},
		// A qualified path names a directory only by its full path.
		{
			recipe: "models/sft",
			want:   `recipe "models/sft" was not found in the AI Runtime Cookbook`,
		},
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
		{
			name:  "symlink",
			entry: testTarEntry{name: "r/sft/data", typeflag: tar.TypeSymlink, linkname: "/etc"},
		},
		{
			name:  "symlinked workload",
			entry: testTarEntry{name: "r/sft/workload.yaml", typeflag: tar.TypeSymlink, linkname: "../other.yaml"},
		},
		{
			name:  "hardlink",
			entry: testTarEntry{name: "r/sft/passwd", typeflag: tar.TypeLink, linkname: "etc/passwd"},
		},
		{
			name:  "fifo",
			entry: testTarEntry{name: "r/sft/pipe", typeflag: tar.TypeFifo},
		},
		{
			name:  "device",
			entry: testTarEntry{name: "r/sft/dev", typeflag: tar.TypeChar},
		},
		{
			name:  "traversal",
			entry: tarFile("r/sft/../../escape.txt", "x"),
		},
		{
			name:  "empty segment",
			entry: tarFile("r/sft//x.txt", "x"),
		},
		{
			name:  "backslash",
			entry: tarFile(`r/sft/a\b.txt`, "x"),
		},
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
		{
			goos: "linux",
			want: "databricks air run --file language-models/sft/workload.yaml",
			ok:   true,
		},
		{
			goos:    "linux",
			profile: &profile,
			want:    "databricks air run --file language-models/sft/workload.yaml -p my-profile",
			ok:      true,
		},
		{
			goos:    "linux",
			profile: &spaced,
			want:    "databricks air run --file language-models/sft/workload.yaml -p 'my profile'",
			ok:      true,
		},
		{
			goos:    "windows",
			profile: &spaced,
			want:    `databricks air run --file language-models/sft/workload.yaml -p "my profile"`,
			ok:      true,
		},
		{
			goos:    "linux",
			profile: &control,
		},
	} {
		got, ok := recipeRunCommand(tc.goos, "language-models/sft", tc.profile)
		assert.Equal(t, tc.ok, ok)
		assert.Equal(t, tc.want, got)
	}

	got, ok := recipeRunCommand("linux", "my recipes/sft", nil)
	assert.True(t, ok)
	assert.Equal(t, "databricks air run --file 'my recipes/sft/workload.yaml'", got)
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
	ctx = cmdio.InContext(ctx, cmdio.NewTestIOWith(nil, &stdout, &stderr, cmdio.TestOptions{}))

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

// initContext runs init in a fresh working directory with a fresh home, so no
// install state of the host is read.
func initContext(t *testing.T, url string) context.Context {
	t.Chdir(t.TempDir())
	ctx := env.WithUserHomeDir(t.Context(), t.TempDir())
	// The host may set the switches that hide the install text.
	ctx = env.Set(ctx, "DATABRICKS_CLI_DISABLE_AGENT_FEATURES", "")
	ctx = env.Set(ctx, "DATABRICKS_NOT_AN_AGENT", "")
	return env.Set(ctx, cookbookTarballURLEnv, url)
}

const (
	welcomeLine      = "Welcome to AI Runtime!\n"
	skillInstallHint = "To let your coding agent use AI Runtime, install its skill:\n  databricks aitools install --skills-only --skills databricks-ai-runtime\n"
	cookbookLine     = "Explore the AI Runtime Cookbook for inspiration: https://github.com/databricks-solutions/ai-runtime-cookbook\n"
)

// seedInstallState writes an install state that lists skills to dir, as
// `databricks aitools install` would.
func seedInstallState(t *testing.T, dir string, skills ...string) {
	t.Helper()
	state := &installer.InstallState{SchemaVersion: installer.CurrentSchemaVersion, Release: "v1", Skills: map[string]string{}}
	for _, skill := range skills {
		state.Skills[skill] = "1.0.0"
	}
	require.NoError(t, installer.SaveState(dir, state))
}

func TestInitWithoutRecipe(t *testing.T) {
	url, requests := serveCookbook(t, http.StatusOK, testCookbook(t))

	run := runInit(t, initContext(t, url), "-p", "ignored")
	require.NoError(t, run.err)
	assert.Zero(t, requests.Load())
	assert.Equal(t, welcomeLine+skillInstallHint+cookbookLine, run.stdout)
	assert.Empty(t, run.stderr)
	entries, err := os.ReadDir(".")
	require.NoError(t, err)
	assert.Empty(t, entries)
}

func TestInitSkipsTheInstallHintWhenTheSkillIsInstalled(t *testing.T) {
	for _, tc := range []struct {
		name    string
		project bool
	}{
		{
			name: "global scope",
		},
		{
			name:    "project scope",
			project: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			url, _ := serveCookbook(t, http.StatusOK, testCookbook(t))
			ctx := initContext(t, url)
			dir, err := installer.GlobalSkillsDir(ctx)
			if tc.project {
				dir, err = installer.ProjectSkillsDir(ctx)
			}
			require.NoError(t, err)
			seedInstallState(t, dir, "databricks", aiRuntimeSkill)

			run := runInit(t, ctx)
			require.NoError(t, run.err)
			assert.Equal(t, welcomeLine+cookbookLine, run.stdout)
		})
	}
}

func TestInitSkipsTheInstallHintWhenAPluginIsInstalled(t *testing.T) {
	for _, tc := range []struct {
		name    string
		project bool
	}{
		{
			name: "global scope",
		},
		{
			name:    "project scope",
			project: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			url, _ := serveCookbook(t, http.StatusOK, testCookbook(t))
			ctx := initContext(t, url)
			dir, err := installer.GlobalSkillsDir(ctx)
			if tc.project {
				dir, err = installer.ProjectSkillsDir(ctx)
			}
			require.NoError(t, err)
			// A plugin install records no skills; the Databricks plugin ships them all.
			require.NoError(t, installer.SaveState(dir, &installer.InstallState{
				SchemaVersion: installer.CurrentSchemaVersion,
				Skills:        map[string]string{},
				Plugins: map[string]installer.PluginRecord{
					"claude-code": {
						Marketplace: "claude-plugins-official",
						Plugin:      "databricks",
					},
				},
			}))

			run := runInit(t, ctx)
			require.NoError(t, run.err)
			assert.Equal(t, welcomeLine+cookbookLine, run.stdout)
		})
	}
}

func TestInitShowsTheInstallHintForAnotherPlugin(t *testing.T) {
	for _, tc := range []struct {
		name   string
		agent  string
		plugin string
	}{
		{
			name:   "another plugin of a known agent",
			agent:  "claude-code",
			plugin: "other",
		},
		{
			name:   "an agent the CLI does not know",
			agent:  "unknown-agent",
			plugin: "databricks",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			url, _ := serveCookbook(t, http.StatusOK, testCookbook(t))
			ctx := initContext(t, url)
			dir, err := installer.GlobalSkillsDir(ctx)
			require.NoError(t, err)
			require.NoError(t, installer.SaveState(dir, &installer.InstallState{
				SchemaVersion: installer.CurrentSchemaVersion,
				Skills:        map[string]string{},
				Plugins: map[string]installer.PluginRecord{
					tc.agent: {
						Marketplace: "claude-plugins-official",
						Plugin:      tc.plugin,
					},
				},
			}))

			run := runInit(t, ctx)
			require.NoError(t, run.err)
			assert.Equal(t, welcomeLine+skillInstallHint+cookbookLine, run.stdout)
		})
	}
}

// The switches that hide the skill install text in air help hide it here,
// with and without a recipe.
func TestInitHidesTheInstallHintWhenAgentFeaturesAreOff(t *testing.T) {
	for _, envVar := range []string{"DATABRICKS_CLI_DISABLE_AGENT_FEATURES", "DATABRICKS_NOT_AN_AGENT"} {
		t.Run(envVar, func(t *testing.T) {
			url, _ := serveCookbook(t, http.StatusOK, testCookbook(t))
			ctx := env.Set(initContext(t, url), envVar, "1")

			run := runInit(t, ctx)
			require.NoError(t, run.err)
			assert.Equal(t, welcomeLine+cookbookLine, run.stdout)

			run = runInit(t, ctx, "--recipe", "sft")
			require.NoError(t, run.err)
			assert.Equal(t, welcomeLine+cookbookLine+"Recipe downloaded to language-models/sft\nRun the recipe:\n  databricks air run --file language-models/sft/workload.yaml\n", run.stdout)
		})
	}
}

func TestInitWrapsIOErrorsBeforeWriting(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("permissions do not stop a directory listing on Windows")
	}
	if os.Geteuid() == 0 {
		t.Skip("root reads a directory without permissions")
	}
	url, _ := serveCookbook(t, http.StatusOK, testCookbook(t))
	ctx := initContext(t, url)
	require.NoError(t, os.Mkdir("language-models", 0o000))
	t.Cleanup(func() { _ = os.Chmod("language-models", 0o755) })

	run := runInit(t, ctx, "--recipe", "sft")
	require.Error(t, run.err)
	assert.True(t, strings.HasPrefix(run.err.Error(), `failed to write recipe "sft": `), run.err.Error())
	assert.ErrorIs(t, run.err, os.ErrPermission)
	assert.Empty(t, run.stdout)
}

func TestInitShowsTheInstallHintForOtherSkillsOrABrokenState(t *testing.T) {
	t.Run("other skills", func(t *testing.T) {
		url, _ := serveCookbook(t, http.StatusOK, testCookbook(t))
		ctx := initContext(t, url)
		dir, err := installer.GlobalSkillsDir(ctx)
		require.NoError(t, err)
		seedInstallState(t, dir, "databricks")

		run := runInit(t, ctx)
		require.NoError(t, run.err)
		assert.Equal(t, welcomeLine+skillInstallHint+cookbookLine, run.stdout)
	})

	t.Run("unreadable state", func(t *testing.T) {
		url, _ := serveCookbook(t, http.StatusOK, testCookbook(t))
		ctx := initContext(t, url)
		dir, err := installer.GlobalSkillsDir(ctx)
		require.NoError(t, err)
		require.NoError(t, os.MkdirAll(dir, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(dir, ".state.json"), []byte("{"), 0o600))

		run := runInit(t, ctx)
		require.NoError(t, run.err)
		assert.Equal(t, welcomeLine+skillInstallHint+cookbookLine, run.stdout)
	})
}

func TestInitAcceptsATrailingSlash(t *testing.T) {
	url, _ := serveCookbook(t, http.StatusOK, testCookbook(t))

	run := runInit(t, initContext(t, url), "--recipe", "language-models/sft/")
	require.NoError(t, run.err)
	assert.Equal(t, "Downloading recipe \"language-models/sft\"...\n", run.stderr)
	assert.Contains(t, run.stdout, "Recipe downloaded to language-models/sft\n")
	assert.FileExists(t, filepath.Join("language-models", "sft", "workload.yaml"))
}

func TestInitWithRecipe(t *testing.T) {
	url, requests := serveCookbook(t, http.StatusOK, testCookbook(t))

	run := runInit(t, initContext(t, url), "--recipe", "sft")
	require.NoError(t, run.err)
	assert.Equal(t, int32(1), requests.Load())
	assert.Equal(t, "Downloading recipe \"sft\"...\n", run.stderr)
	assert.Equal(t, welcomeLine+skillInstallHint+cookbookLine+`Recipe downloaded to language-models/sft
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
		{
			name: "json",
			args: []string{"--recipe", "sft", "-o", "json"},
			want: "--output json is not supported by databricks air init",
		},
		{
			name: "json without recipe",
			args: []string{"--output", "json"},
			want: "--output json is not supported by databricks air init",
		},
		{
			name: "empty recipe",
			args: []string{"--recipe", ""},
			want: "--recipe must not be empty",
		},
		{
			name: "empty recipe with equals",
			args: []string{"--recipe="},
			want: "--recipe must not be empty",
		},
		{
			name: "absolute",
			args: []string{"--recipe", "/etc"},
			want: `invalid recipe "/etc": use a recipe name or cookbook-relative path`,
		},
		{
			name: "traversal",
			args: []string{"--recipe", "../sft"},
			want: `invalid recipe "../sft": use a recipe name or cookbook-relative path`,
		},
		{
			name: "dot",
			args: []string{"--recipe", "."},
			want: `invalid recipe ".": use a recipe name or cookbook-relative path`,
		},
		{
			name: "backslash",
			args: []string{"--recipe", `language-models\sft`},
			want: `invalid recipe "language-models\\sft": use a recipe name or cookbook-relative path`,
		},
		{
			name: "two trailing slashes",
			args: []string{"--recipe", "language-models/sft//"},
			want: `invalid recipe "language-models/sft//": use a recipe name or cookbook-relative path`,
		},
		{
			name: "control",
			args: []string{"--recipe", "sft\n"},
			want: `invalid recipe "sft\n": use a recipe name or cookbook-relative path`,
		},
		{
			name: "positional",
			args: []string{"sft"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			url, requests := serveCookbook(t, http.StatusOK, testCookbook(t))

			run := runInit(t, initContext(t, url), tc.args...)
			require.Error(t, run.err)
			if tc.want != "" {
				assert.EqualError(t, run.err, tc.want)
			}
			assert.Zero(t, requests.Load())
			assert.Empty(t, run.stdout)
			entries, err := os.ReadDir(".")
			require.NoError(t, err)
			assert.Empty(t, entries)
		})
	}
}

func TestInitRecipeErrorsWriteNothing(t *testing.T) {
	for _, tc := range []struct {
		recipe string
		want   string
	}{
		{
			recipe: "nope",
			want:   `recipe "nope" was not found in the AI Runtime Cookbook`,
		},
		{
			recipe: "train",
			want:   `recipe "train" is ambiguous: audio/train, vision/train; use a cookbook-relative path`,
		},
		{
			recipe: "getting-started/ray",
			want:   `recipe "getting-started/ray" does not contain a workload.yaml`,
		},
	} {
		t.Run(tc.recipe, func(t *testing.T) {
			url, _ := serveCookbook(t, http.StatusOK, testCookbook(t))

			run := runInit(t, initContext(t, url), "--recipe", tc.recipe)
			assert.EqualError(t, run.err, tc.want)
			assert.Empty(t, run.stdout)
			entries, err := os.ReadDir(".")
			require.NoError(t, err)
			assert.Empty(t, entries)
		})
	}
}

func TestInitDestinationExists(t *testing.T) {
	url, _ := serveCookbook(t, http.StatusOK, testCookbook(t))
	ctx := initContext(t, url)
	require.NoError(t, os.MkdirAll(filepath.Join("language-models", "sft"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join("language-models", "sft", "notes.txt"), []byte("mine"), 0o644))

	run := runInit(t, ctx, "--recipe", "sft")
	assert.EqualError(t, run.err, "recipe destination already exists: language-models/sft")
	data, err := os.ReadFile(filepath.Join("language-models", "sft", "notes.txt"))
	require.NoError(t, err)
	assert.Equal(t, "mine", string(data))
	_, err = os.Stat(filepath.Join("language-models", "sft", "workload.yaml"))
	assert.ErrorIs(t, err, os.ErrNotExist)
}

func TestInitExistingParentIsKept(t *testing.T) {
	url, _ := serveCookbook(t, http.StatusOK, testCookbook(t))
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
	ctx := initContext(t, "cookbook.tar.gz")
	require.NoError(t, os.WriteFile("cookbook.tar.gz", testCookbook(t), 0o644))

	run := runInit(t, ctx, "--recipe", "sft")
	require.NoError(t, run.err)
	assert.Contains(t, run.stdout, "Recipe downloaded to language-models/sft\n")
	assert.FileExists(t, filepath.Join("language-models", "sft", "workload.yaml"))
}

func TestInitWithMissingLocalCookbook(t *testing.T) {
	run := runInit(t, initContext(t, "missing.tar.gz"), "--recipe", "sft")
	require.Error(t, run.err)
	assert.True(t, strings.HasPrefix(run.err.Error(), "failed to download the AI Runtime Cookbook: "), run.err.Error())
	assert.ErrorIs(t, run.err, os.ErrNotExist)
}

func TestInitDownloadFailure(t *testing.T) {
	t.Run("http status", func(t *testing.T) {
		url, _ := serveCookbook(t, http.StatusInternalServerError, []byte("boom"))

		run := runInit(t, initContext(t, url), "--recipe", "sft")
		assert.EqualError(t, run.err, "failed to download the AI Runtime Cookbook: HTTP 500 from "+url)
	})

	t.Run("unreachable", func(t *testing.T) {
		server := httptest.NewServer(http.NotFoundHandler())
		url := server.URL + "/cookbook.tar.gz"
		server.Close()

		run := runInit(t, initContext(t, url), "--recipe", "sft")
		require.Error(t, run.err)
		assert.True(t, strings.HasPrefix(run.err.Error(), "failed to download the AI Runtime Cookbook: "), run.err.Error())
	})

	t.Run("not a tarball", func(t *testing.T) {
		url, _ := serveCookbook(t, http.StatusOK, []byte("<html>captive portal</html>"))

		run := runInit(t, initContext(t, url), "--recipe", "sft")
		require.Error(t, run.err)
		assert.True(t, strings.HasPrefix(run.err.Error(), "failed to download the AI Runtime Cookbook: "), run.err.Error())
	})
}

func TestInitWriteFailureRemovesCreatedDirectories(t *testing.T) {
	// The second copy of a file cannot be created, as files are never
	// overwritten.
	url, _ := serveCookbook(t, http.StatusOK, buildCookbookTarball(t,
		tarFile("group/sft/workload.yaml", "command: a\n"),
		tarFile("group/sft/workload.yaml", "command: b\n"),
	))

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
		{
			name:     "include outside the recipe",
			workload: rayWorkload("ray_bootstrap.sh", "data"),
			want:     []string{"getting-started/ray/ray_bootstrap.sh"},
		},
		{
			name:     "project_root prefix",
			workload: "code_source:\n  root_path: project_root/..\n  include_paths: [ray_bootstrap.sh]\n",
			want:     []string{"getting-started/ray/ray_bootstrap.sh"},
		},
		{
			name:     "legacy snapshot block",
			workload: "code_source:\n  snapshot:\n    root_path: ..\n    include_paths: [ray_bootstrap.sh]\n",
			want:     []string{"getting-started/ray/ray_bootstrap.sh"},
		},
		{
			name:     "whole root without include_paths",
			workload: rayWorkload(),
			want: []string{
				"getting-started/ray",
				"getting-started/ray/README.md",
				"getting-started/ray/ray_bootstrap.sh",
				"getting-started/ray/train",
				"getting-started/ray/train/train.py",
				"getting-started/ray/train/workload.yaml",
			},
		},
		{
			name:     "a pattern selects the whole root",
			workload: rayWorkload("'*.sh'"),
			want: []string{
				"getting-started/ray",
				"getting-started/ray/README.md",
				"getting-started/ray/ray_bootstrap.sh",
				"getting-started/ray/train",
				"getting-started/ray/train/train.py",
				"getting-started/ray/train/workload.yaml",
			},
		},
		{
			name:     "root inside the recipe",
			workload: "code_source:\n  root_path: .\n",
		},
		{
			name:     "no code_source",
			workload: "command: python hello.py\n",
		},
		{
			name:     "malformed yaml",
			workload: "code_source: [\n",
		},
		// air run rejects these itself; the recipe is copied on its own.
		{
			name:     "include with traversal",
			workload: "code_source:\n  root_path: ..\n  include_paths: [../x]\n",
		},
		{
			name:     "environment variable root",
			workload: "code_source:\n  root_path: $HOME/ray\n",
		},
		{
			name:     "absolute root",
			workload: "code_source:\n  root_path: /ray\n",
		},
		{
			name:     "home root",
			workload: "code_source:\n  root_path: ~/ray\n",
		},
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
		assert.EqualError(t, err, `recipe "sft" uses a code_source root_path outside the AI Runtime Cookbook`)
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

	run := runInit(t, initContext(t, url), "--recipe", "data")
	require.NoError(t, run.err)
	assert.FileExists(t, filepath.Join("getting-started", "ray", "README.md"))
	assert.FileExists(t, filepath.Join("getting-started", "ray", "train", "train.py"))
	assert.NoDirExists(t, "language-models")
}

func TestInitSharesIdenticalSupportFiles(t *testing.T) {
	url, _ := serveCookbook(t, http.StatusOK, rayCookbook(t))
	ctx := initContext(t, url)

	require.NoError(t, runInit(t, ctx, "--recipe", "data").err)
	run := runInit(t, ctx, "--recipe", "train")
	require.NoError(t, run.err)
	assert.FileExists(t, filepath.Join("getting-started", "ray", "train", "train.py"))
	data, err := os.ReadFile(filepath.Join("getting-started", "ray", "ray_bootstrap.sh"))
	require.NoError(t, err)
	assert.Equal(t, "#!/bin/sh\n", string(data))
}

func TestInitDifferingSupportFileFailsBeforeWriting(t *testing.T) {
	url, _ := serveCookbook(t, http.StatusOK, rayCookbook(t))
	ctx := initContext(t, url)
	require.NoError(t, os.MkdirAll(filepath.Join("getting-started", "ray"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join("getting-started", "ray", "ray_bootstrap.sh"), []byte("mine\n"), 0o644))

	run := runInit(t, ctx, "--recipe", "data")
	assert.EqualError(t, run.err, "recipe destination already exists: getting-started/ray/ray_bootstrap.sh")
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
	ctx := initContext(t, url)
	// The group directory exists, so the support file must be removed itself.
	require.NoError(t, os.Mkdir("group", 0o755))

	run := runInit(t, ctx, "--recipe", "sft")
	require.Error(t, run.err)
	entries, err := os.ReadDir("group")
	require.NoError(t, err)
	assert.Empty(t, entries)
}

// A recipe directly below the cookbook's top with root_path ".." packages the
// whole cookbook.
func TestRecipeSupportPathsRootAtCookbookTop(t *testing.T) {
	archive := readTestArchive(t, buildCookbookTarball(t,
		tarFile("README.md", "cookbook\n"),
		tarFile("sft/workload.yaml", "code_source:\n  root_path: ..\n"),
		tarFile("shared/util.py", "x = 1\n"),
	))
	got, err := archive.recipeSupportPaths("sft", "sft")
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"README.md", "shared/util.py"}, slices.Collect(maps.Keys(got)))
}

func TestRecipeSupportPathsIgnoresOversizedWorkload(t *testing.T) {
	workload := rayWorkload("ray_bootstrap.sh", "data") + "#" + strings.Repeat("x", maxRecipeWorkloadBytes) + "\n"
	archive := readTestArchive(t, rayCookbookWithData(t, workload))
	got, err := archive.recipeSupportPaths("data", "getting-started/ray/data")
	require.NoError(t, err)
	assert.Empty(t, got)
}

func TestCheckRecipeSizeCapsTheFilesToWrite(t *testing.T) {
	archive := &cookbookArchive{entries: []cookbookEntry{
		{
			path:     "group/sft/workload.yaml",
			typeflag: tar.TypeReg,
			size:     maxRecipeBytes,
		},
		{
			path:     "group/bootstrap.sh",
			typeflag: tar.TypeReg,
			size:     1,
		},
		{
			path:     "group/other/big.bin",
			typeflag: tar.TypeReg,
			size:     maxRecipeBytes,
		},
	}}
	recipe := &pendingRecipe{archive: archive, name: "sft", dir: "group/sft"}
	assert.NoError(t, checkRecipeSize(recipe))

	recipe.support = map[string]bool{"group/bootstrap.sh": true}
	assert.EqualError(t, checkRecipeSize(recipe), `failed to write recipe "sft": the recipe is larger than 100 MiB`)

	// A shared file that is already there is not written again.
	recipe.unchanged = map[string]bool{"group/bootstrap.sh": true}
	assert.NoError(t, checkRecipeSize(recipe))
}

func TestInitSameSizeSupportFileWithOtherContentFails(t *testing.T) {
	url, _ := serveCookbook(t, http.StatusOK, rayCookbook(t))
	ctx := initContext(t, url)
	require.NoError(t, os.MkdirAll(filepath.Join("getting-started", "ray"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join("getting-started", "ray", "ray_bootstrap.sh"), []byte("#!/bin/xx\n"), 0o644))

	run := runInit(t, ctx, "--recipe", "data")
	assert.EqualError(t, run.err, "recipe destination already exists: getting-started/ray/ray_bootstrap.sh")
}

func TestInitDestinationParentIsAFile(t *testing.T) {
	url, _ := serveCookbook(t, http.StatusOK, testCookbook(t))
	ctx := initContext(t, url)
	require.NoError(t, os.WriteFile("language-models", []byte("mine"), 0o644))

	run := runInit(t, ctx, "--recipe", "sft")
	assert.EqualError(t, run.err, "recipe destination already exists: language-models")
}

func TestInitSupportParentIsAFile(t *testing.T) {
	url, _ := serveCookbook(t, http.StatusOK, rayCookbook(t))
	ctx := initContext(t, url)
	require.NoError(t, os.MkdirAll("getting-started", 0o755))
	require.NoError(t, os.WriteFile(filepath.Join("getting-started", "ray"), []byte("mine"), 0o644))

	run := runInit(t, ctx, "--recipe", "data")
	assert.EqualError(t, run.err, "recipe destination already exists: getting-started/ray")
}

func TestInitDestinationParentIsASymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("creating a symlink needs extra privileges on Windows")
	}
	url, _ := serveCookbook(t, http.StatusOK, testCookbook(t))
	outside := t.TempDir()
	ctx := initContext(t, url)
	require.NoError(t, os.Symlink(outside, "language-models"))

	run := runInit(t, ctx, "--recipe", "sft")
	assert.EqualError(t, run.err, "recipe destination already exists: language-models")
	entries, err := os.ReadDir(outside)
	require.NoError(t, err)
	assert.Empty(t, entries)
}

// A symlink that appears after the checks cannot lead the write out of the
// working directory either.
func TestWriteRecipeDoesNotFollowSymlinksOut(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("creating a symlink needs extra privileges on Windows")
	}
	dest := t.TempDir()
	outside := t.TempDir()
	archive := readTestArchive(t, testCookbook(t))
	recipe := &pendingRecipe{archive: archive, name: "sft", dir: "language-models/sft", destRoot: dest}
	require.NoError(t, os.Symlink(outside, filepath.Join(dest, "language-models")))

	err := recipe.write()
	require.Error(t, err)
	assert.True(t, strings.HasPrefix(err.Error(), `failed to write recipe "sft": `), err.Error())
	entries, err := os.ReadDir(outside)
	require.NoError(t, err)
	assert.Empty(t, entries)
}
