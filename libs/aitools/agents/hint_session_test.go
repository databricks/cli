package agents

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/databricks/cli/libs/env"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// hintSessionManifest maps one group to each of alpha, beta and gamma, and a
// group with four skills, which gets the generic line. zeta maps the catalogs
// probe.
const hintSessionManifest = `{"version": "1.0.0", "skills": {
	"alpha": {"version": "1.0.0", "description": "Skill alpha.", "files": ["SKILL.md"], "commands": ["jobs"]},
	"beta": {"version": "1.0.0", "description": "Skill beta.", "files": ["SKILL.md"], "commands": ["pipelines"]},
	"gamma": {"version": "1.0.0", "description": "Skill gamma.", "files": ["SKILL.md"], "commands": ["clusters"]},
	"zeta": {"version": "1.0.0", "description": "Skill zeta.", "files": ["SKILL.md"], "commands": ["catalogs"]},
	"many-1": {"version": "1.0.0", "description": "Skill many.", "files": ["SKILL.md"], "commands": ["many"]},
	"many-2": {"version": "1.0.0", "description": "Skill many.", "files": ["SKILL.md"], "commands": ["many"]},
	"many-3": {"version": "1.0.0", "description": "Skill many.", "files": ["SKILL.md"], "commands": ["many"]},
	"many-4": {"version": "1.0.0", "description": "Skill many.", "files": ["SKILL.md"], "commands": ["many"]}}}`

// genericSkillsLine is the MUST line for a command that maps to no skill.
const genericSkillsLine = mustGenericHint + "\n"

// readSkillLine is the MUST line that names one skill of hintSessionManifest.
func readSkillLine(name string) string {
	return mustOneHint + "databricks skills read " + name + " (Skill " + name + ".)\n"
}

// hintSessionEnv returns a Claude Code context for session with skills hints on
// and the catalog read from dir. Contexts of one test share home and cacheDir,
// so they share the session records.
func hintSessionEnv(t *testing.T, dir, home, cacheDir, session string) (context.Context, *bytes.Buffer) {
	ctx, stderr := sessionCtx(t, home, cacheDir, false)
	ctx = env.Set(ctx, claudeSessionEnv, session)
	return withContextualSkills(ctx, dir), stderr
}

// hintAfter runs MaybeHint on cmd and the hint it defers, as the root command
// does once cmd has ended, failed or not.
func hintAfter(ctx context.Context, cmd *cobra.Command, failed bool) {
	if deferred := MaybeHint(ctx, cmd, noPluginRecorded); deferred != nil {
		deferred(failed)
	}
}

func TestSessionRecordDue(t *testing.T) {
	for _, tc := range []struct {
		name   string
		record sessionRecord
		named  []string
		failed bool
		want   bool
	}{
		{
			name: "first command of the session",
			want: true,
		},
		{
			name:   "first command of the session, with a failure",
			failed: true,
			want:   true,
		},
		{
			name:   "a skill already hinted",
			record: sessionRecord{Count: 1, Skills: []string{"alpha"}},
			named:  []string{"alpha"},
		},
		{
			name:   "a skill not hinted yet",
			record: sessionRecord{Count: 1, Skills: []string{"alpha"}},
			named:  []string{"beta"},
			want:   true,
		},
		{
			name:   "one skill of several is not hinted yet",
			record: sessionRecord{Count: 1, Skills: []string{"alpha"}},
			named:  []string{"alpha", "beta"},
			want:   true,
		},
		{
			name:   "first failure of a streak",
			record: sessionRecord{Count: 1, Skills: []string{"alpha"}},
			named:  []string{"alpha"},
			failed: true,
			want:   true,
		},
		{
			name:   "failure that continues a streak",
			record: sessionRecord{Count: 2, Skills: []string{"alpha"}, Failing: true},
			named:  []string{"alpha"},
			failed: true,
		},
		{
			name:   "the session hint limit",
			record: sessionRecord{Count: sessionHintMax, Skills: []string{"alpha"}},
			named:  []string{"beta"},
			failed: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, tc.record.due(tc.named, tc.failed))
		})
	}
}

func TestSessionRecordNext(t *testing.T) {
	before := sessionRecord{Count: 1, Skills: []string{"alpha"}}

	// A command that prints the hint counts it and names its skills. The record
	// it started from is not changed, so a durable write can compare the two.
	after := before.next([]string{"beta"}, true, true)
	assert.Equal(t, sessionRecord{Count: 2, Skills: []string{"alpha", "beta"}, Failing: true}, after)
	assert.Equal(t, sessionRecord{Count: 1, Skills: []string{"alpha"}}, before)

	// A command that prints nothing still records whether it failed.
	assert.Equal(t, sessionRecord{Count: 1, Skills: []string{"alpha"}, Failing: true}, before.next([]string{"alpha"}, true, false))
}

func TestMaybeHint_SkillsHintAgainAfterAFailure(t *testing.T) {
	setClaudeAgent(t)
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(hintSessionManifest), 0o644))
	home, cacheDir := t.TempDir(), t.TempDir()
	ctx, stderr := hintSessionEnv(t, dir, home, cacheDir, "session-1")

	for _, step := range []struct {
		name   string
		failed bool
		want   string
	}{
		{name: "first command prints", want: readSkillLine("alpha")},
		{name: "success prints nothing", want: ""},
		{name: "first failure prints", failed: true, want: readSkillLine("alpha")},
		{name: "the next failure of the streak prints nothing", failed: true, want: ""},
		{name: "a success ends the streak and prints nothing", want: ""},
		{name: "a new failure prints again", failed: true, want: readSkillLine("alpha")},
	} {
		t.Run(step.name, func(t *testing.T) {
			stderr.Reset()
			hintAfter(ctx, commandAt("jobs list"), step.failed)
			assert.Equal(t, step.want, stderr.String())
		})
	}
}

func TestMaybeHint_SkillsHintAtMostSessionHintMax(t *testing.T) {
	setClaudeAgent(t)
	dir := t.TempDir()
	// One skill per group, so each command is a new skill for the session.
	var entries []string
	for i := range sessionHintMax + 1 {
		entries = append(entries, fmt.Sprintf(`"s%d": {"version": "1.0.0", "description": "Skill s%d.", "files": ["SKILL.md"], "commands": ["g%d"]}`, i, i, i))
	}
	require.NoError(t, os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(`{"version": "1.0.0", "skills": {`+strings.Join(entries, ",")+`}}`), 0o644))
	home, cacheDir := t.TempDir(), t.TempDir()
	ctx, stderr := hintSessionEnv(t, dir, home, cacheDir, "session-1")

	var printed []string
	for i := range sessionHintMax + 1 {
		stderr.Reset()
		hintAfter(ctx, commandAt(fmt.Sprintf("g%d list", i)), false)
		if stderr.Len() > 0 {
			printed = append(printed, stderr.String())
		}
	}
	assert.Len(t, printed, sessionHintMax, "no hint past the session limit")
}

func TestMaybeHint_ProbeNeverNamesItsSkill(t *testing.T) {
	setClaudeAgent(t)
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(hintSessionManifest), 0o644))
	home, cacheDir := t.TempDir(), t.TempDir()
	ctx, stderr := hintSessionEnv(t, dir, home, cacheDir, "session-1")

	// The probe maps to zeta, but a probe names none of its skills: the line is
	// generic, and a second probe is silent.
	hintAfter(ctx, commandAt("catalogs list"), false)
	assert.Equal(t, genericSkillsLine, stderr.String())
	stderr.Reset()
	hintAfter(ctx, commandAt("catalogs get"), false)
	assert.Empty(t, stderr.String())

	// The real command that follows names its own skill.
	hintAfter(ctx, commandAt("jobs list"), false)
	assert.Equal(t, readSkillLine("alpha"), stderr.String())
}

func TestMaybeHint_ManySkillsGetTheGenericLine(t *testing.T) {
	setClaudeAgent(t)
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(hintSessionManifest), 0o644))
	home, cacheDir := t.TempDir(), t.TempDir()
	ctx, stderr := hintSessionEnv(t, dir, home, cacheDir, "session-1")

	// Four skills map the group: the hint cannot name them all, so it gets the
	// generic line.
	hintAfter(ctx, commandAt("many list"), false)
	assert.Equal(t, genericSkillsLine, stderr.String())
}

func TestMaybeHint_SkillsHintPerSession(t *testing.T) {
	setClaudeAgent(t)
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(hintSessionManifest), 0o644))
	home, cacheDir := t.TempDir(), t.TempDir()

	ctx1, stderr1 := hintSessionEnv(t, dir, home, cacheDir, "session-1")
	hintAfter(ctx1, commandAt("jobs list"), false)
	assert.Equal(t, readSkillLine("alpha"), stderr1.String())

	// Another session gets its own first hint, though the cache is shared.
	ctx2, stderr2 := hintSessionEnv(t, dir, home, cacheDir, "session-2")
	hintAfter(ctx2, commandAt("jobs list"), false)
	assert.Equal(t, readSkillLine("alpha"), stderr2.String())
}

func TestSkillsText(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(hintSessionManifest), 0o644))
	base := env.Set(t.Context(), "DATABRICKS_SKILLS_DIR", dir)
	base = env.Set(base, "DATABRICKS_SKILLS_PREVIEW", "1")
	base = env.Set(base, "DATABRICKS_SKILLS_HINTS", "1")
	control := env.Set(base, "DATABRICKS_SKILLS_HINTS_CONTEXTUAL", "0")

	for _, tc := range []struct {
		name      string
		ctx       context.Context
		named     []string
		wantText  string
		wantNames []string
	}{
		{
			name:      "control arm keeps the generic skills list line and counts the command's skills",
			ctx:       control,
			named:     []string{"alpha"},
			wantText:  skillsHintText,
			wantNames: []string{"alpha"},
		},
		{
			name:     "no skill maps: the MUST line tells the agent to list them",
			ctx:      base,
			wantText: mustGenericHint,
		},
		{
			name:      "one skill: the MUST line names its read command and teaser",
			ctx:       base,
			named:     []string{"alpha"},
			wantText:  mustOneHint + "databricks skills read alpha (Skill alpha.)",
			wantNames: []string{"alpha"},
		},
		{
			name:  "several skills: the MUST line lists each one",
			ctx:   base,
			named: []string{"alpha", "beta"},
			wantText: fmt.Sprintf(mustManyHint,
				"databricks skills read alpha (Skill alpha.); databricks skills read beta (Skill beta.)"),
			wantNames: []string{"alpha", "beta"},
		},
		{
			name:      "a name the catalog does not list is left out",
			ctx:       base,
			named:     []string{"ghost", "gamma"},
			wantText:  mustOneHint + "databricks skills read gamma (Skill gamma.)",
			wantNames: []string{"gamma"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text, names := skillsText(tc.ctx, tc.named)
			assert.Equal(t, tc.wantText, text)
			assert.Equal(t, tc.wantNames, names)
		})
	}
}
