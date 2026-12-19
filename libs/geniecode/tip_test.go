package geniecode

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/databricks/cli/internal/testutil"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/dbr"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/telemetry"
	"github.com/databricks/cli/libs/telemetry/protos"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// wantTip is the tip as printed, after the blank line that sets it apart.
var wantTip = `
Tip: Try Genie Code CLI, a local coding agent specialized for data and AI work,
with access to your business context. Use it to edit local files, build
resources like apps and pipelines, and answer natural language questions about
your data.
Install Genie Code CLI with the command for your operating system.
macOS or Linux: ` + InstallCommandUnix + `
Windows: ` + InstallCommandWindows + `
Then run genie in your project folder to get started.
Learn more: https://docs.databricks.com/aws/en/genie-code/genie-code-cli
`

func TestClassify(t *testing.T) {
	cases := []struct {
		name  string
		facts runFacts
		want  runKind
	}{
		{name: "a person at a terminal", facts: runFacts{}, want: humanRun},
		{name: "failed", facts: runFacts{failed: true}, want: ignoredRun},
		{name: "failed, run by an agent", facts: runFacts{failed: true, agent: true}, want: otherRun},
		{name: "coding agent", facts: runFacts{agent: true}, want: otherRun},
		{name: "CI", facts: runFacts{ci: true}, want: otherRun},
		{name: "not a terminal", facts: runFacts{notTerminal: true}, want: otherRun},
		{name: "JSON output", facts: runFacts{jsonOutput: true}, want: otherRun},
		{name: "ignored command", facts: runFacts{ignoredCommand: true}, want: ignoredRun},
		{name: "tip off", facts: runFacts{off: true}, want: ignoredRun},
		{name: "cannot write the state", facts: runFacts{cannotWrite: true}, want: ignoredRun},
		// A Tab press that fails, or an agent asking for help, leaves the count alone.
		{name: "ignored command that failed", facts: runFacts{ignoredCommand: true, failed: true}, want: ignoredRun},
		{name: "ignored command run by an agent", facts: runFacts{ignoredCommand: true, agent: true, notTerminal: true}, want: ignoredRun},
		{name: "agent with the tip off", facts: runFacts{off: true, agent: true}, want: ignoredRun},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, classify(tc.facts))
		})
	}
}

func TestStep(t *testing.T) {
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	notInstalled := func() bool { return false }
	installed := func() bool { return true }
	cases := []struct {
		name      string
		state     TipState
		kind      runKind
		installed func() bool
		want      TipState
		show      bool
	}{
		{name: "first human run", kind: humanRun, want: TipState{HumanRuns: 1}},
		{name: "second human run", state: TipState{HumanRuns: 1}, kind: humanRun, want: TipState{HumanRuns: 2}},
		{name: "third human run shows", state: TipState{HumanRuns: 2}, kind: humanRun, want: TipState{LastShown: now}, show: true},
		{name: "other run resets", state: TipState{HumanRuns: 2}, kind: otherRun, want: TipState{}},
		{name: "other run keeps the last shown time", state: TipState{HumanRuns: 1, LastShown: now.Add(-time.Hour)}, kind: otherRun, want: TipState{LastShown: now.Add(-time.Hour)}},
		{name: "ignored run changes nothing", state: TipState{HumanRuns: 2}, kind: ignoredRun, want: TipState{HumanRuns: 2}},
		{
			name:  "shown within the week",
			state: TipState{HumanRuns: 2, LastShown: now.Add(-6 * 24 * time.Hour)},
			kind:  humanRun,
			want:  TipState{HumanRuns: 3, LastShown: now.Add(-6 * 24 * time.Hour)},
		},
		{
			name:  "count stops at the threshold",
			state: TipState{HumanRuns: 3, LastShown: now.Add(-6 * 24 * time.Hour)},
			kind:  humanRun,
			want:  TipState{HumanRuns: 3, LastShown: now.Add(-6 * 24 * time.Hour)},
		},
		{
			name:  "a week after it was shown",
			state: TipState{HumanRuns: 3, LastShown: now.Add(-7 * 24 * time.Hour)},
			kind:  humanRun,
			want:  TipState{LastShown: now},
			show:  true,
		},
		{
			name:  "shown in the future",
			state: TipState{HumanRuns: 2, LastShown: now.Add(24 * time.Hour)},
			kind:  humanRun,
			want:  TipState{LastShown: now},
			show:  true,
		},
		{name: "installed", state: TipState{HumanRuns: 2}, kind: humanRun, installed: installed, want: TipState{HumanRuns: 3}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			isInstalled := tc.installed
			if isInstalled == nil {
				isInstalled = notInstalled
			}
			got, show := step(tc.state, tc.kind, now, isInstalled)
			assert.Equal(t, tc.want, got)
			assert.Equal(t, tc.show, show)
		})
	}
}

// The PATH lookup runs only for a tip that is otherwise due.
func TestStepLooksForGenieOnlyWhenDue(t *testing.T) {
	now := time.Now()
	lookup := func() bool {
		t.Fatal("looked up Genie Code CLI for a tip that is not due")
		return false
	}
	step(TipState{}, humanRun, now, lookup)
	step(TipState{HumanRuns: 2}, otherRun, now, lookup)
	step(TipState{HumanRuns: 2, LastShown: now}, humanRun, now, lookup)
}

func TestTipTextFitsEightyColumns(t *testing.T) {
	ctx := cmdio.InContext(t.Context(), cmdio.NewTestIOWith(nil, &bytes.Buffer{}, &bytes.Buffer{}, cmdio.TestOptions{PromptSupported: true}))
	text := tipText(ctx)
	assert.Equal(t, strings.TrimPrefix(strings.TrimSuffix(wantTip, "\n"), "\n"), ansi.Strip(text))
	assert.Contains(t, text, cmdio.Bold(ctx, "Tip:"))
	assert.Contains(t, text, "\nmacOS or Linux: "+cmdio.Cyan(ctx, InstallCommandUnix)+"\n")
	assert.Contains(t, text, "\nWindows: "+cmdio.Cyan(ctx, InstallCommandWindows)+"\n")
	// Every line but the install commands', which the terminal wraps.
	for line := range strings.SplitSeq(ansi.Strip(text), "\n") {
		if strings.HasPrefix(line, "macOS or Linux: ") || strings.HasPrefix(line, "Windows: ") {
			continue
		}
		assert.LessOrEqual(t, ansi.StringWidth(line), tipWidth, line)
	}
}

func TestInstallCommandForTheOS(t *testing.T) {
	want := InstallCommandUnix
	if runtime.GOOS == "windows" {
		want = InstallCommandWindows
	}
	assert.Equal(t, want, InstallCommand())
}

// memStore stands in for the auto-install state file, which this package
// cannot import; autoinstall tests the file itself.
type memStore struct {
	state  TipState
	writes int
}

func (m *memStore) update(_ context.Context, change func(*TipState) bool) error {
	s := m.state
	if change(&s) {
		m.state = s
		m.writes++
	}
	return nil
}

// newCommands returns a root command with the persistent --output flag of the
// real one, and a leaf command under it.
func newCommands() (root, leaf *cobra.Command) {
	output := flags.OutputText
	root = &cobra.Command{Use: "databricks"}
	root.PersistentFlags().Var(&output, "output", "")
	leaf = &cobra.Command{Use: "list", Run: func(*cobra.Command, []string) {}}
	group := &cobra.Command{Use: "jobs"}
	group.AddCommand(leaf)
	root.AddCommand(group)
	return root, leaf
}

// humanContext returns the context of a run at a terminal with no coding agent,
// and its stderr.
func humanContext(t *testing.T) (context.Context, *bytes.Buffer) {
	testutil.SetAgentEnv(t)
	var stderr bytes.Buffer
	io := cmdio.NewTestIOWith(nil, &bytes.Buffer{}, &stderr, cmdio.TestOptions{PromptSupported: true, NoColor: true})
	return cmdio.InContext(t.Context(), io), &stderr
}

// tipEvents is what MaybeShowTip logs for one tip shown.
var tipEvents = []protos.DatabricksCliLog{{
	AitoolsHintEvent: &protos.AitoolsHintEvent{HintKind: protos.AitoolsHintKindGenieCodeCliTip},
}}

func TestMaybeShowTipAfterThreeHumanRuns(t *testing.T) {
	ctx, stderr := humanContext(t)
	ctx = telemetry.WithNewLogger(ctx)
	_, leaf := newCommands()
	store := &memStore{}
	in := TipInputs{Update: store.update}

	MaybeShowTip(ctx, leaf, nil, in)
	MaybeShowTip(ctx, leaf, nil, in)
	assert.Empty(t, stderr.String())
	assert.Equal(t, 2, store.state.HumanRuns)
	assert.Empty(t, telemetry.BufferedEvents(ctx))

	MaybeShowTip(ctx, leaf, nil, in)
	assert.Equal(t, wantTip, stderr.String())
	assert.Equal(t, tipEvents, telemetry.BufferedEvents(ctx))
	assert.Equal(t, 0, store.state.HumanRuns)
	assert.WithinDuration(t, time.Now(), store.state.LastShown, time.Minute)

	// The same week, the streak builds up again, but the tip does not show.
	stderr.Reset()
	for range 4 {
		MaybeShowTip(ctx, leaf, nil, in)
	}
	assert.Empty(t, stderr.String())
	assert.Equal(t, tipEvents, telemetry.BufferedEvents(ctx))
	assert.Equal(t, humanRunsForTip, store.state.HumanRuns)
	// No write once the count reached the threshold: 3 for the first tip, 3 after it.
	assert.Equal(t, 6, store.writes)
}

func TestMaybeShowTipResets(t *testing.T) {
	cases := []struct {
		name string
		// run makes a run that is not a person's, or not one that succeeded.
		run func(t *testing.T, ctx context.Context, root, leaf *cobra.Command, in TipInputs)
	}{
		{name: "failed command run by an agent", run: func(t *testing.T, ctx context.Context, root, leaf *cobra.Command, in TipInputs) {
			testutil.SetAgentEnv(t, "CLAUDECODE", "1")
			MaybeShowTip(ctx, leaf, errors.New("boom"), in)
		}},
		{name: "coding agent", run: func(t *testing.T, ctx context.Context, root, leaf *cobra.Command, in TipInputs) {
			testutil.SetAgentEnv(t, "CLAUDECODE", "1")
			MaybeShowTip(ctx, leaf, nil, in)
		}},
		{name: "Genie Code CLI", run: func(t *testing.T, ctx context.Context, root, leaf *cobra.Command, in TipInputs) {
			testutil.SetAgentEnv(t, "AI_AGENT", "genie")
			MaybeShowTip(ctx, leaf, nil, in)
		}},
		{name: "CI", run: func(t *testing.T, ctx context.Context, root, leaf *cobra.Command, in TipInputs) {
			in.CI = true
			MaybeShowTip(ctx, leaf, nil, in)
		}},
		{name: "piped stdout", run: func(t *testing.T, ctx context.Context, root, leaf *cobra.Command, in TipInputs) {
			io := cmdio.NewTestIOWith(nil, &bytes.Buffer{}, &bytes.Buffer{}, cmdio.TestOptions{StdinTTY: true, StderrTTY: true})
			MaybeShowTip(cmdio.InContext(ctx, io), leaf, nil, in)
		}},
		{name: "redirected stdin", run: func(t *testing.T, ctx context.Context, root, leaf *cobra.Command, in TipInputs) {
			io := cmdio.NewTestIOWith(nil, &bytes.Buffer{}, &bytes.Buffer{}, cmdio.TestOptions{StdoutTTY: true, StderrTTY: true})
			MaybeShowTip(cmdio.InContext(ctx, io), leaf, nil, in)
		}},
		{name: "JSON output", run: func(t *testing.T, ctx context.Context, root, leaf *cobra.Command, in TipInputs) {
			require.NoError(t, root.PersistentFlags().Set("output", "json"))
			MaybeShowTip(ctx, leaf, nil, in)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx, stderr := humanContext(t)
			root, leaf := newCommands()
			store := &memStore{state: TipState{HumanRuns: 2}}
			in := TipInputs{Update: store.update}

			tc.run(t, ctx, root, leaf, in)
			assert.Equal(t, 0, store.state.HumanRuns)

			// The next human run is the first of a new streak.
			testutil.SetAgentEnv(t)
			_, leaf = newCommands()
			MaybeShowTip(ctx, leaf, nil, in)
			assert.Equal(t, 1, store.state.HumanRuns)
			assert.Empty(t, stderr.String())
		})
	}
}

func TestMaybeShowTipIgnores(t *testing.T) {
	cases := []struct {
		name string
		// run makes a run that leaves the count alone.
		run func(t *testing.T, ctx context.Context, in TipInputs)
	}{
		{name: "failed command", run: func(t *testing.T, ctx context.Context, in TipInputs) {
			_, leaf := newCommands()
			MaybeShowTip(ctx, leaf, errors.New("boom"), in)
		}},
		{name: "help flag", run: func(t *testing.T, ctx context.Context, in TipInputs) {
			_, leaf := newCommands()
			leaf.InitDefaultHelpFlag()
			require.NoError(t, leaf.Flags().Set("help", "true"))
			MaybeShowTip(ctx, leaf, nil, in)
		}},
		{name: "command group", run: func(t *testing.T, ctx context.Context, in TipInputs) {
			_, leaf := newCommands()
			MaybeShowTip(ctx, leaf.Parent(), nil, in)
		}},
		{name: "root, as for --version", run: func(t *testing.T, ctx context.Context, in TipInputs) {
			root, _ := newCommands()
			MaybeShowTip(ctx, root, nil, in)
		}},
		{name: "shell completion", run: func(t *testing.T, ctx context.Context, in TipInputs) {
			root, _ := newCommands()
			complete := &cobra.Command{Use: cobra.ShellCompRequestCmd, Hidden: true}
			root.AddCommand(complete)
			io := cmdio.NewTestIOWith(nil, &bytes.Buffer{}, &bytes.Buffer{}, cmdio.TestOptions{StdinTTY: true, StderrTTY: true})
			MaybeShowTip(cmdio.InContext(ctx, io), complete, nil, in)
		}},
		{name: "version command", run: func(t *testing.T, ctx context.Context, in TipInputs) {
			root, _ := newCommands()
			version := &cobra.Command{Use: "version"}
			root.AddCommand(version)
			MaybeShowTip(ctx, version, nil, in)
		}},
		{name: "hidden command", run: func(t *testing.T, ctx context.Context, in TipInputs) {
			root, _ := newCommands()
			hidden := &cobra.Command{Use: "internal", Hidden: true}
			root.AddCommand(hidden)
			MaybeShowTip(ctx, hidden, nil, in)
		}},
		{name: "called by a tool", run: func(t *testing.T, ctx context.Context, in TipInputs) {
			_, leaf := newCommands()
			in.CalledByTool = true
			MaybeShowTip(ctx, leaf, nil, in)
		}},
		{name: "agent features off", run: func(t *testing.T, ctx context.Context, in TipInputs) {
			_, leaf := newCommands()
			MaybeShowTip(env.Set(ctx, "DATABRICKS_CLI_DISABLE_AGENT_FEATURES", "1"), leaf, nil, in)
		}},
		{name: "not an agent", run: func(t *testing.T, ctx context.Context, in TipInputs) {
			_, leaf := newCommands()
			MaybeShowTip(env.Set(ctx, "DATABRICKS_NOT_AN_AGENT", "1"), leaf, nil, in)
		}},
		{name: "Databricks Runtime", run: func(t *testing.T, ctx context.Context, in TipInputs) {
			_, leaf := newCommands()
			MaybeShowTip(dbr.MockRuntime(ctx, dbr.Environment{IsDbr: true, Version: "15.4"}), leaf, nil, in)
		}},
		{name: "root in another user's home", run: func(t *testing.T, ctx context.Context, in TipInputs) {
			_, leaf := newCommands()
			in.RootInUserHome = true
			MaybeShowTip(ctx, leaf, nil, in)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx, stderr := humanContext(t)
			store := &memStore{state: TipState{HumanRuns: 2}}
			in := TipInputs{Update: func(ctx context.Context, change func(*TipState) bool) error {
				t.Fatal("an ignored run read the state")
				return nil
			}}
			tc.run(t, ctx, in)

			// The streak goes on: the next human run shows the tip.
			_, leaf := newCommands()
			MaybeShowTip(ctx, leaf, nil, TipInputs{Update: store.update})
			assert.Equal(t, wantTip, stderr.String())
		})
	}
}

func TestMaybeShowTipNotWhenInstalled(t *testing.T) {
	ctx, stderr := humanContext(t)
	dir := t.TempDir()
	name := Binary
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"), 0o755))
	t.Setenv("PATH", dir)
	_, leaf := newCommands()
	store := &memStore{state: TipState{HumanRuns: 2}}

	MaybeShowTip(ctx, leaf, nil, TipInputs{Update: store.update})
	assert.Empty(t, stderr.String())
	assert.Equal(t, TipState{HumanRuns: humanRunsForTip}, store.state)
}

// A state that cannot be read or saved shows no tip, which would otherwise
// show on every run.
func TestMaybeShowTipNotWhenTheStateFails(t *testing.T) {
	ctx, stderr := humanContext(t)
	_, leaf := newCommands()
	in := TipInputs{Update: func(ctx context.Context, change func(*TipState) bool) error {
		s := TipState{HumanRuns: 2}
		change(&s)
		return errors.New("state locked")
	}}

	MaybeShowTip(ctx, leaf, nil, in)
	assert.Empty(t, stderr.String())
}
