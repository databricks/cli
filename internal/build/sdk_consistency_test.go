package build

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/databricks/cli/libs/process"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/mod/modfile"
	"golang.org/x/mod/module"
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
		if matchesSdkGoRelease(t, repo, release, modules) {
			return
		}
	}
	newest := releases[0]
	for _, m := range modules {
		assert.Equal(t, sdkGoReleaseVersion(t, repo, newest, m.Path), m.Version, "%s must match sdk-go release %s, the newest cut from the Universe commit in .codegen/climod/.codegen/_last_sha; please update them together", m.Path, newest[:7])
	}
}

// findSdkGoReleases returns the tagged commits on sdk-go's main branch whose
// .codegen/_last_sha is universeSHA, newest first. A release merges before it's tagged, so
// only a tagged commit is published.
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
		if strings.TrimSpace(runGit(t, repo, "ls-tree", "--object-only", commit, ".codegen/_last_sha")) == markerBlob {
			releases = append(releases, commit)
		}
	}
	return releases
}

// matchesSdkGoRelease reports whether every module in modules is at its version in the
// sdk-go release at commit.
func matchesSdkGoRelease(t *testing.T, repo, commit string, modules []module.Version) bool {
	for _, m := range modules {
		if sdkGoReleaseVersion(t, repo, commit, m.Path) != m.Version {
			return false
		}
	}
	return true
}

// sdkGoReleaseVersion returns the version of the sdk-go module modulePath in the release at
// commit, or "" when the release has no such module. A release records each module's
// version, changed or not, as the first release heading of the module's CHANGELOG.md.
func sdkGoReleaseVersion(t *testing.T, repo, commit, modulePath string) string {
	changelog := strings.TrimPrefix(modulePath, sdkGoModulePrefix) + "/CHANGELOG.md"
	if strings.TrimSpace(runGit(t, repo, "ls-tree", "--object-only", commit, changelog)) == "" {
		return ""
	}
	_, heading, found := strings.Cut(runGit(t, repo, "show", commit+":"+changelog), "## Release ")
	require.True(t, found, "%s has no release at %s", changelog, commit)
	return strings.Fields(heading)[0]
}

// runGit runs git in dir and returns its standard output. When git fails, the test fails
// with git's standard error.
func runGit(t *testing.T, dir string, args ...string) string {
	out, err := process.Background(t.Context(), append([]string{"git"}, args...), process.WithDir(dir))
	stderr := ""
	if processErr, ok := errors.AsType[*process.ProcessError](err); ok {
		stderr = processErr.Stderr
	}
	require.NoError(t, err, stderr)
	return out
}
