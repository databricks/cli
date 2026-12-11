package agents

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/telemetry"
	"github.com/databricks/cli/libs/telemetry/protos"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// contextualManifest maps bundle to one skill, a more specific path under it to
// another, and jobs to two skills, so it covers each resolution outcome.
const contextualManifest = `{"version": "1.0.0", "skills": {
	"databricks-dabs": {"version": "1.0.0", "description": "Bundles.", "files": ["SKILL.md"], "commands": ["bundle"]},
	"databricks-dabs-bind": {"version": "1.0.0", "description": "Binding.", "files": ["SKILL.md"], "commands": ["bundle deployment bind"]},
	"databricks-jobs": {"version": "1.0.0", "description": "Jobs.", "files": ["SKILL.md"], "commands": ["jobs"]},
	"databricks-lakeflow": {"version": "1.0.0", "description": "Pipelines and jobs.", "files": ["SKILL.md"], "commands": ["jobs", "pipelines"]}}}`

// withContextualSkills turns the skills preview, hints and the contextual
// switch on, with the catalog read from dir.
func withContextualSkills(ctx context.Context, dir string) context.Context {
	ctx = env.Set(ctx, "DATABRICKS_SKILLS_DIR", dir)
	ctx = env.Set(ctx, "DATABRICKS_SKILLS_PREVIEW", "1")
	ctx = env.Set(ctx, "DATABRICKS_SKILLS_HINTS", "1")
	return env.Set(ctx, "DATABRICKS_SKILLS_HINTS_CONTEXTUAL", "1")
}

// contextualHintOutput runs MaybeHint on the command at path as Claude Code,
// with the contextual hint on. override, when set, replaces one variable
// (empty value unsets it).
func contextualHintOutput(t *testing.T, path string, override ...string) (string, []protos.AitoolsHintKind) {
	t.Helper()
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(contextualManifest), 0o644))

	setClaudeAgent(t)
	ctx, stderr := claudeCtx(t, t.TempDir())
	ctx = telemetry.WithNewLogger(ctx)
	ctx = withContextualSkills(ctx, dir)
	if len(override) == 2 {
		ctx = env.Set(ctx, override[0], override[1])
	}
	runHint(ctx, commandAt(path), noPluginRecorded)
	return stderr.String(), hintKinds(t, ctx)
}

// contextualCatalog is the catalog a session's first hint carries for
// contextualManifest.
const contextualCatalog = `You MUST read and follow the skill that matches your TASK (not only this command). Read one with: databricks skills read <name>
  databricks-dabs — Bundles. (commands: bundle)
  databricks-dabs-bind — Binding. (commands: bundle deployment bind)
  databricks-jobs — Jobs. (commands: jobs)
  databricks-lakeflow — Pipelines and jobs. (commands: jobs, pipelines)`

// firstHint is the text of a session's first hint for contextualManifest: the
// line, then the catalog.
func firstHint(line string) string {
	return line + "\n" + contextualCatalog + "\n"
}

// mustRead is the MUST line that names one skill of contextualManifest, with
// the skill's teaser.
func mustRead(name, teaser string) string {
	return mustOneHint + "databricks skills read " + name + " (" + teaser + ")"
}

func TestMaybeHint_ContextualNamesTheReadCommand(t *testing.T) {
	skillsList := []protos.AitoolsHintKind{protos.AitoolsHintKindSkillsListText}
	for _, tc := range []struct {
		name string
		path string
		want string
	}{
		{
			name: "mapped group",
			path: "bundle",
			want: firstHint(mustRead("databricks-dabs", "Bundles.")),
		},
		{
			name: "leaf inherits its group",
			path: "bundle deploy",
			want: firstHint(mustRead("databricks-dabs", "Bundles.")),
		},
		{
			name: "more specific mapping wins",
			path: "bundle deployment bind",
			want: firstHint(mustRead("databricks-dabs-bind", "Binding.")),
		},
		{
			name: "unmapped command gets the generic MUST line",
			path: "clusters list",
			want: firstHint(mustGenericHint),
		},
		{
			name: "ambiguous group names both skills",
			path: "jobs list",
			want: firstHint(fmt.Sprintf(mustManyHint, "databricks skills read databricks-jobs (Jobs.); databricks skills read databricks-lakeflow (Pipelines and jobs.)")),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, kinds := contextualHintOutput(t, tc.path)
			assert.Equal(t, tc.want, got)
			// Only the text differs from the generic arm.
			assert.Equal(t, skillsList, kinds)
		})
	}
}

func TestMaybeHint_ContextualSwitchOffLeavesTheGenericLine(t *testing.T) {
	for _, value := range []string{"", "0", "false", "maybe"} {
		t.Run("value "+value, func(t *testing.T) {
			got, kinds := contextualHintOutput(t, "bundle deploy", "DATABRICKS_SKILLS_HINTS_CONTEXTUAL", value)
			assert.Equal(t, skillsHintText+"\n", got)
			assert.Equal(t, []protos.AitoolsHintKind{protos.AitoolsHintKindSkillsListText}, kinds)
		})
	}
}

func TestMaybeHint_ContextualNeedsSkillHints(t *testing.T) {
	// With skill hints off the switch has no effect: the install text prints.
	for _, off := range []string{"DATABRICKS_SKILLS_PREVIEW", "DATABRICKS_SKILLS_HINTS"} {
		t.Run(off+" unset", func(t *testing.T) {
			got, kinds := contextualHintOutput(t, "bundle deploy", off, "")
			assert.Equal(t, hintText+"\n", got)
			assert.Equal(t, []protos.AitoolsHintKind{protos.AitoolsHintKindInstallText}, kinds)
		})
	}
}

func TestMaybeHint_ContextualKeepsTheOptOutsAndExemptions(t *testing.T) {
	for _, tc := range []struct {
		name string
		path string
		key  string
	}{
		{
			name: "not an agent",
			path: "bundle deploy",
			key:  "DATABRICKS_NOT_AN_AGENT",
		},
		{
			name: "agent features disabled",
			path: "bundle deploy",
			key:  "DATABRICKS_CLI_DISABLE_AGENT_FEATURES",
		},
		{
			name: "credential helper",
			path: "auth token",
			key:  "",
		},
		{
			name: "docker credential helper",
			path: "auth docker token",
			key:  "",
		},
		{
			name: "self exec",
			path: "bundle deploy",
			key:  "DATABRICKS_CLI_SELF_EXEC",
		},
		{
			name: "skills command",
			path: "skills read",
			key:  "",
		},
		{
			name: "hint exempt command",
			path: "version",
			key:  "",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var override []string
			if tc.key != "" {
				override = []string{tc.key, "1"}
			}
			got, kinds := contextualHintOutput(t, tc.path, override...)
			assert.Empty(t, got)
			assert.Empty(t, kinds)
		})
	}
}

func TestMaybeHint_ContextualNoOutputStreamStaysSilent(t *testing.T) {
	// A bare context has no output stream, so nothing prints and nothing is logged.
	setClaudeAgent(t)
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(contextualManifest), 0o644))
	ctx := env.WithUserHomeDir(t.Context(), t.TempDir())
	ctx = telemetry.WithNewLogger(ctx)
	ctx = withContextualSkills(ctx, dir)
	runHint(ctx, commandAt("bundle deploy"), noPluginRecorded)
	assert.Empty(t, hintKinds(t, ctx))
}

func TestMaybeHint_ContextualHintAgainForANewSkill(t *testing.T) {
	// A command for a skill the session was not hinted yet gets the hint again;
	// a command for a skill it was already hinted about stays silent.
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(contextualManifest), 0o644))
	setClaudeAgent(t)
	ctx, stderr := claudeCtx(t, t.TempDir())
	ctx = env.Set(ctx, "CLAUDE_CODE_SESSION_ID", "session-1")
	ctx = withContextualSkills(ctx, dir)
	runHint(ctx, commandAt("bundle deploy"), noPluginRecorded)
	assert.Equal(t, firstHint(mustRead("databricks-dabs", "Bundles.")), stderr.String())
	stderr.Reset()
	runHint(ctx, commandAt("bundle deployment bind"), noPluginRecorded)
	assert.Equal(t, mustRead("databricks-dabs-bind", "Binding.")+"\n", stderr.String())
	stderr.Reset()
	runHint(ctx, commandAt("bundle deploy"), noPluginRecorded)
	assert.Empty(t, stderr.String())
}

func TestMaybeHint_ContextualHintPrintsAfterTheDeferredAutoInstallCheck(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(contextualManifest), 0o644))
	setClaudeAgent(t)
	setInstallsFor(t, true)
	ctx, stderr := claudeCtx(t, t.TempDir())
	ctx = telemetry.WithNewLogger(ctx)
	ctx = withContextualSkills(ctx, dir)
	deferred := MaybeHint(ctx, commandAt("bundle deploy"), noPluginRecorded)
	require.NotNil(t, deferred)
	assert.Empty(t, stderr.String())
	deferred(false)
	assert.Equal(t, firstHint(mustRead("databricks-dabs", "Bundles.")), stderr.String())
}

// A probe names no skill, so its generic line must not use up the throttle that
// keeps the next command's skill read from printing.
func TestMaybeHint_ContextualProbeKeepsTheSkillReadForTheNextCommand(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(contextualManifest), 0o644))
	setClaudeAgent(t)
	ctx, stderr := claudeCtx(t, t.TempDir())
	ctx = telemetry.WithNewLogger(ctx)
	ctx = env.Set(ctx, "CLAUDE_CODE_SESSION_ID", "session-1")
	ctx = withContextualSkills(ctx, dir)

	runHint(ctx, commandAt("current-user me"), noPluginRecorded)
	assert.Equal(t, firstHint(mustGenericHint), stderr.String())
	stderr.Reset()

	// The probe's line has its own marker, so a second probe stays silent.
	runHint(ctx, commandAt("current-user me"), noPluginRecorded)
	assert.Empty(t, stderr.String())

	runHint(ctx, commandAt("bundle deploy"), noPluginRecorded)
	assert.Equal(t, mustRead("databricks-dabs", "Bundles.")+"\n", stderr.String())
	stderr.Reset()

	// The skill read is now the shared marker, so the command after it is silent.
	runHint(ctx, commandAt("bundle deploy"), noPluginRecorded)
	assert.Empty(t, stderr.String())
}

// A probe's line and the skill read of the next command form one native event
// window: a later native-only print in the same hour logs no second event.
func TestMaybeHint_ContextualProbeAndSkillReadShareOneNativeEventWindow(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(contextualManifest), 0o644))
	setClaudeAgent(t)
	home, cacheDir := t.TempDir(), t.TempDir()

	ctx1, stderr1 := sessionCtx(t, home, cacheDir, true)
	ctx1 = withContextualSkills(ctx1, dir)
	runHint(ctx1, commandAt("current-user me"), noPluginRecorded)
	assert.Equal(t, wantNativeHint+"\n"+firstHint(mustGenericHint), stderr1.String())
	assert.Equal(t, []protos.AitoolsHintKind{
		protos.AitoolsHintKindClaudeCodeNative,
		protos.AitoolsHintKindSkillsListText,
	}, hintKinds(t, ctx1))

	// The next command: the native line is still throttled, and the skill read
	// prints with no event of its own.
	ctx2, stderr2 := sessionCtx(t, home, cacheDir, true)
	ctx2 = withContextualSkills(ctx2, dir)
	runHint(ctx2, commandAt("bundle deploy"), noPluginRecorded)
	assert.Equal(t, mustRead("databricks-dabs", "Bundles.")+"\n", stderr2.String())
	assert.Equal(t, []protos.AitoolsHintKind{protos.AitoolsHintKindSkillsListText}, hintKinds(t, ctx2))

	// Past the native TTL but inside the hour: only the native line prints, and
	// it logs no second event.
	ageHintMarkers(t, cacheDir, nativeHintThrottle, nativeHintThrottle.ttl+time.Minute)
	ctx3, stderr3 := sessionCtx(t, home, cacheDir, true)
	ctx3 = withContextualSkills(ctx3, dir)
	runHint(ctx3, commandAt("bundle deploy"), noPluginRecorded)
	assert.Equal(t, wantNativeHint+"\n", stderr3.String())
	assert.Empty(t, hintKinds(t, ctx3))
}
