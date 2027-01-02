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
	require.NoError(t, os.WriteFile(filepath.Join(cacheDir, "compat-manifest.v2.json"), []byte(`{"0.0.0": `+entry+`}`), 0o644))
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

// LatestReleaseLookedUp reports what a lookup in the context resolved, and
// never looks the release up itself.
func TestLatestReleaseLookedUp(t *testing.T) {
	for _, tc := range []struct {
		name, entry string
		lookupErr   error
		want        string
	}{
		{name: "tracking latest", entry: `{"appkit": "0.24.0", "skills": "1.0.0", "use_latest": true}`, want: "v2.0.0"},
		{name: "a failed lookup", entry: `{"appkit": "0.24.0", "skills": "1.0.0", "use_latest": true}`, lookupErr: errors.New("HTTP 403")},
		{name: "a pin", entry: `{"appkit": "0.24.0", "skills": "1.0.0"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			withCompatManifest(t, tc.entry)
			lookups := 0
			LatestSkillsReleaseRefFn = func(context.Context) (string, error) {
				lookups++
				return "v2.0.0", tc.lookupErr
			}
			ctx := WithLatestReleaseMemo(t.Context())
			assert.Empty(t, LatestReleaseLookedUp(ctx), "before a lookup")
			_, err := ResolveRelease(ctx, "", true)
			require.NoError(t, err)
			assert.Equal(t, tc.want, LatestReleaseLookedUp(ctx))
			assert.LessOrEqual(t, lookups, 1)
		})
	}
	assert.Empty(t, LatestReleaseLookedUp(t.Context()), "without a memo")
}
