package agents

import (
	"context"
	"testing"
	"time"

	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/telemetry/protos"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// withContextualSkills turns the skills preview, hints and the contextual
// switch on, with the catalog read from dir.
func withContextualSkills(ctx context.Context, dir string) context.Context {
	ctx = env.Set(ctx, "DATABRICKS_SKILLS_DIR", dir)
	ctx = env.Set(ctx, "DATABRICKS_SKILLS_PREVIEW", "1")
	ctx = env.Set(ctx, "DATABRICKS_SKILLS_HINTS", "1")
	return env.Set(ctx, "DATABRICKS_SKILLS_HINTS_CONTEXTUAL", "1")
}

func TestMaybeHint_SkillsPreviewProducesNoText(t *testing.T) {
	for _, contextual := range []string{"", "0", "1"} {
		t.Run("contextual="+contextual, func(t *testing.T) {
			setClaudeAgent(t)
			for _, path := range []string{"current-user me", "auth profiles", "skills list", "skills search"} {
				t.Run(path, func(t *testing.T) {
					ctx, stderr := sessionCtx(t, t.TempDir(), t.TempDir(), true)
					ctx = env.Set(ctx, "DATABRICKS_SKILLS_PREVIEW", "1")
					ctx = env.Set(ctx, "DATABRICKS_SKILLS_HINTS", "1")
					ctx = env.Set(ctx, "DATABRICKS_SKILLS_HINTS_CONTEXTUAL", contextual)
					require.Equal(t, wantNativeHint, claudeNativeHintLine(ctx))
					runHint(ctx, commandAt(path), noPluginRecorded)
					assert.Empty(t, stderr.String())
					assert.Empty(t, hintKinds(t, ctx))
				})
			}
		})
	}
}

func TestMaybeHint_SkillsPreviewKeepsNativeInstallHint(t *testing.T) {
	setClaudeAgent(t)
	home, cacheDir := t.TempDir(), t.TempDir()
	ctx, stderr := sessionCtx(t, home, cacheDir, true)
	ctx = withContextualSkills(ctx, "")
	for _, path := range []string{"current-user me", "auth profiles"} {
		runHint(ctx, commandAt(path), noPluginRecorded)
		assert.Empty(t, stderr.String())
		assert.Empty(t, hintKinds(t, ctx))
	}

	runHint(ctx, regularCmd(), noPluginRecorded)
	assert.Equal(t, wantNativeHint+"\n", stderr.String())
	assert.Equal(t, []protos.AitoolsHintKind{protos.AitoolsHintKindClaudeCodeNative}, hintKinds(t, ctx))

	ctx, stderr = sessionCtx(t, home, cacheDir, true)
	ctx = withContextualSkills(ctx, "")
	runHint(ctx, regularCmd(), noPluginRecorded)
	assert.Empty(t, stderr.String())
	assert.Empty(t, hintKinds(t, ctx))

	ageHintMarkers(t, cacheDir, nativeHintThrottle, nativeHintThrottle.ttl+time.Minute)
	ctx, stderr = sessionCtx(t, home, cacheDir, true)
	ctx = withContextualSkills(ctx, "")
	runHint(ctx, regularCmd(), noPluginRecorded)
	assert.Equal(t, wantNativeHint+"\n", stderr.String())
	assert.Empty(t, hintKinds(t, ctx))
}
