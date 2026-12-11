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
	"alpha": {"version": "1.0.0", "description": "Alpha.", "files": ["SKILL.md"], "commands": ["jobs"]},
	"beta": {"version": "1.0.0", "description": "Beta.", "files": ["SKILL.md"], "commands": ["pipelines"]},
	"gamma": {"version": "1.0.0", "description": "Gamma.", "files": ["SKILL.md"], "commands": ["clusters"]},
	"zeta": {"version": "1.0.0", "description": "Zeta.", "files": ["SKILL.md"], "commands": ["catalogs"]},
	"many-1": {"version": "1.0.0", "description": "Many.", "files": ["SKILL.md"], "commands": ["many"]},
	"many-2": {"version": "1.0.0", "description": "Many.", "files": ["SKILL.md"], "commands": ["many"]},
	"many-3": {"version": "1.0.0", "description": "Many.", "files": ["SKILL.md"], "commands": ["many"]},
	"many-4": {"version": "1.0.0", "description": "Many.", "files": ["SKILL.md"], "commands": ["many"]}}}`

const genericSkillsLine = skillsHintText + "\n"

func readSkillLine(name string) string {
	return fmt.Sprintf(skillsReadHintFormat, name) + "\n"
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
		entries = append(entries, fmt.Sprintf(`"s%d": {"version": "1.0.0", "description": "S.", "files": ["SKILL.md"], "commands": ["g%d"]}`, i, i))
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
