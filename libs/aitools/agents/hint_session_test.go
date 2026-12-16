package agents

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/libs/env"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// hintSessionManifest maps one group to each of alpha, beta and gamma, and a
// group with four skills, which falls back to the group footer. zeta maps the catalogs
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

// hintSessionCatalog is the catalog a session's first help page carries for
// hintSessionManifest.
const hintSessionCatalog = `You MUST read and follow the skill that matches your TASK (not only this command). Read one with: databricks skills read <name>
  alpha — Skill alpha. (commands: jobs)
  beta — Skill beta. (commands: pipelines)
  gamma — Skill gamma. (commands: clusters)
  many-1 — Skill many. (commands: many)
  many-2 — Skill many. (commands: many)
  many-3 — Skill many. (commands: many)
  many-4 — Skill many. (commands: many)
  zeta — Skill zeta. (commands: catalogs)`

// hintSessionEnv returns a Claude Code context for session with skills hints on
// and the catalog read from dir. Contexts of one test share home and cacheDir,
// so they share the session records.
func hintSessionEnv(t *testing.T, dir, home, cacheDir, session string) (context.Context, *bytes.Buffer) {
	ctx, stderr := sessionCtx(t, home, cacheDir, false)
	ctx = env.Set(ctx, claudeSessionEnv, session)
	return withContextualSkills(ctx, dir), stderr
}

func mustOne(name string) string {
	return mustOneHint + "databricks skills read " + name + " (Skill " + name + ".)"
}

func TestSkillsHelp(t *testing.T) {
	setClaudeAgent(t)
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(hintSessionManifest), 0o644))
	ctx, _ := hintSessionEnv(t, dir, t.TempDir(), t.TempDir(), "session-1")

	// The first help page adds the catalog to stderr; the footer on stdout is the MUST line alone.
	footer, stderr, ok := SkillsHelp(ctx, commandAt("jobs list"))
	require.True(t, ok)
	assert.Equal(t, mustOne("alpha"), footer)
	assert.Equal(t, mustOne("alpha")+"\n"+hintSessionCatalog, stderr)

	// A later page is the MUST line alone; an unmapped command gets the generic line.
	footer, stderr, ok = SkillsHelp(ctx, commandAt("pipelines list"))
	require.True(t, ok)
	assert.Equal(t, mustOne("beta"), footer)
	assert.Equal(t, mustOne("beta"), stderr)
	footer, _, ok = SkillsHelp(ctx, commandAt("auth profiles"))
	require.True(t, ok)
	assert.Equal(t, mustGenericHint, footer)

	// A probe's help does not name its mapped skill.
	_, _, ok = SkillsHelp(ctx, commandAt("catalogs list"))
	require.True(t, ok)
	footer, _, _ = SkillsHelp(ctx, commandAt("auth profiles"))
	assert.Equal(t, mustGenericHint, footer)

	// A command that maps more than sessionNamedMax skills gets no MUST line here:
	// the group's footer of the generic help lists them all.
	_, _, ok = SkillsHelp(ctx, commandAt("many list"))
	assert.False(t, ok, "many skills: the generic footer lists them")

	// Without contextual hints, there is no smart help.
	// A caller that is not an agent gets no agent help.
	off := env.Set(ctx, "DATABRICKS_SKILLS_HINTS_CONTEXTUAL", "0")
	footer, stderr, ok = SkillsHelp(off, commandAt("jobs list"))
	assert.False(t, ok)
	assert.Empty(t, footer)
	assert.Empty(t, stderr)
	_, _, ok = SkillsHelp(env.Set(ctx, "DATABRICKS_NOT_AN_AGENT", "1"), commandAt("jobs list"))
	assert.False(t, ok, "not an agent")
}

func TestSkillsHelpIncludesProjectRecommendations(t *testing.T) {
	setClaudeAgent(t)
	dir := t.TempDir()
	manifest := `{"version":"1.0.0","skills":{
        "alpha":{"version":"1.0.0","description":"Skill alpha.","files":["SKILL.md"],"project_files":["databricks.yml"]},
        "beta":{"version":"1.0.0","description":"Skill beta.","files":["SKILL.md"],"commands":["pipelines"]}}}`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(manifest), 0o644))
	require.NoError(t, os.WriteFile("databricks.yml", []byte("bundle: {}"), 0o644))
	ctx, _ := hintSessionEnv(t, dir, t.TempDir(), t.TempDir(), "session-1")
	footer, stderr, ok := SkillsHelp(ctx, commandAt("pipelines list"))
	require.True(t, ok)
	assert.Equal(t, "Coding agent: you MUST read and follow ALL of: databricks skills read beta (Skill beta.); databricks skills read alpha (Skill alpha.) before you continue or finish.", footer)
	assert.Contains(t, stderr, "You MUST read and follow the skill that matches your TASK")
}

func TestSkillsHelpLikelyProjectSkillsOnlyOnFirstPage(t *testing.T) {
	setClaudeAgent(t)
	dir := t.TempDir()
	manifest := `{"version":"1.0.0","skills":{
		"alpha":{"version":"1.0.0","description":"Skill alpha.","files":["SKILL.md"],"project_files":["app.yaml"]},
		"beta":{"version":"1.0.0","description":"Skill beta.","files":["SKILL.md"],"commands":["jobs"]}}}`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(manifest), 0o644))
	require.NoError(t, os.WriteFile("app.yaml", []byte("app: {}"), 0o644))
	ctx, _ := hintSessionEnv(t, dir, t.TempDir(), t.TempDir(), "session-1")

	footer, stderr, ok := SkillsHelp(ctx, commandAt("jobs list"))
	require.True(t, ok)
	assert.Equal(t, mustOne("beta"), footer)
	assert.Contains(t, stderr, "Likely for your task:\n  databricks skills read alpha (Skill alpha.)")

	_, stderr, ok = SkillsHelp(ctx, commandAt("jobs list"))
	require.True(t, ok)
	assert.Equal(t, mustOne("beta"), stderr)
}
