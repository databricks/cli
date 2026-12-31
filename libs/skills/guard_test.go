package skills

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/databricks/cli/internal/testutil"
	"github.com/databricks/cli/libs/clicompat"
	"github.com/databricks/cli/libs/env"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Only a true value turns DATABRICKS_CLI_DISABLE_AGENT_FEATURES on. Unset, false
// and an invalid value leave the feature as its own switches set it.
func TestAgentFeaturesDisabled(t *testing.T) {
	cases := []struct {
		name  string
		value string
		want  bool
	}{
		{name: "unset", value: "", want: false},
		{name: "true", value: "true", want: true},
		{name: "one", value: "1", want: true},
		{name: "false", value: "false", want: false},
		{name: "invalid", value: "maybe", want: false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ctx := env.Set(t.Context(), AgentFeaturesDisabledEnv, c.value)
			assert.Equal(t, c.want, AgentFeaturesDisabled(ctx))
		})
	}
}

func TestAgentFeaturesDisabledOverridesSkillHints(t *testing.T) {
	cases := []struct {
		name     string
		disabled string
		want     bool
	}{
		{name: "unset", want: true},
		{name: "true", disabled: "true", want: false},
		{name: "one", disabled: "1", want: false},
		{name: "false", disabled: "false", want: true},
		{name: "invalid", disabled: "maybe", want: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ctx := env.Set(t.Context(), AgentFeaturesDisabledEnv, c.disabled)
			ctx = env.Set(ctx, "DATABRICKS_SKILLS_HINTS", "1")
			assert.Equal(t, c.want, Enabled(ctx))
			assert.Equal(t, c.want, HintsEnabled(ctx))
			assert.Equal(t, c.want, HintsEnabled(WithHintsMemo(ctx)))
		})
	}
}

// One entry applies to every CLI version, so the tests do not depend on which
// version the test binary reports.
const (
	entryOn  = `{"0.1.0": {"appkit": "0.84.0", "skills": "0.2.30", "skills_hints": true}}`
	entryOff = `{"0.1.0": {"appkit": "0.84.0", "skills": "0.2.30"}}`
)

// A cache refresh in the middle of a run, such as the auto-install after the
// command, must not change HintsEnabled for that run. A run without the memo
// still reads the refreshed cache.
func TestHintsEnabledOncePerRun(t *testing.T) {
	testutil.CleanupEnvironment(t)
	ctx := t.Context()
	writeCachedManifest(t, ctx, entryOn, time.Now())

	run := WithHintsMemo(ctx)
	require.True(t, HintsEnabled(run))

	writeCachedManifest(t, ctx, entryOff, time.Now())
	assert.True(t, HintsEnabled(run), "a cache refresh changed HintsEnabled within one run")
	assert.False(t, HintsEnabled(ctx), "without the memo, HintsEnabled reads the refreshed cache")

	nextRun := WithHintsMemo(ctx)
	assert.False(t, HintsEnabled(nextRun), "a new run reads the refreshed cache")
}

// The memo does not reach past the global agent switch: with skills off, hints
// stay off whatever the cache says, memo or not.
func TestHintsEnabledOncePerRunSkillsOff(t *testing.T) {
	testutil.CleanupEnvironment(t)
	ctx := env.Set(t.Context(), AgentFeaturesDisabledEnv, "1")
	writeCachedManifest(t, ctx, entryOn, time.Now())

	assert.False(t, HintsEnabled(WithHintsMemo(ctx)))
}

func TestHintsEnabled(t *testing.T) {
	cases := []struct {
		name     string
		disabled bool
		hints    string
		hintsSet bool
		manifest string // written to the local cache; empty means no cache file
		stale    bool
		want     bool
	}{
		{name: "hints unset, no cache", want: false},
		{name: "skills disabled, hints on", disabled: true, hints: "true", hintsSet: true, want: false},
		{name: "skills disabled, entry on", disabled: true, manifest: entryOn, want: false},
		{name: "skills disabled, hints on, entry on", disabled: true, hints: "true", hintsSet: true, manifest: entryOn, want: false},
		{name: "hints false", hints: "false", hintsSet: true, want: false},
		{name: "hints invalid", hints: "maybe", hintsSet: true, want: false},
		{name: "hints empty, entry on", hints: "", hintsSet: true, manifest: entryOn, want: false},
		{name: "hints true, no cache", hints: "true", hintsSet: true, want: true},
		{name: "hints one", hints: "1", hintsSet: true, want: true},
		{name: "entry on", manifest: entryOn, want: true},
		{name: "entry on, stale cache ignored", manifest: entryOn, stale: true, want: false},
		{name: "entry without the field", manifest: entryOff, want: false},
		{name: "env false over entry on", hints: "false", hintsSet: true, manifest: entryOn, want: false},
		{name: "env invalid over entry on", hints: "maybe", hintsSet: true, manifest: entryOn, want: false},
		{name: "env true over entry without the field", hints: "true", hintsSet: true, manifest: entryOff, want: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			testutil.CleanupEnvironment(t)
			ctx := t.Context()
			if c.disabled {
				ctx = env.Set(ctx, AgentFeaturesDisabledEnv, "1")
			}
			if c.hintsSet {
				ctx = env.Set(ctx, "DATABRICKS_SKILLS_HINTS", c.hints)
			}
			if c.manifest != "" {
				modTime := time.Now()
				if c.stale {
					modTime = modTime.Add(-2 * time.Hour)
				}
				writeCachedManifest(t, ctx, c.manifest, modTime)
			}
			assert.Equal(t, c.want, HintsEnabled(ctx))
		})
	}
}

// writeCachedManifest writes manifest to the local manifest cache that
// libs/clicompat reads, with the given mod time.
func writeCachedManifest(t *testing.T, ctx context.Context, manifest string, modTime time.Time) {
	t.Helper()
	path := clicompat.LocalManifestPath(ctx)
	testutil.WriteFile(t, path, manifest)
	require.NoError(t, os.Chtimes(path, modTime, modTime))
}

func TestContextualHintEnabled(t *testing.T) {
	for _, tc := range []struct {
		name  string
		hints string
		set   bool
		value string
		want  bool
	}{
		{
			name:  "unset is on",
			hints: "1",
			want:  true,
		},
		{
			name:  "true is on",
			hints: "1",
			set:   true,
			value: "1",
			want:  true,
		},
		{
			name:  "false is off",
			hints: "1",
			set:   true,
			value: "0",
			want:  false,
		},
		{
			name:  "empty is off",
			hints: "1",
			set:   true,
			value: "",
			want:  false,
		},
		{
			name:  "invalid is off",
			hints: "1",
			set:   true,
			value: "maybe",
			want:  false,
		},
		{
			name:  "hints off is off",
			hints: "0",
			set:   true,
			value: "1",
			want:  false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := env.Set(t.Context(), "DATABRICKS_SKILLS_HINTS", tc.hints)
			if tc.set {
				ctx = env.Set(ctx, contextualHintEnv, tc.value)
			}
			assert.Equal(t, tc.want, ContextualHintEnabled(ctx))
		})
	}
}
