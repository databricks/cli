package agents

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/databricks/cli/libs/cache"
	"github.com/databricks/cli/libs/env"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// projectFilesCtx returns a context for a Claude Code session whose catalog is
// manifest, and the folder the session runs in. The test writes the project files
// into that folder as it goes.
func projectFilesCtx(t *testing.T, manifest string) (context.Context, *bytes.Buffer, string) {
	return projectFilesCtxFor(t, manifest, "session-1")
}

// projectFilesCtxFor is projectFilesCtx for a session with the id session. An empty
// id is a session without one, which shares the record of its machine.
func projectFilesCtxFor(t *testing.T, manifest, session string) (context.Context, *bytes.Buffer, string) {
	setClaudeAgent(t)
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(manifest), 0o644))
	project := t.TempDir()
	t.Chdir(project)
	ctx, stderr := hintSessionEnv(t, dir, t.TempDir(), t.TempDir(), session)
	return ctx, stderr, project
}

// writeAt writes rel under project and sets its modification time to when.
func writeAt(t *testing.T, project, rel string, when time.Time) {
	t.Helper()
	writeProjectFiles(t, project, rel)
	full := filepath.Join(project, filepath.FromSlash(rel))
	require.NoError(t, os.Chtimes(full, when, when))
}

// editLine is the edit hint for a change to file, on a command at cmdPath, that
// names skill name of projectHintManifest.
func editLine(file, cmdPath, name string) string {
	return fmt.Sprintf(editHint, file, cmdPath, "databricks skills read "+name+" (Skill "+name+".)")
}

// fakeAgentStart makes the agent's process start at start for this test.
func fakeAgentStart(t *testing.T, start time.Time) {
	orig := agentStartTime
	agentStartTime = func(context.Context) (time.Time, bool) { return start, true }
	t.Cleanup(func() { agentStartTime = orig })
}

// noAgentStart makes the agent's start time unknown for this test.
func noAgentStart(t *testing.T) {
	orig := agentStartTime
	agentStartTime = func(context.Context) (time.Time, bool) { return time.Time{}, false }
	t.Cleanup(func() { agentStartTime = orig })
}

// A project file the session changed after its first command gets an edit hint
// that names its skill. A file outside a Databricks project names nothing.
func TestMaybeHint_EditNamesTheSkillOfTheChangedFile(t *testing.T) {
	for _, tc := range []struct {
		name   string
		before []string
		file   string
		want   string
	}{
		{
			name: "a bundle file names its skill",
			file: "databricks.yml",
			want: editLine("databricks.yml", "bundle validate", "alpha") + "\n",
		},
		{
			name:   "a file under a bundle folder names its skill",
			before: []string{"databricks.yml"},
			file:   "resources/jobs.yml",
			want:   editLine("resources/jobs.yml", "bundle validate", "alpha") + "\n",
		},
		{
			name: "an app.yaml beside no bundle names nothing",
			file: "app.yaml",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, stderr, project := projectFilesCtx(t, projectHintManifest)
			for _, rel := range tc.before {
				writeAt(t, project, rel, time.Now().Add(-time.Hour))
			}
			hintAfter(ctx, commandAt("jobs list"), false)
			stderr.Reset()

			writeAt(t, project, tc.file, time.Now().Add(time.Minute))
			hintAfter(ctx, commandAt("bundle validate"), false)
			assert.Equal(t, tc.want, stderr.String())
		})
	}
}

// A skill is named for an edit once per session, so a second change to its file
// prints nothing.
func TestMaybeHint_EditIsHintedOncePerSkill(t *testing.T) {
	ctx, stderr, project := projectFilesCtx(t, projectHintManifest)
	hintAfter(ctx, commandAt("jobs list"), false)
	stderr.Reset()

	writeAt(t, project, "databricks.yml", time.Now().Add(time.Minute))
	hintAfter(ctx, commandAt("bundle validate"), false)
	assert.Equal(t, editLine("databricks.yml", "bundle validate", "alpha")+"\n", stderr.String())
	stderr.Reset()

	writeAt(t, project, "databricks.yml", time.Now().Add(2*time.Minute))
	hintAfter(ctx, commandAt("bundle validate"), false)
	assert.Empty(t, stderr.String())
}

// When the newest change names a skill the session already hinted for an edit, the
// hint names the newest change to a skill it has not hinted yet.
func TestMaybeHint_EditNamesTheNewestUnhintedSkill(t *testing.T) {
	ctx, stderr, project := projectFilesCtx(t, projectHintManifest)
	hintAfter(ctx, commandAt("jobs list"), false)
	stderr.Reset()

	writeAt(t, project, "databricks.yml", time.Now().Add(time.Minute))
	hintAfter(ctx, commandAt("bundle validate"), false)
	stderr.Reset()

	writeAt(t, project, "app.yaml", time.Now().Add(2*time.Minute))
	writeAt(t, project, "databricks.yml", time.Now().Add(3*time.Minute))
	hintAfter(ctx, commandAt("bundle validate"), false)
	assert.Equal(t, editLine("app.yaml", "bundle validate", "beta")+"\n", stderr.String())
}

// A change before the session's first command is no edit: the first hint names the
// bundle's skill as a MUST line, as it does for any bundle.
func TestMaybeHint_EditIgnoresChangesBeforeTheFirstCommand(t *testing.T) {
	ctx, stderr, project := projectFilesCtx(t, projectHintManifest)
	noAgentStart(t)
	writeAt(t, project, "databricks.yml", time.Now().Add(-time.Hour))
	hintAfter(ctx, commandAt("clusters list"), false)
	assert.Equal(t, withCatalog(mustOne("alpha")+"\n", projectHintCatalog), stderr.String())
}

// An edit counts from the agent's process start plus agentEditMargin, so a file the
// agent changed before its first CLI call is seen, and a file older than that is not.
func TestMaybeHint_EditWithTheAgentStart(t *testing.T) {
	agentStart := time.Now().Add(-time.Hour)
	editOut := withCatalog(editLine("databricks.yml", "bundle validate", "alpha")+"\n", projectHintCatalog)
	noEditOut := withCatalog(mustOne("alpha")+"\n", projectHintCatalog)
	for _, tc := range []struct {
		name  string
		mtime time.Time
		want  string
	}{
		{
			name:  "a change after the margin is an edit",
			mtime: agentStart.Add(3 * time.Second),
			want:  editOut,
		},
		{
			name:  "a change within the margin after the start is no edit",
			mtime: agentStart.Add(time.Second),
			want:  noEditOut,
		},
		{
			name:  "a change before the agent started is no edit",
			mtime: agentStart.Add(-time.Minute),
			want:  noEditOut,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fakeAgentStart(t, agentStart)
			ctx, stderr, project := projectFilesCtx(t, projectHintManifest)
			writeAt(t, project, "databricks.yml", tc.mtime)
			hintAfter(ctx, commandAt("bundle validate"), false)
			assert.Equal(t, tc.want, stderr.String())
		})
	}
}

// The cap of the session's hints stops an edit hint as it stops the others.
func TestMaybeHint_EditStopsAtTheSessionLimit(t *testing.T) {
	ctx, stderr, project := projectFilesCtx(t, projectHintManifest)
	hintAfter(ctx, commandAt("jobs list"), false)
	stderr.Reset()

	record := sessionRecord{Count: sessionHintMax, Skills: []string{"alpha"}, Started: time.Now()}
	cache.Put(ctx, sessionHintThrottle.markers(ctx), "session-1", record)
	writeAt(t, project, "databricks.yml", time.Now().Add(time.Minute))
	hintAfter(ctx, commandAt("bundle validate"), false)
	assert.Empty(t, stderr.String())
}

// The edit clock is the agent's start plus the margin when a start is known; else the
// record's start, the session's first hinted command; else the command's start.
func TestEditSince(t *testing.T) {
	start := time.Now()
	agentStarted := start.Add(-2 * time.Hour)
	record := sessionRecord{Started: start.Add(-time.Hour)}
	for _, tc := range []struct {
		name       string
		agentStart time.Time
		record     sessionRecord
		want       time.Time
	}{
		{
			name:       "an agent start: the start plus the margin",
			agentStart: agentStarted,
			record:     record,
			want:       agentStarted.Add(agentEditMargin),
		},
		{
			name:   "no agent start: the record's start",
			record: record,
			want:   record.Started,
		},
		{
			name: "no agent start and no record: the command's start",
			want: start,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, editSince(tc.agentStart, tc.record, start))
		})
	}
}

// The agent's start counts only for a session with a session id. A session without
// one shares its machine's record, so the edit clock stays on the first CLI call.
func TestMaybeHint_EditClockNeedsASessionID(t *testing.T) {
	agentStart := time.Now().Add(-time.Hour)
	editOut := withCatalog(editLine("databricks.yml", "bundle validate", "alpha")+"\n", projectHintCatalog)
	noEditOut := withCatalog(mustOne("alpha")+"\n", projectHintCatalog)
	for _, tc := range []struct {
		name    string
		session string
		want    string
	}{
		{
			name:    "with a session id, a change after the agent start counts",
			session: "session-1",
			want:    editOut,
		},
		{
			name:    "without a session id, the first CLI call starts the clock",
			session: "",
			want:    noEditOut,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fakeAgentStart(t, agentStart)
			ctx, stderr, project := projectFilesCtxFor(t, projectHintManifest, tc.session)
			writeAt(t, project, "databricks.yml", agentStart.Add(time.Minute))
			hintAfter(ctx, commandAt("bundle validate"), false)
			assert.Equal(t, tc.want, stderr.String())
		})
	}
}

// The agent's start is read once for a session and kept in its record.
func TestMaybeHint_AgentStartIsKeptInTheRecord(t *testing.T) {
	agentStart := time.Now().Add(-time.Hour)
	fakeAgentStart(t, agentStart)
	ctx, _, _ := projectFilesCtx(t, projectHintManifest)
	hintAfter(ctx, commandAt("jobs list"), false)
	assert.True(t, loadSession(ctx, "session-1").AgentStart.Equal(agentStart))
}

// An edit hint is due on any later command, unless the session's hint limit is
// reached.
func TestSessionRecordDueForAnEdit(t *testing.T) {
	for _, tc := range []struct {
		name   string
		record sessionRecord
		want   bool
	}{
		{
			name:   "a later command with an edit",
			record: sessionRecord{Count: 2, Skills: []string{"alpha"}},
			want:   true,
		},
		{
			name:   "the session hint limit stops an edit",
			record: sessionRecord{Count: sessionHintMax},
			want:   false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, tc.record.due(nil, false, true))
		})
	}
}

// The first command's edits count from when the command began. The hint is decided
// after the command has ended, so the start must come from before it ran.
func TestMaybeHintAt_FirstCommandEditsCountFromItsStart(t *testing.T) {
	ctx, stderr, project := projectFilesCtx(t, projectHintManifest)
	noAgentStart(t)
	start := time.Now()
	deferred := MaybeHintAt(ctx, commandAt("bundle validate"), start, noPluginRecorded)
	require.NotNil(t, deferred)
	// The command wrote the bundle file after it began.
	writeAt(t, project, "databricks.yml", start.Add(time.Millisecond))
	deferred(false)
	assert.Equal(t, withCatalog(editLine("databricks.yml", "bundle validate", "alpha")+"\n", projectHintCatalog), stderr.String())
}

// The agent's start applies to Claude Code's session only: CLAUDE_PID names Claude
// Code's process, so another agent that inherits it must not take it.
func TestAgentHint_HasAgentStart(t *testing.T) {
	for _, tc := range []struct {
		name       string
		agentName  string
		sessionEnv string
		session    string
		want       bool
	}{
		{
			name:       "Claude Code with a session id",
			agentName:  NameClaudeCode,
			sessionEnv: claudeSessionEnv,
			session:    "session-1",
			want:       true,
		},
		{
			name:       "Claude Code without a session id",
			agentName:  NameClaudeCode,
			sessionEnv: claudeSessionEnv,
			want:       false,
		},
		{
			name:       "another agent with a session id",
			agentName:  "codex",
			sessionEnv: "CODEX_THREAD_ID",
			session:    "thread-1",
			want:       false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := env.Set(t.Context(), tc.sessionEnv, tc.session)
			h := &agentHint{agentName: tc.agentName, sessionEnv: tc.sessionEnv}
			assert.Equal(t, tc.want, h.hasAgentStart(ctx))
		})
	}
}
