package build

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/databricks/cli/libs/process"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/mod/modfile"
	"golang.org/x/mod/module"
	"golang.org/x/mod/semver"
)

// This test ensures that the OpenAPI SHA the CLI is being generated from matches
// the OpenAPI SHA of the Go SDK version used in the CLI. We should always upgrade
// the Go SDK version before generating the CLI because downstream generated assets
// like the bundle schema depend on the Go SDK itself.
func TestConsistentDatabricksSdkVersion(t *testing.T) {
	// Read the go.mod file
	b, err := os.ReadFile("../../go.mod")
	require.NoError(t, err)

	// Parse the go.mod file to get the databricks-sdk version
	modFile, err := modfile.Parse("../../go.mod", b, nil)
	require.NoError(t, err)

	modulePath := "github.com/databricks/databricks-sdk-go"
	var version string
	for _, r := range modFile.Require {
		if r.Mod.Path == modulePath {
			version = r.Mod.Version
		}
	}
	require.NotEmpty(t, version)

	// Read the OpenAPI SHA from the Go SDK at the version tag.
	url := fmt.Sprintf("https://raw.githubusercontent.com/databricks/databricks-sdk-go/%s/.codegen/_last_sha", version)
	resp, err := http.Get(url) //nolint:gosec
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)

	sdkSha, err := io.ReadAll(resp.Body)
	require.NoError(t, err)

	cliSha, err := os.ReadFile("../../.codegen/_openapi_sha")
	require.NoError(t, err)

	assert.Equal(t, strings.TrimSpace(string(cliSha)), strings.TrimSpace(string(sdkSha)), "please update the SDK version before generating the CLI")
}

const sdkGoModulePrefix = "github.com/databricks/sdk-go/"

// This test ensures that the sdk-go modules the CLI requires are all at their versions in
// one sdk-go release cut from the Universe commit that .codegen/climod/.codegen/_last_sha
// names, the commit .codegen/climod/ was generated from. The Go SDK update keeps them
// aligned, so that .codegen/climod/ describes the sdk-go the CLI builds with.
func TestConsistentSdkGoVersions(t *testing.T) {
	marker, err := os.ReadFile("../../.codegen/climod/.codegen/_last_sha")
	require.NoError(t, err)
	universeSHA := strings.TrimSpace(string(marker))

	b, err := os.ReadFile("../../go.mod")
	require.NoError(t, err)
	modFile, err := modfile.Parse("../../go.mod", b, nil)
	require.NoError(t, err)
	var modules []module.Version
	for _, r := range modFile.Require {
		if strings.HasPrefix(r.Mod.Path, sdkGoModulePrefix) {
			modules = append(modules, r.Mod)
		}
	}

	repo := t.TempDir()
	runGit(t, "", "clone", "--quiet", "--filter=blob:none", "--no-checkout", "https://github.com/databricks/sdk-go", repo)
	releases := findSdkGoReleases(t, repo, universeSHA)
	require.NotEmpty(t, releases, "no sdk-go release was cut from the Universe commit %s in .codegen/climod/.codegen/_last_sha", universeSHA)

	// sdk-go can tag a later release from the same Universe commit, such as for a fix to a
	// hand-written module, so go.mod may match any of them, as long as all its sdk-go
	// modules match the same release.
	for _, release := range releases {
		if matchesSdkGoRelease(sdkGoReleaseVersions(t, repo, release), modules) {
			return
		}
	}
	newest := sdkGoReleaseVersions(t, repo, releases[0])
	for _, m := range modules {
		assert.Equal(t, newest[m.Path], m.Version, "%s must match sdk-go release %s, the newest cut from the Universe commit in .codegen/climod/.codegen/_last_sha; please update them together", m.Path, releases[0][:7])
	}
}

// findSdkGoReleases returns the commits on sdk-go's main branch that carry a module
// release tag and whose .codegen/_last_sha is universeSHA, newest first. A release merges
// before it's tagged, so only a tagged commit is published.
func findSdkGoReleases(t *testing.T, repo, universeSHA string) []string {
	// sdk-go writes the marker as the SHA alone, with no newline. Comparing blob IDs reads
	// each release's marker from the trees that the blobless clone has, without fetching its
	// blob.
	markerFile := filepath.Join(t.TempDir(), "_last_sha")
	require.NoError(t, os.WriteFile(markerFile, []byte(universeSHA), 0o600))
	markerBlob := strings.TrimSpace(runGit(t, repo, "hash-object", "--no-filters", markerFile))

	tagged := strings.Fields(runGit(t, repo, "rev-list", "--no-walk", "--tags"))
	var releases []string
	for commit := range strings.FieldsSeq(runGit(t, repo, "rev-list", "--first-parent", "HEAD")) {
		if !slices.Contains(tagged, commit) {
			continue
		}
		// Releases from before the marker existed don't have it, so ls-tree prints nothing.
		if strings.TrimSpace(runGit(t, repo, "ls-tree", "--object-only", commit, ".codegen/_last_sha")) == markerBlob && tagsSdkGoRelease(t, repo, commit) {
			releases = append(releases, commit)
		}
	}
	return releases
}

// tagsSdkGoRelease reports whether commit carries a module release tag. A commit tagged
// only with prereleases, such as dev builds, is no release.
func tagsSdkGoRelease(t *testing.T, repo, commit string) bool {
	for tag := range strings.FieldsSeq(runGit(t, repo, "tag", "--points-at", commit)) {
		if _, _, ok := sdkGoTagVersion(tag); ok {
			return true
		}
	}
	return false
}

func TestConsistentSdkGoReleasesNeedAReleaseTag(t *testing.T) {
	// The developer's git config, such as tag.gpgSign, would otherwise apply to the
	// fixture's commit and tags.
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	repo := t.TempDir()
	runGit(t, repo, "init", "--quiet")
	marker := filepath.Join(repo, ".codegen", "_last_sha")
	require.NoError(t, os.MkdirAll(filepath.Dir(marker), 0o755))
	require.NoError(t, os.WriteFile(marker, []byte("abc123"), 0o600))
	runGit(t, repo, "add", ".")
	runGit(t, repo, "-c", "user.name=Test", "-c", "user.email=test@example.test", "commit", "--quiet", "-m", "release")
	runGit(t, repo, "tag", "postgres/v0.23.0-rc.1")
	assert.Empty(t, findSdkGoReleases(t, repo, "abc123"))

	runGit(t, repo, "tag", "postgres/v0.23.0")
	head := strings.TrimSpace(runGit(t, repo, "rev-parse", "HEAD"))
	assert.Equal(t, []string{head}, findSdkGoReleases(t, repo, "abc123"))
}

// matchesSdkGoRelease reports whether every module in modules is at its version in
// versions.
func matchesSdkGoRelease(versions map[string]string, modules []module.Version) bool {
	for _, m := range modules {
		if versions[m.Path] != m.Version {
			return false
		}
	}
	return true
}

// sdkGoReleaseVersions returns the version of each sdk-go module in the release at
// commit, keyed by module path. Go resolves a module's versions by its <dir>/vX.Y.Z tags,
// so the version is the highest release tag of the module that commit reaches. The tags
// are refs in the clone, so this fetches no blobs.
func sdkGoReleaseVersions(t *testing.T, repo, commit string) map[string]string {
	versions := map[string]string{}
	for tag := range strings.FieldsSeq(runGit(t, repo, "tag", "--merged", commit)) {
		modulePath, version, ok := sdkGoTagVersion(tag)
		if ok && semver.Compare(version, versions[modulePath]) > 0 {
			versions[modulePath] = version
		}
	}
	return versions
}

// sdkGoTagVersion returns the module path and release version that an sdk-go tag names,
// or ok false for a tag that names no release.
func sdkGoTagVersion(tag string) (modulePath, version string, ok bool) {
	dir, version := path.Split(tag)
	// A prerelease, such as a release candidate, would otherwise replace the module's
	// latest release.
	if !semver.IsValid(version) || semver.Prerelease(version) != "" {
		return "", "", false
	}
	modulePath = sdkGoModulePrefix + strings.TrimSuffix(dir, "/")
	// As Go does, take the tags of a module at major version 2 or higher from its
	// directory without the /vN suffix of its module path.
	if major := semver.Major(version); major != "v0" && major != "v1" {
		modulePath += "/" + major
	}
	return modulePath, version, true
}

func TestConsistentSdkGoTagVersion(t *testing.T) {
	tests := []struct {
		name       string
		tag        string
		modulePath string
		version    string
		ok         bool
	}{
		{
			name:       "release",
			tag:        "clusterpolicies/v0.16.0",
			modulePath: "github.com/databricks/sdk-go/clusterpolicies",
			version:    "v0.16.0",
			ok:         true,
		},
		{
			name:       "nested module",
			tag:        "uc/credentials/v0.13.0",
			modulePath: "github.com/databricks/sdk-go/uc/credentials",
			version:    "v0.13.0",
			ok:         true,
		},
		{
			name:       "major version 2",
			tag:        "clusters/v2.0.0",
			modulePath: "github.com/databricks/sdk-go/clusters/v2",
			version:    "v2.0.0",
			ok:         true,
		},
		{
			name: "release candidate",
			tag:  "postgres/v0.23.0-rc.1",
		},
		{
			name: "dev build",
			tag:  "auth/v0.0.0-dev",
		},
		{
			name: "not a version",
			tag:  "clusters/latest",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			modulePath, version, ok := sdkGoTagVersion(tc.tag)
			assert.Equal(t, tc.ok, ok)
			assert.Equal(t, tc.modulePath, modulePath)
			assert.Equal(t, tc.version, version)
		})
	}
}

// runGit runs git in dir and returns its standard output. When git fails, the test fails
// with git's standard error.
func runGit(t *testing.T, dir string, args ...string) string {
	opts := []process.ExecOption{process.WithDir(dir)}
	// A git hook sets these to its own repository, which git would then use instead of
	// dir, so drop them as isolateGit in libs/git/clone_test.go does.
	for _, key := range []string{
		"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE",
		"GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_COMMON_DIR",
	} {
		opts = append(opts, process.WithoutEnv(key))
	}
	out, err := process.Background(t.Context(), append([]string{"git"}, args...), opts...)
	stderr := ""
	if processErr, ok := errors.AsType[*process.ProcessError](err); ok {
		stderr = processErr.Stderr
	}
	require.NoError(t, err, stderr)
	return out
}
