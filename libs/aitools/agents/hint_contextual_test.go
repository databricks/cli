package agents

import (
	"context"
	"testing"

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

func TestMaybeHint_SkillsHintsKeepProbesExempt(t *testing.T) {
	for _, hints := range []string{"0", "1"} {
		t.Run("hints="+hints, func(t *testing.T) {
			setClaudeAgent(t)
			for _, path := range []string{"current-user me", "auth profiles"} {
				t.Run(path, func(t *testing.T) {
					ctx, stderr := sessionCtx(t, t.TempDir(), t.TempDir(), true)
					ctx = env.Set(ctx, "DATABRICKS_SKILLS_PREVIEW", "1")
					ctx = env.Set(ctx, "DATABRICKS_SKILLS_HINTS", hints)
					require.Equal(t, wantNativeHint, claudeNativeHintLine(ctx))
					runHint(ctx, commandAt(path), noPluginRecorded)
					assert.Empty(t, stderr.String())
					assert.Empty(t, hintKinds(t, ctx))
				})
			}
		})
	}
}

func TestMaybeHint_SkillsHintsKeepClaudePerCommandFallback(t *testing.T) {
	for _, hints := range []string{"0", "1"} {
		t.Run("hints="+hints, func(t *testing.T) {
			setClaudeAgent(t)
			ctx, stderr := sessionCtx(t, t.TempDir(), t.TempDir(), true)
			ctx = env.Set(ctx, "DATABRICKS_SKILLS_PREVIEW", "1")
			ctx = env.Set(ctx, "DATABRICKS_SKILLS_HINTS", hints)
			ctx = env.Set(ctx, claudeSessionEnv, "")
			for range 2 {
				runHint(ctx, regularCmd(), noPluginRecorded)
			}
			assert.Equal(t, (wantNativeHint+"\n"+hintText+"\n")+(wantNativeHint+"\n"+hintText+"\n"), stderr.String())
			assert.Equal(t, []protos.AitoolsHintKind{
				protos.AitoolsHintKindClaudeCodeNative, protos.AitoolsHintKindInstallText,
				protos.AitoolsHintKindClaudeCodeNative, protos.AitoolsHintKindInstallText,
			}, hintKinds(t, ctx))
		})
	}
}
