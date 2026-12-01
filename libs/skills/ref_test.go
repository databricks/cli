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

func TestWithLatestReleaseMemoLooksUpOnce(t *testing.T) {
	t.Setenv("DATABRICKS_SKILLS_REF", "")
	cacheDir := t.TempDir()
	t.Setenv("DATABRICKS_CACHE_DIR", cacheDir)
	manifest := `{"0.0.0": {"appkit": "0.24.0", "skills": "1.0.0", "use_latest": true}}`
	require.NoError(t, os.WriteFile(filepath.Join(cacheDir, "compat-manifest.json"), []byte(manifest), 0o644))
	prev := LatestSkillsReleaseRefFn
	t.Cleanup(func() { LatestSkillsReleaseRefFn = prev })
	lookups := 0
	LatestSkillsReleaseRefFn = func(context.Context) (string, error) {
		lookups++
		return "", errors.New("HTTP 403")
	}

	ctx := WithLatestReleaseMemo(t.Context())
	assert.Equal(t, ctx, WithLatestReleaseMemo(ctx), "a context with a memo keeps it")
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
