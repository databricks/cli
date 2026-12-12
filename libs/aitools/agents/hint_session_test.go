package agents

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/databricks/cli/libs/cache"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/skills"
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

// hintSessionCatalog is the catalog a session's first hint carries for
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

// withCatalog returns the output of a session's first hint: line, which ends
// with a newline, then catalog.
func withCatalog(line, catalog string) string {
	return line + catalog + "\n"
}

// firstLine returns the output of a session's first hint for hintSessionManifest.
func firstLine(line string) string {
	return withCatalog(line, hintSessionCatalog)
}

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
	before := sessionRecord{Count: 1, Skills: []string{"alpha"}, History: []string{"alpha", "beta"}}

	// A failure is recorded, and a command with skills moves them to the front of
	// the history. The record it started from is not changed.
	after := before.next([]string{"gamma"}, true)
	assert.Equal(t, sessionRecord{Count: 1, Skills: []string{"alpha"}, Failing: true, History: []string{"gamma", "alpha", "beta"}}, after)
	assert.Equal(t, sessionRecord{Count: 1, Skills: []string{"alpha"}, History: []string{"alpha", "beta"}}, before)

	// A command without skills, such as a probe, leaves the history alone.
	assert.Equal(t, []string{"alpha", "beta"}, before.next(nil, false).History)

	// The history is bounded.
	var long []string
	for i := range sessionHistoryMax {
		long = append(long, fmt.Sprintf("s%d", i))
	}
	assert.Len(t, sessionRecord{History: long}.next([]string{"new"}, false).History, sessionHistoryMax)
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
		{
			name: "first command prints",
			want: firstLine(readSkillLine("alpha")),
		},
		{
			name: "success prints nothing",
			want: "",
		},
		{
			name:   "first failure prints",
			failed: true,
			want:   readSkillLine("alpha"),
		},
		{
			name:   "the next failure of the streak prints nothing",
			failed: true,
			want:   "",
		},
		{
			name: "a success ends the streak and prints nothing",
			want: "",
		},
		{
			name:   "a new failure prints again",
			failed: true,
			want:   readSkillLine("alpha"),
		},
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
	assert.Equal(t, firstLine(genericSkillsLine), stderr.String())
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
	assert.Equal(t, firstLine(genericSkillsLine), stderr.String())

	// The session's history holds a skill now, but a failing command that maps many
	// skills still gets the generic line: the history skill does not fit it.
	stderr.Reset()
	hintAfter(ctx, commandAt("jobs list"), false)
	assert.Equal(t, readSkillLine("alpha"), stderr.String())
	stderr.Reset()
	hintAfter(ctx, commandAt("many list"), true)
	assert.Equal(t, genericSkillsLine, stderr.String())
}

func TestMaybeHint_SkillsHintPerSession(t *testing.T) {
	setClaudeAgent(t)
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(hintSessionManifest), 0o644))
	home, cacheDir := t.TempDir(), t.TempDir()

	ctx1, stderr1 := hintSessionEnv(t, dir, home, cacheDir, "session-1")
	hintAfter(ctx1, commandAt("jobs list"), false)
	assert.Equal(t, firstLine(readSkillLine("alpha")), stderr1.String())

	// Another session gets its own first hint, though the cache is shared.
	ctx2, stderr2 := hintSessionEnv(t, dir, home, cacheDir, "session-2")
	hintAfter(ctx2, commandAt("jobs list"), false)
	assert.Equal(t, firstLine(readSkillLine("alpha")), stderr2.String())
}

func TestSkillsHintLines(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(hintSessionManifest), 0o644))
	base := env.Set(t.Context(), "DATABRICKS_SKILLS_DIR", dir)
	base = env.Set(base, "DATABRICKS_SKILLS_PREVIEW", "1")
	base = env.Set(base, "DATABRICKS_SKILLS_HINTS", "1")
	for _, tc := range []struct {
		name      string
		ctx       context.Context
		named     []string
		wantText  string
		wantNames []string
	}{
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
			text, names := skillsHint(tc.ctx, tc.named, false, sessionRecord{Count: 1})
			assert.Equal(t, tc.wantText, text)
			assert.Equal(t, tc.wantNames, names)
		})
	}
}

// projectHintManifest declares project files for four skills: alpha for bundles,
// beta for App Engine's app.yaml, gamma for SQL, and delta maps the current-user
// probe, to show that a probe's skill never counts.
const projectHintManifest = `{"version": "1.0.0", "skills": {
	"alpha": {"version": "1.0.0", "description": "Skill alpha.", "files": ["SKILL.md"], "commands": ["jobs"], "project_files": ["databricks.yml", "resources/*.yml"]},
	"beta": {"version": "1.0.0", "description": "Skill beta.", "files": ["SKILL.md"], "commands": ["pipelines"], "project_files": ["app.yaml", "*/app.yaml"]},
	"gamma": {"version": "1.0.0", "description": "Skill gamma.", "files": ["SKILL.md"], "commands": ["secrets"], "project_files": ["*.sql", "*/*.sql"]},
	"delta": {"version": "1.0.0", "description": "Skill delta.", "files": ["SKILL.md"], "commands": ["current-user"]}}}`

// projectHintCatalog is the catalog a session's first hint carries for
// projectHintManifest.
const projectHintCatalog = `You MUST read and follow the skill that matches your TASK (not only this command). Read one with: databricks skills read <name>
  alpha — Skill alpha. (commands: jobs)
  beta — Skill beta. (commands: pipelines)
  delta — Skill delta. (commands: current-user)
  gamma — Skill gamma. (commands: secrets)`

// projectHintCtx returns a context for a session whose catalog declares the
// project files of manifest, in a working folder with the given files.
func projectHintCtx(t *testing.T, manifest string, files ...string) (context.Context, *bytes.Buffer) {
	setClaudeAgent(t)
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(manifest), 0o644))
	project := t.TempDir()
	writeProjectFiles(t, project, files...)
	t.Chdir(project)
	return hintSessionEnv(t, dir, t.TempDir(), t.TempDir(), "session-1")
}

// mustOne and mustAll are the MUST lines that name the skills of projectHintManifest.
func mustOne(name string) string {
	return mustOneHint + "databricks skills read " + name + " (Skill " + name + ".)"
}

func mustAll(names ...string) string {
	var reads []string
	for _, name := range names {
		reads = append(reads, "databricks skills read "+name+" (Skill "+name+".)")
	}
	return fmt.Sprintf(mustManyHint, strings.Join(reads, "; "))
}

// likelyLine is the Likely block that names one skill of projectHintManifest.
func likelyLine(name string) string {
	return likelyHead + "\n  databricks skills read " + name + " (Skill " + name + ".)"
}

func TestMaybeHint_ProjectFilesRankTheFirstHint(t *testing.T) {
	for _, tc := range []struct {
		name  string
		files []string
		path  string
		want  string
	}{
		{
			name:  "a bundle file names its skill",
			files: []string{"databricks.yml"},
			path:  "clusters list",
			want:  mustOne("alpha"),
		},
		{
			name:  "app.yaml alone ranks the App Engine skill and names none",
			files: []string{"app.yaml"},
			path:  "clusters list",
			want:  mustGenericHint + "\n" + likelyLine("beta"),
		},
		{
			name:  "SQL alone ranks the SQL skill and names none, as in any SQL project",
			files: []string{"models/orders.sql"},
			path:  "clusters list",
			want:  mustGenericHint + "\n" + likelyLine("gamma"),
		},
		{
			name:  "a weak file joins the MUST line once a bundle file is there",
			files: []string{"databricks.yml", "app.yaml"},
			path:  "clusters list",
			want:  mustAll("alpha", "beta"),
		},
		{
			name:  "the command's skill comes before the project's",
			files: []string{"databricks.yml"},
			path:  "secrets list",
			want:  mustAll("gamma", "alpha"),
		},
		{
			name:  "a probe names none of its skills, and the project decides",
			files: []string{"databricks.yml"},
			path:  "current-user me",
			want:  mustOne("alpha"),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, stderr := projectHintCtx(t, projectHintManifest, tc.files...)
			hintAfter(ctx, commandAt(tc.path), false)
			assert.Equal(t, withCatalog(tc.want+"\n", projectHintCatalog), stderr.String())
		})
	}
}

func TestMaybeHint_NoProjectFilesDeclaredRanksNothing(t *testing.T) {
	ctx, stderr := projectHintCtx(t, hintSessionManifest, "databricks.yml")
	hintAfter(ctx, commandAt("fs ls"), false)
	assert.Equal(t, firstLine(genericSkillsLine), stderr.String())
}

func TestMaybeHint_LikelyBlockOnlyOnTheFirstHint(t *testing.T) {
	ctx, stderr := projectHintCtx(t, projectHintManifest, "app.yaml")
	hintAfter(ctx, commandAt("clusters list"), false)
	assert.Contains(t, stderr.String(), likelyHead)
	stderr.Reset()

	// A later command for a skill not hinted yet gets the MUST line alone.
	hintAfter(ctx, commandAt("jobs list"), false)
	assert.Equal(t, mustOne("alpha")+"\n", stderr.String())
}

func TestMaybeHint_FailureNamesTheSessionsLatestSkill(t *testing.T) {
	ctx, stderr := projectHintCtx(t, projectHintManifest)
	// The probe maps to delta, but it leaves no mark in the history: the failure
	// that follows names the skill of the last real command.
	hintAfter(ctx, commandAt("current-user me"), false)
	assert.Equal(t, withCatalog(genericSkillsLine, projectHintCatalog), stderr.String())
	stderr.Reset()

	hintAfter(ctx, commandAt("pipelines list"), false)
	assert.Equal(t, mustOne("beta")+"\n", stderr.String())
	stderr.Reset()

	hintAfter(ctx, commandAt("clusters list"), true)
	assert.Equal(t, mustOne("beta")+"\n", stderr.String())
}

// writeProjectFiles creates each path under dir, a folder when it ends in "/".
func writeProjectFiles(t *testing.T, dir string, paths ...string) {
	t.Helper()
	for _, p := range paths {
		full := filepath.Join(dir, filepath.FromSlash(p))
		if strings.HasSuffix(p, "/") {
			require.NoError(t, os.MkdirAll(full, 0o755))
			continue
		}
		require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o755))
		require.NoError(t, os.WriteFile(full, []byte("x"), 0o644))
	}
}

func TestMaybeHint_FirstHintCarriesTheCatalog(t *testing.T) {
	setClaudeAgent(t)
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(hintSessionManifest), 0o644))
	home, cacheDir := t.TempDir(), t.TempDir()
	ctx, stderr := hintSessionEnv(t, dir, home, cacheDir, "session-1")

	hintAfter(ctx, commandAt("jobs list"), false)
	got := stderr.String()
	assert.True(t, strings.HasPrefix(got, mustOneHint), got)
	assert.Contains(t, got, "You MUST read and follow the skill that matches your TASK")
	assert.Contains(t, got, "  beta — Skill beta. (commands: pipelines)")
	stderr.Reset()

	// Later hints in the session carry the MUST line alone.
	hintAfter(ctx, commandAt("pipelines list"), false)
	assert.Equal(t, readSkillLine("beta"), stderr.String())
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

	// A later page is the MUST line alone. A help page names no skill from the
	// session's history, so an unmapped command gets the generic line.
	footer, stderr, ok = SkillsHelp(ctx, commandAt("pipelines list"))
	require.True(t, ok)
	assert.Equal(t, mustOne("beta"), footer)
	assert.Equal(t, mustOne("beta"), stderr)
	footer, _, ok = SkillsHelp(ctx, commandAt("auth profiles"))
	require.True(t, ok)
	assert.Equal(t, mustGenericHint, footer)

	// A probe's own skill never reaches the session's history, and the help names
	// none from it either.
	_, _, ok = SkillsHelp(ctx, commandAt("catalogs list"))
	require.True(t, ok)
	footer, _, _ = SkillsHelp(ctx, commandAt("auth profiles"))
	assert.Equal(t, mustGenericHint, footer)

	// A command that maps more than sessionNamedMax skills gets no MUST line here:
	// the group's footer of the generic help lists them all.
	_, _, ok = SkillsHelp(ctx, commandAt("many list"))
	assert.False(t, ok, "many skills: the generic footer lists them")

	// Without contextual hints, supported agents get the discovery notice.
	// A caller that is not an agent gets no agent help.
	off := env.Set(ctx, "DATABRICKS_SKILLS_HINTS_CONTEXTUAL", "0")
	footer, stderr, ok = SkillsHelp(off, commandAt("jobs list"))
	assert.True(t, ok)
	assert.Equal(t, skills.DiscoveryHint, footer)
	assert.Equal(t, skills.DiscoveryHint, stderr)
	_, _, ok = SkillsHelp(env.Set(ctx, "DATABRICKS_NOT_AN_AGENT", "1"), commandAt("jobs list"))
	assert.False(t, ok, "not an agent")
}

// The catalog is printed once a session: a help page that printed it, or the first
// hint, keeps the later ones from printing it again.
func TestMaybeHint_CatalogOncePerSession(t *testing.T) {
	setClaudeAgent(t)
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(hintSessionManifest), 0o644))
	home, cacheDir := t.TempDir(), t.TempDir()

	// A help page first prints the catalog on stderr. The first command then prints
	// its MUST line alone, and a later help page too.
	ctx, stderr := hintSessionEnv(t, dir, home, cacheDir, "session-1")
	_, helpStderr, ok := SkillsHelp(ctx, commandAt("jobs list"))
	require.True(t, ok)
	assert.Contains(t, helpStderr, hintSessionCatalog)
	hintAfter(ctx, commandAt("jobs list"), false)
	assert.Equal(t, readSkillLine("alpha"), stderr.String())
	_, helpStderr, ok = SkillsHelp(ctx, commandAt("pipelines list"))
	require.True(t, ok)
	assert.Equal(t, mustOne("beta"), helpStderr)

	// The first hint of another session prints the catalog, so a help page after it
	// prints the MUST line alone.
	ctx2, stderr2 := hintSessionEnv(t, dir, home, cacheDir, "session-2")
	hintAfter(ctx2, commandAt("jobs list"), false)
	assert.Equal(t, firstLine(readSkillLine("alpha")), stderr2.String())
	_, helpStderr, ok = SkillsHelp(ctx2, commandAt("jobs list"))
	require.True(t, ok)
	assert.Equal(t, mustOne("alpha"), helpStderr)
}

// Without a session id the record is kept per machine, so the hint is not repeated
// on every command, as if each command began a new session.
func TestMaybeHint_WithoutASessionIdTheRecordIsPerMachine(t *testing.T) {
	setClaudeAgent(t)
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(hintSessionManifest), 0o644))
	ctx, stderr := hintSessionEnv(t, dir, t.TempDir(), t.TempDir(), "")

	hintAfter(ctx, commandAt("jobs list"), false)
	assert.Equal(t, firstLine(readSkillLine("alpha")), stderr.String())
	stderr.Reset()

	hintAfter(ctx, commandAt("jobs list"), false)
	assert.Empty(t, stderr.String())
}

// The cap and the failure streak count within one 24 h window from the record's
// start, so a record that is older than the window no longer counts.
func TestMaybeHint_SessionWindowStartsOver(t *testing.T) {
	setClaudeAgent(t)
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(hintSessionManifest), 0o644))
	home, cacheDir := t.TempDir(), t.TempDir()
	ctx, stderr := hintSessionEnv(t, dir, home, cacheDir, "session-1")
	markers := sessionHintThrottle.markers(ctx)

	// A full record that started within the window: no hint.
	cache.Put(ctx, markers, "session-1", sessionRecord{Count: sessionHintMax, Skills: []string{"alpha"}, Started: time.Now()})
	hintAfter(ctx, commandAt("jobs list"), false)
	assert.Empty(t, stderr.String())

	// The same record from more than a day ago: the window has passed, so the hint is
	// due again.
	cache.Put(ctx, markers, "session-1", sessionRecord{Count: sessionHintMax, Skills: []string{"alpha"}, Started: time.Now().Add(-25 * time.Hour)})
	hintAfter(ctx, commandAt("jobs list"), false)
	assert.Equal(t, firstLine(readSkillLine("alpha")), stderr.String())
}

// With the smart hint off (DATABRICKS_SKILLS_HINTS_CONTEXTUAL=0), the control arm
// keeps the generic line on its hourly throttle, as before the smart hint: a new
// skill or a failure does not hint it again within the hour.
func TestMaybeHint_ControlArmKeepsTheGenericLineOnTheHour(t *testing.T) {
	setClaudeAgent(t)
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(hintSessionManifest), 0o644))
	ctx, stderr := hintSessionEnv(t, dir, t.TempDir(), t.TempDir(), "session-1")
	ctx = env.Set(ctx, "DATABRICKS_SKILLS_HINTS_CONTEXTUAL", "0")

	hintAfter(ctx, commandAt("jobs list"), false)
	assert.Equal(t, skillsHintText+"\n", stderr.String())
	stderr.Reset()

	hintAfter(ctx, commandAt("pipelines list"), false)
	hintAfter(ctx, commandAt("jobs list"), true)
	assert.Empty(t, stderr.String())
}
