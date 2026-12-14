package skills

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// withCompatManifest makes ResolveRelease read a cached compatibility manifest
// with entry as its only entry, with no DATABRICKS_SKILLS_REF pin, and restores
// LatestSkillsReleaseRefFn after the test, which may replace it.
func withCompatManifest(t *testing.T, entry string) {
	t.Helper()
	t.Setenv("DATABRICKS_SKILLS_REF", "")
	cacheDir := t.TempDir()
	t.Setenv("DATABRICKS_CACHE_DIR", cacheDir)
	require.NoError(t, os.WriteFile(filepath.Join(cacheDir, "compat-manifest.json"), []byte(`{"0.0.0": `+entry+`}`), 0o644))
	prev := LatestSkillsReleaseRefFn
	t.Cleanup(func() { LatestSkillsReleaseRefFn = prev })
}

func TestWithLatestReleaseMemoLooksUpOnce(t *testing.T) {
	withCompatManifest(t, `{"appkit": "0.24.0", "skills": "1.0.0", "use_latest": true}`)
	lookups := 0
	LatestSkillsReleaseRefFn = func(context.Context) (string, error) {
		lookups++
		return "", errors.New("HTTP 403")
	}

	ctx := WithLatestReleaseMemo(t.Context())
	assert.Same(t, ctx, WithLatestReleaseMemo(ctx), "a context with a memo keeps it")
	// A failed lookup is remembered too, so an unreachable host costs one
	// timeout per command. The installed release still applies per call.
	rel, err := ResolveRelease(ctx, "v1.5.0", true)
	require.NoError(t, err)
	assert.Equal(t, "v1.5.0", rel.Ref)
	rel, err = ResolveRelease(ctx, "", true)
	require.NoError(t, err)
	assert.Equal(t, "v1.0.0", rel.Ref)
	assert.Equal(t, 1, lookups)

	_, err = ResolveRelease(t.Context(), "", true)
	require.NoError(t, err)
	assert.Equal(t, 2, lookups, "without a memo each call looks the release up")
}

// Only a release that the latest-release lookup resolved is the latest one.
func TestResolveReleaseLatest(t *testing.T) {
	for _, tc := range []struct {
		name, entry, installed string
		want                   Release
	}{
		{name: "tracking latest", entry: `{"appkit": "0.24.0", "skills": "1.0.0", "use_latest": true}`, want: Release{Ref: "v2.0.0", Latest: true}},
		{name: "a pin", entry: `{"appkit": "0.24.0", "skills": "1.0.0"}`, want: Release{Ref: "v1.0.0", Pinned: true}},
		{name: "a pin older than the installation", entry: `{"appkit": "0.24.0", "skills": "1.0.0"}`, installed: "v1.5.0", want: Release{Ref: "v1.5.0"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			withCompatManifest(t, tc.entry)
			LatestSkillsReleaseRefFn = func(context.Context) (string, error) {
				return "v2.0.0", nil
			}
			rel, err := ResolveRelease(t.Context(), tc.installed, true)
			require.NoError(t, err)
			assert.Equal(t, tc.want, rel)
		})
	}
}
