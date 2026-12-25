package build

import (
	"errors"
	"iter"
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

const (
	openAPIMarker = ".codegen/_openapi_sha"
	sdkGoMarker   = ".codegen/_last_sha"
	climodMarker  = ".codegen/climod/" + sdkGoMarker

	sdkUpdateHint = "Align databricks-sdk-go and the sdk-go modules in go.mod, " +
		"then regenerate climod with ./task generate-clijson. " +
		"See .agents/skills/bump-sdk/SKILL.md."
)

type goSDK struct {
	modulePath string
	marker     string
}

var (
	// Genkit records the OpenAPI input in _openapi_sha in both the classic
	// SDK and the CLI. The modular SDK records its input in _last_sha.
	classicSDK = goSDK{
		modulePath: "github.com/databricks/databricks-sdk-go",
		marker:     openAPIMarker,
	}
	modularSDK = goSDK{
		modulePath: "github.com/databricks/sdk-go",
		marker:     sdkGoMarker,
	}
)

func readUniverseSHA(t *testing.T, marker string) string {
	t.Helper()
	b, err := os.ReadFile("../../" + marker)
	require.NoError(t, err)
	return strings.TrimSpace(string(b))
}

// Both CLI markers must name the same Universe commit, and go.mod must pin a
// classic SDK release from that commit. Upgrade the SDK before generating the
// CLI because generated assets such as the bundle schema depend on the SDK.
func TestConsistentDatabricksSdkVersion(t *testing.T) {
	t.Parallel()
	openAPI := readUniverseSHA(t, openAPIMarker)
	climod := readUniverseSHA(t, climodMarker)
	require.Equalf(t, openAPI, climod,
		"Go SDKs must use the same Universe commit: %s is %s, %s is %s. "+sdkUpdateHint,
		openAPIMarker, openAPI, climodMarker, climod)
	classicSDK.checkVersions(t, openAPI)
}

// All sdk-go modules in go.mod must match a single release from the Universe
// commit used to generate the modular commands.
func TestConsistentSdkGoVersions(t *testing.T) {
	t.Parallel()
	modularSDK.checkVersions(t, readUniverseSHA(t, climodMarker))
}

func (sdk goSDK) checkVersions(t *testing.T, universeSHA string) {
	b, err := os.ReadFile("../../go.mod")
	require.NoError(t, err)
	modFile, err := modfile.Parse("../../go.mod", b, nil)
	require.NoError(t, err)
	var modules []module.Version
	for _, r := range modFile.Require {
		if r.Mod.Path == sdk.modulePath ||
			strings.HasPrefix(r.Mod.Path, sdk.modulePath+"/") {
			modules = append(modules, r.Mod)
		}
	}
	require.NotEmpty(t, modules, "go.mod must require %s", sdk.modulePath)

	repo := t.TempDir()
	// A single-branch clone writes thousands of loose tag refs on Windows.
	// Select main for the walk but let Git pack the tags during the clone.
	runGit(t, "", "clone", "--quiet", "--filter=blob:none", "--no-checkout",
		"--branch", "main", "https://"+sdk.modulePath, repo)

	// Hand-written fixes can produce several releases from one Universe commit.
	// All modules must match a single release, usually the newest one.
	var newest string
	var versions map[string]string
	for release := range sdk.releases(t, repo, universeSHA) {
		candidate := sdk.releaseVersions(t, repo, release)
		if matchesRelease(candidate, modules) {
			return
		}
		if newest == "" {
			newest, versions = release, candidate
		}
	}
	require.NotEmptyf(t, newest, "no %s release on main has %s at Universe commit %s",
		path.Base(sdk.modulePath), sdk.marker, universeSHA)
	for _, m := range modules {
		assert.Equalf(t, versions[m.Path], m.Version,
			"%s must match release %.7s from Universe commit %s. "+sdkUpdateHint,
			m.Path, newest, universeSHA)
	}
}

// releases yields matching first-parent releases newest first, so a match
// avoids running ls-tree on the rest of the history.
func (sdk goSDK) releases(t *testing.T, repo, universeSHA string) iter.Seq[string] {
	// Both SDKs write the SHA without a newline. Comparing blob IDs avoids
	// fetching marker contents from a blobless clone.
	markerFile := filepath.Join(t.TempDir(), "marker")
	require.NoError(t, os.WriteFile(markerFile, []byte(universeSHA), 0o600))
	blob := runGit(t, repo, "hash-object", "--no-filters", markerFile)

	tagged := strings.Fields(runGit(t, repo, "rev-list", "--no-walk", "--tags"))
	history := runGit(t, repo, "rev-list", "--first-parent", "HEAD")
	return func(yield func(string) bool) {
		for commit := range strings.FieldsSeq(history) {
			if !slices.Contains(tagged, commit) {
				continue
			}
			// Releases from before the marker existed don't have it, so ls-tree prints nothing.
			id := runGit(t, repo, "ls-tree", "--object-only", commit, sdk.marker)
			if id == blob && sdk.hasReleaseTag(t, repo, commit) && !yield(commit) {
				return
			}
		}
	}
}

// A release merges before it is tagged. Only a stable tag marks it as published.
func (sdk goSDK) hasReleaseTag(t *testing.T, repo, commit string) bool {
	for tag := range strings.FieldsSeq(runGit(t, repo, "tag", "--points-at", commit)) {
		if _, _, ok := sdk.tagVersion(tag); ok {
			return true
		}
	}
	return false
}

func TestConsistentSdkReleasesRequireMarkerAndReleaseTag(t *testing.T) {
	// The developer's git config, such as tag.gpgSign, would otherwise apply to the
	// fixture's commit and tags.
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	repo := t.TempDir()
	runGit(t, repo, "init", "--quiet")
	// Different values expose a lookup that reads the other SDK's marker.
	codegen := filepath.Join(repo, ".codegen")
	require.NoError(t, os.MkdirAll(codegen, 0o755))
	modular := filepath.Join(codegen, "_last_sha")
	classic := filepath.Join(codegen, "_openapi_sha")
	require.NoError(t, os.WriteFile(modular, []byte("abc123"), 0o600))
	require.NoError(t, os.WriteFile(classic, []byte("def456"), 0o600))
	runGit(t, repo, "add", ".")
	runGit(t, repo, "-c", "user.name=Test", "-c", "user.email=test@example.test",
		"commit", "--quiet", "-m", "release")
	runGit(t, repo, "tag", "postgres/v0.23.0-rc.1")
	assert.Empty(t, slices.Collect(modularSDK.releases(t, repo, "abc123")))

	runGit(t, repo, "tag", "postgres/v0.23.0")
	runGit(t, repo, "tag", "v0.215.0")
	head := strings.TrimSpace(runGit(t, repo, "rev-parse", "HEAD"))
	assert.Equal(t, []string{head},
		slices.Collect(modularSDK.releases(t, repo, "abc123")))
	assert.Equal(t, []string{head},
		slices.Collect(classicSDK.releases(t, repo, "def456")))
	assert.Empty(t, slices.Collect(classicSDK.releases(t, repo, "abc123")))
}

// matchesRelease reports whether every required module matches one SDK release.
func matchesRelease(versions map[string]string, modules []module.Version) bool {
	for _, m := range modules {
		if versions[m.Path] != m.Version {
			return false
		}
	}
	return true
}

// releaseVersions returns the highest stable tag reachable from commit for each
// module path. Go uses vX.Y.Z tags at the root and <dir>/vX.Y.Z for submodules.
// The clone has the tag refs, so this fetches no blobs.
func (sdk goSDK) releaseVersions(t *testing.T, repo, commit string) map[string]string {
	versions := map[string]string{}
	for tag := range strings.FieldsSeq(runGit(t, repo, "tag", "--merged", commit)) {
		modulePath, version, ok := sdk.tagVersion(tag)
		if ok && semver.Compare(version, versions[modulePath]) > 0 {
			versions[modulePath] = version
		}
	}
	return versions
}

// tagVersion returns the module path and version for a stable release tag of
// this SDK, or ok false for any other tag.
func (sdk goSDK) tagVersion(tag string) (modulePath, version string, ok bool) {
	dir, version := path.Split(tag)
	// Only the classic SDK publishes its module at the repository root.
	if (dir == "") != (sdk == classicSDK) {
		return "", "", false
	}
	// A prerelease, such as a release candidate, would otherwise replace the module's
	// latest release.
	if !semver.IsValid(version) || semver.Prerelease(version) != "" {
		return "", "", false
	}
	modulePath = path.Join(sdk.modulePath, dir)
	// As Go does, take the tags of a module at major version 2 or higher from its
	// directory without the /vN suffix of its module path.
	if major := semver.Major(version); major != "v0" && major != "v1" {
		modulePath += "/" + major
	}
	return modulePath, version, true
}

func TestConsistentClassicSDKTagVersion(t *testing.T) {
	modulePath, version, ok := classicSDK.tagVersion("v0.215.0")
	require.True(t, ok)
	assert.Equal(t, "github.com/databricks/databricks-sdk-go", modulePath)
	assert.Equal(t, "v0.215.0", version)

	_, _, ok = classicSDK.tagVersion("auth/v0.7.0")
	assert.False(t, ok)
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
			name: "root module",
			tag:  "v0.215.0",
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
			modulePath, version, ok := modularSDK.tagVersion(tc.tag)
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
