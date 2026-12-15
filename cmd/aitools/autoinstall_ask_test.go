package aitools

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/aitools/agents"
	"github.com/databricks/cli/libs/aitools/installer"
	"github.com/databricks/cli/libs/aitools/installer/consent"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/dbr"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/skills"
	"github.com/databricks/cli/libs/telemetry"
	"github.com/databricks/cli/libs/telemetry/protos"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// unaskedState is the state of a treatment-arm machine whose user never
// answered and was never asked.
const unaskedState = `{"id": "treatment-machine"}`

// cursorCard is the card shown above the question for a machine where only
// Cursor would get the tools, as plain text. cmdio writes stderr through a
// writer that re-encodes styles for the terminal's color profile, so the
// tests compare the output with its escapes stripped and check the styling
// on its own.
const cursorCard = "\n" +
	"  ✦ Make your coding agents work better with Databricks\n" +
	"\n" +
	"  Install Databricks AI tools for Cursor.\n" +
	"\n" +
	"  Skills update automatically. To update plugins, run: databricks aitools update\n" +
	"  To turn off automatic installs and updates: databricks aitools auto-install disable\n" +
	"\n"

// installQuestion is the line below the card that takes the answer. It is
// the only line asked again.
const installQuestion = "  Install? [y/n]: "

// cursorQuestion is the question for a machine where only Cursor would get
// the tools, as it is shown first: the card and the line that takes the
// answer.
const cursorQuestion = cursorCard + installQuestion

// loginTerminal says which streams of a login are not terminals.
type loginTerminal struct {
	stdinPiped       bool
	stdoutRedirected bool
	stderrRedirected bool
	// dumb is TERM=dumb, which TestOptions cannot express.
	dumb bool
}

// loginContext returns the context of a login whose stdin reads in, and its
// stdout and stderr.
func loginContext(t *testing.T, in io.Reader, term loginTerminal) (ctx context.Context, stdout, stderr *bytes.Buffer) {
	stdout, stderr = &bytes.Buffer{}, &bytes.Buffer{}
	if term.dumb {
		// Only NewIO reads TERM=dumb, from the environment the case sets. It
		// is the one case that keeps the FakeTTY writers, which mark the
		// streams as terminals so that TERM is the only reason not to ask.
		ctx = cmdio.InContext(t.Context(), cmdio.NewIO(t.Context(), flags.OutputText, cmdio.FakeTTYReader(in), cmdio.FakeTTY(stdout), cmdio.FakeTTY(stderr), "", ""))
	} else {
		ctx = cmdio.InContext(t.Context(), cmdio.NewTestIOWith(in, stdout, stderr, cmdio.TestOptions{
			StdinTTY:  !term.stdinPiped,
			StdoutTTY: !term.stdoutRedirected,
			StderrTTY: !term.stderrRedirected,
		}))
	}
	ctx = dbr.MockRuntime(ctx, dbr.Environment{})
	// The records that the root command gives each execution.
	ctx = consent.WithDeclineRecord(installer.WithInstallRecord(ctx))
	return telemetry.WithNewLogger(ctx), stdout, stderr
}

// stubGate replaces the gate lookup with one that answers on and err, checks
// that the lookup has the time limit of the hook's, and returns the number of
// lookups.
func stubGate(t *testing.T, on bool, err error) *int {
	lookups := 0
	t.Cleanup(func() { gateOn = installer.GateOn })
	gateOn = func(ctx context.Context, version string) (bool, error) {
		lookups++
		assert.Equal(t, "1.30.0", version)
		deadline, ok := ctx.Deadline()
		if assert.True(t, ok, "the lookup has a time limit") {
			assert.LessOrEqual(t, time.Until(deadline), gateTimeout)
		}
		return on, err
	}
	return &lookups
}

// readState returns the state file as it is on disk.
func readState(t *testing.T, home string) string {
	data, err := os.ReadFile(filepath.Join(home, ".databricks", "aitools", "auto-install.json"))
	require.NoError(t, err)
	return string(data)
}

// The question at login, in a terminal on a release build of a version whose
// gate is on, with Cursor's config dir present. Each case that does not ask
// stores nothing and leaves the state file as it was; only a stored ID decides
// the holdout before the gate lookup (see TestAskAtLoginSavesTheID). A shown
// question logs the consent event with its answer.
func TestAskAtLogin(t *testing.T) {
	tests := []struct {
		name  string
		state string
		input string
		env   []string
		term  loginTerminal
		// noAgents removes Cursor's config dir, so no agent would get the
		// tools. installed saves global install state, and installState
		// writes the global install state file instead.
		noAgents     bool
		installed    bool
		installState string
		gateOff      bool
		gateErr      error

		// wantState is the state after the question; nil when nothing
		// changes.
		wantState   *consent.State
		wantAnswer  consent.Status
		wantStderr  string
		wantLookups int
	}{
		{
			// The question has no default, so an Enter typed while the
			// login ran cannot agree.
			name:        "Enter does not agree",
			input:       "\n",
			wantState:   &consent.State{ConsentAsked: true, ID: "treatment-machine"},
			wantAnswer:  consent.Unknown,
			wantLookups: 1,
		},
		{
			name:       "Enter asks again",
			input:      "\n\ny\n",
			wantState:  &consent.State{ConsentAsked: true, ID: "treatment-machine"},
			wantAnswer: consent.Given,
			// The card is shown once; only the line that takes the answer
			// is asked again.
			wantStderr:  cursorQuestion + installQuestion + installQuestion,
			wantLookups: 1,
		},
		{
			// The install after a "yes" stores the consent.
			name:        "yes agrees",
			input:       "Y\n",
			wantState:   &consent.State{ConsentAsked: true, ID: "treatment-machine"},
			wantAnswer:  consent.Given,
			wantLookups: 1,
		},
		{
			name:        "no opts out",
			input:       "no\n",
			wantState:   &consent.State{OptedOut: true, ConsentAsked: true, ID: "treatment-machine"},
			wantAnswer:  consent.OptedOut,
			wantStderr:  "  Skipped. You won't be asked again; to install Databricks AI tools later, run: databricks aitools install",
			wantLookups: 1,
		},
		{
			name:        "closed stdin leaves the consent unknown",
			input:       "",
			wantState:   &consent.State{ConsentAsked: true, ID: "treatment-machine"},
			wantAnswer:  consent.Unknown,
			wantLookups: 1,
		},
		{
			name:        "an answer that is neither yes nor no leaves the consent unknown",
			input:       "git status\n",
			wantState:   &consent.State{ConsentAsked: true, ID: "treatment-machine"},
			wantAnswer:  consent.Unknown,
			wantStderr:  "  Skipped. To install Databricks AI tools later, run: databricks aitools install",
			wantLookups: 1,
		},
		{
			// A login with stdout redirected or piped is not watched at a
			// terminal: nothing is asked or recorded, so a later login from a
			// terminal still asks.
			name:  "stdout must be a terminal",
			input: "y\n",
			term:  loginTerminal{stdoutRedirected: true},
		},
		{
			// The version history does not matter: a "yes" installs on the
			// next version at the latest.
			name:        "a settled version still asks",
			state:       `{"id": "treatment-machine", "last_version": "1.30.0"}`,
			input:       "y\n",
			wantState:   &consent.State{LastVersion: "1.30.0", ConsentAsked: true, ID: "treatment-machine"},
			wantAnswer:  consent.Given,
			wantLookups: 1,
		},
		{name: "piped stdin does not ask", input: "\n", term: loginTerminal{stdinPiped: true}},
		{name: "redirected stderr does not ask", input: "\n", term: loginTerminal{stderrRedirected: true}},
		{name: "TERM=dumb does not ask", input: "\n", term: loginTerminal{dumb: true}, env: []string{"TERM", "dumb"}},
		{name: "a coding agent does not ask", input: "\n", env: []string{"CLAUDECODE", "1"}},
		{name: "the agent features switch does not ask", input: "\n", env: []string{skills.AgentFeaturesDisabledEnv, "1"}},
		{name: "DATABRICKS_NOT_AN_AGENT does not ask", input: "\n", env: []string{"DATABRICKS_NOT_AN_AGENT", "1"}},
		{name: "CI does not ask", input: "\n", env: []string{"CI", "true"}},
		{name: "the environment opt-out does not ask", input: "\n", env: []string{consent.EnvVar, "false"}},
		{name: "a development build does not ask", input: "\n", env: []string{"DATABRICKS_AITOOLS_AUTO_INSTALL_CLI_VERSION", "1.30.0-dev+abcdef123456"}},
		{name: "a turned off cache does not ask", input: "\n", env: []string{"DATABRICKS_CACHE_ENABLED", "false"}},
		{name: "consent given does not ask", state: `{"id": "treatment-machine", "consented": true}`, input: "\n"},
		{name: "an opt-out does not ask", state: `{"id": "treatment-machine", "opted_out": true}`, input: "\n"},
		{name: "asked before does not ask", state: `{"id": "treatment-machine", "consent_asked": true}`, input: "\n"},
		{name: "an unreadable state does not ask", state: "not json", input: "\n"},
		{name: "no coding agent does not ask", noAgents: true, input: "\n"},
		{
			// It is updated, and its consent stored, by the run after the
			// command.
			name:      "an existing installation does not ask",
			installed: true,
			input:     "\n",
		},
		{name: "a planning failure does not ask", installState: "not json", input: "\n"},
		{name: "the holdout does not ask, without a gate lookup", state: `{"id": "holdout-machine"}`, input: "\n"},
		{name: "a gate that is off does not ask", gateOff: true, input: "\n", wantLookups: 1},
		{name: "a failed gate lookup does not ask and records nothing", gateErr: errors.New("the compatibility manifest could not be fetched"), input: "\n", wantLookups: 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			state := tc.state
			if state == "" {
				state = unaskedState
			}
			home := setupAutoInstallHome(t, state, tc.env...)
			if tc.noAgents {
				require.NoError(t, os.RemoveAll(filepath.Join(home, ".cursor")))
			}
			dir := filepath.Join(home, ".databricks", "aitools", "skills")
			if tc.installed {
				require.NoError(t, installer.SaveState(dir, &installer.InstallState{SchemaVersion: installer.CurrentSchemaVersion, Skills: map[string]string{"databricks-test": "1.0.0"}}))
			}
			if tc.installState != "" {
				require.NoError(t, os.MkdirAll(dir, 0o755))
				require.NoError(t, os.WriteFile(filepath.Join(dir, ".state.json"), []byte(tc.installState), 0o600))
			}
			lookups := stubGate(t, !tc.gateOff, tc.gateErr)
			ctx, stdout, stderr := loginContext(t, strings.NewReader(tc.input), tc.term)

			got := askAtLogin(ctx, "test")

			assert.Empty(t, stdout.String())
			asked := tc.wantState != nil
			assert.Equal(t, asked, got.Asked)
			assert.Equal(t, asked, strings.Contains(ansi.Strip(stderr.String()), cursorQuestion), "prompted; stderr: %q", stderr.String())
			if asked && tc.term == (loginTerminal{}) {
				assert.Contains(t, stderr.String(), "\x1b[1m", "the card is styled on a terminal")
			}
			assert.Equal(t, tc.wantAnswer, got.Answer)
			// The question stores a "no"; the install after a "yes" stores the consent.
			assert.Equal(t, tc.wantAnswer == consent.OptedOut, got.Stored, "the answer is stored")
			assert.Equal(t, consent.Unknown, got.Previous)
			assert.Nil(t, got.Signal)
			if tc.wantStderr != "" {
				assert.Contains(t, ansi.Strip(stderr.String()), tc.wantStderr)
			}
			assert.Equal(t, tc.wantLookups, *lookups, "gate lookups")
			if asked {
				s, err := consent.Load(ctx)
				require.NoError(t, err)
				assert.Equal(t, *tc.wantState, s)
			} else {
				assert.Equal(t, state, readState(t, home), "the state file is unchanged")
			}
			assert.Equal(t, tc.wantAnswer == consent.OptedOut, consent.Declined(ctx), "the execution honors a no")
			// The question logs its answer when it was shown, except a "yes":
			// the install after it logs that one.
			var wantEvents []protos.DatabricksCliLog
			if asked && tc.wantAnswer != consent.Given {
				wantEvents = []protos.DatabricksCliLog{consentEvent(protos.AitoolsConsentOccasionAuthLoginQuestion, loginAnswerType[tc.wantAnswer], protos.AitoolsStoredConsentUnknown)}
			}
			assert.Equal(t, wantEvents, consentEvents(ctx))
			assert.Len(t, telemetry.BufferedEvents(ctx), len(wantEvents), "the question logs no other event")
			_, err := os.Stat(filepath.Join(home, ".cursor", "skills"))
			assert.ErrorIs(t, err, os.ErrNotExist, "the question installs nothing")
		})
	}
}

// loginAnswerType is the answer that the consent event of the question reports
// for each answer it got.
var loginAnswerType = map[consent.Status]protos.AitoolsConsentAnswer{
	consent.Given:    protos.AitoolsConsentAnswerConsented,
	consent.OptedOut: protos.AitoolsConsentAnswerOptedOut,
	consent.Unknown:  protos.AitoolsConsentAnswerUnanswered,
}

// A machine without a stored ID draws one only once the gate is known to be
// on, and stores it, so that its holdout bucket stays the same for the run
// after the question and for every later login. A gate that is off or a
// failed lookup records nothing.
func TestAskAtLoginSavesTheID(t *testing.T) {
	tests := []struct {
		name    string
		drawn   string
		gateOff bool
		gateErr error
		// wantState is the state after the question; nil when nothing
		// changes.
		wantState *consent.State
		wantAsked bool
	}{
		{
			name:      "treatment",
			drawn:     "treatment-machine",
			wantState: &consent.State{ConsentAsked: true, ID: "treatment-machine"},
			wantAsked: true,
		},
		{
			name:      "holdout",
			drawn:     "holdout-machine",
			wantState: &consent.State{ID: "holdout-machine"},
		},
		{name: "gate off", drawn: "treatment-machine", gateOff: true},
		{name: "failed gate lookup", drawn: "treatment-machine", gateErr: errors.New("the compatibility manifest could not be fetched")},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			home := setupAutoInstallHome(t, "{}")
			stubGate(t, !tc.gateOff, tc.gateErr)
			t.Cleanup(func() { newID = installer.NewID })
			newID = func() string { return tc.drawn }
			ctx, _, stderr := loginContext(t, strings.NewReader("y\n"), loginTerminal{})

			got := askAtLogin(ctx, "test")

			assert.Equal(t, tc.wantAsked, got.Asked)
			assert.Equal(t, tc.wantAsked, strings.Contains(ansi.Strip(stderr.String()), cursorQuestion))
			if tc.wantState == nil {
				assert.Equal(t, "{}", readState(t, home), "the state file is unchanged")
				return
			}
			s, err := consent.Load(ctx)
			require.NoError(t, err)
			assert.Equal(t, *tc.wantState, s)
		})
	}
}

// An opt-out stored while the question waited, by `aitools auto-install
// disable` in another terminal say, stays after a "yes": the question stores
// nothing for a "yes", and the install keeps an opt-out (see
// installer.TestInstallerRunStoresTheConsent).
func TestAskAtLoginKeepsAnOptOutStoredWhileItWaits(t *testing.T) {
	setupAutoInstallHome(t, unaskedState)
	ctx, _, _ := loginContext(t, strings.NewReader("y\n"), loginTerminal{})
	// The question starts catching Ctrl+C after it recorded that it asks,
	// right before it waits for the answer.
	origNotify := notifyInterrupt
	t.Cleanup(func() { notifyInterrupt = origNotify })
	notifyInterrupt = func(ctx context.Context, sigs ...os.Signal) (context.Context, func() os.Signal) {
		_, err := consent.Set(ctx, consent.OptedOut)
		require.NoError(t, err)
		return origNotify(ctx, sigs...)
	}

	got := askConsent(ctx, []string{"Cursor"}, "test")

	assert.True(t, got.Asked)
	assert.Equal(t, consent.Given, got.Answer)
	assert.False(t, got.Stored)
	s, err := consent.Load(ctx)
	require.NoError(t, err)
	assert.Equal(t, consent.State{OptedOut: true, ConsentAsked: true, ID: "treatment-machine"}, s)
	assert.Empty(t, telemetry.BufferedEvents(ctx))
}

// A "yes" installs also when an opt-out was stored while the question waited:
// the install keeps the opt-out, and logs the "yes" with the opt-out it found.
func TestAskAtLoginInstallsOverAnOptOutStoredWhileItWaits(t *testing.T) {
	home := setupAutoInstallHome(t, unaskedState)
	stubGate(t, true, nil)
	// The question starts catching Ctrl+C after it recorded that it asks,
	// right before it waits for the answer; the install catches it next.
	origNotify := notifyInterrupt
	t.Cleanup(func() { notifyInterrupt = origNotify })
	calls := 0
	notifyInterrupt = func(ctx context.Context, sigs ...os.Signal) (context.Context, func() os.Signal) {
		calls++
		if calls == 1 {
			_, err := consent.Set(ctx, consent.OptedOut)
			require.NoError(t, err)
		}
		return origNotify(ctx, sigs...)
	}
	ctx, _, _ := loginContext(t, strings.NewReader("y\n"), loginTerminal{})
	cmd := &cobra.Command{Use: "login"}
	cmd.SetContext(ctx)

	assert.Nil(t, AskAtLogin(cmd, "test"))

	assert.FileExists(t, filepath.Join(home, ".cursor", "skills", "databricks-test", "SKILL.md"))
	s, err := consent.Load(ctx)
	require.NoError(t, err)
	assert.Equal(t, consent.OptedOut, s.Consent(), "the opt-out stays")
	assert.Equal(t, []protos.DatabricksCliLog{
		consentEvent(protos.AitoolsConsentOccasionAuthLoginQuestion, protos.AitoolsConsentAnswerConsented, protos.AitoolsStoredConsentOptedOut),
	}, consentEvents(ctx))
}

// A state that cannot be written after the question does not stop the install
// after a "yes": it runs unrecorded, and says what each agent got.
func TestAskAtLoginInstallsWhenTheStateCannotBeWritten(t *testing.T) {
	home := setupAutoInstallHome(t, unaskedState)
	stubGate(t, true, nil)
	// The question catches Ctrl+C first, the install after it next.
	origNotify := notifyInterrupt
	t.Cleanup(func() { notifyInterrupt = origNotify })
	calls := 0
	notifyInterrupt = func(ctx context.Context, sigs ...os.Signal) (context.Context, func() os.Signal) {
		calls++
		if calls == 2 {
			// A directory where the lock of the state belongs: no state can
			// be read or written.
			lockPath := filepath.Join(home, ".databricks", "aitools", "auto-install.json.lock")
			require.NoError(t, os.Remove(lockPath))
			require.NoError(t, os.MkdirAll(lockPath, 0o755))
		}
		return origNotify(ctx, sigs...)
	}
	ctx, _, stderr := loginContext(t, strings.NewReader("y\n"), loginTerminal{})
	cmd := &cobra.Command{Use: "login"}
	cmd.SetContext(ctx)

	assert.Nil(t, AskAtLogin(cmd, "test"))

	assert.FileExists(t, filepath.Join(home, ".cursor", "skills", "databricks-test", "SKILL.md"))
	out := ansi.Strip(stderr.String())
	assert.Contains(t, out, afterYesRows("✓ Cursor  1 skill", "Remove anytime: databricks aitools uninstall"))
	assert.NotContains(t, out, notInstalledAfterYes)
}

// unansweredStdin is a stdin that nobody writes to. It closes read when the
// question first reads it, which cmdio.Ask does only after it printed the
// question.
type unansweredStdin struct {
	io.Reader
	read     chan struct{}
	markRead func()
}

func newUnansweredStdin(r io.Reader) *unansweredStdin {
	read := make(chan struct{})
	return &unansweredStdin{Reader: r, read: read, markRead: sync.OnceFunc(func() { close(read) })}
}

func (u *unansweredStdin) Read(p []byte) (int, error) {
	u.markRead()
	return u.Reader.Read(p)
}

// Nobody answers within promptTimeout: the consent stays unknown, and the
// question is recorded as asked.
func TestAskAtLoginTimesOut(t *testing.T) {
	setupAutoInstallHome(t, unaskedState)
	stubGate(t, true, nil)
	t.Cleanup(func() { promptTimeout = time.Minute })
	promptTimeout = 10 * time.Millisecond
	r, w := io.Pipe()
	t.Cleanup(func() { _ = w.Close() })
	stdin := newUnansweredStdin(r)
	// The question prints from a goroutine that outlives the timeout, so it
	// can write while the login ends the question's line (see lockedBuffer in
	// mcp_serve_test.go).
	var stderr lockedBuffer
	ctx := cmdio.InContext(t.Context(), cmdio.NewTestIO(stdin, io.Discard, &stderr))
	ctx = telemetry.WithNewLogger(dbr.MockRuntime(ctx, dbr.Environment{}))

	got := askAtLogin(ctx, "test")

	assert.True(t, got.Asked)
	assert.Equal(t, consent.Unknown, got.Answer)
	// Under load the timeout can end the wait before that goroutine printed.
	select {
	case <-stdin.read:
	case <-time.After(10 * time.Second):
		t.Fatal("the question was never printed")
	}
	// The login then ends the question's line: after the question, or before
	// it when the timeout ended the wait before that goroutine printed.
	assert.Contains(t, []string{
		cursorQuestion + "\n",
		cursorCard + "\n" + installQuestion,
	}, ansi.Strip(stderr.String()))
	s, err := consent.Load(ctx)
	require.NoError(t, err)
	assert.Equal(t, consent.State{ConsentAsked: true, ID: "treatment-machine"}, s)
	assert.Equal(t, []protos.DatabricksCliLog{
		consentEvent(protos.AitoolsConsentOccasionAuthLoginQuestion, protos.AitoolsConsentAnswerUnanswered, protos.AitoolsStoredConsentUnknown),
	}, telemetry.BufferedEvents(ctx))
}

// Two logins that would ask at once: only the first asks.
func TestAskAtLoginAsksOnce(t *testing.T) {
	setupAutoInstallHome(t, unaskedState)
	stubGate(t, true, nil)
	ctx, _, stderr := loginContext(t, strings.NewReader(""), loginTerminal{})
	marked, err := consent.MarkAsked(ctx)
	require.NoError(t, err)
	require.True(t, marked)

	assert.False(t, askConsent(ctx, []string{"Cursor"}, "test").Asked)
	assert.NotContains(t, stderr.String(), "Databricks AI tools for")
}

// With mixed agents detected, the card names them all in one line.
func TestAskAtLoginNamesMixedAgents(t *testing.T) {
	home := setupAutoInstallHome(t, unaskedState)
	require.NoError(t, os.MkdirAll(filepath.Join(home, ".claude"), 0o755))
	fakeBinsOnPath(t, "claude")
	setAgentCLIsStoppable(t, true)
	stubGate(t, true, nil)
	ctx, _, stderr := loginContext(t, strings.NewReader("no\n"), loginTerminal{})

	got := askAtLogin(ctx, "test")

	assert.True(t, got.Asked)
	assert.Contains(t, stderr.String(), "  Install Databricks AI tools for Claude Code and Cursor.\n")
}

// newLoginStandIn returns a stand-in for `databricks auth login` that saves
// nothing, prints the line the login prints, and then runs the root.AfterLogin
// hook as the login does. Run it in a tree with root.WithAfterLogin(AskAtLogin),
// as main.go registers it.
func newLoginStandIn() root.CommandSpec {
	return root.CommandSpec{
		Use:   "auth",
		Short: "auth commands",
		Build: func(ctx context.Context, cmd *cobra.Command) {
			cmd.AddCommand(&cobra.Command{Use: "login", RunE: func(cmd *cobra.Command, args []string) error {
				cmdio.LogString(cmd.Context(), "Profile test was successfully saved")
				root.RunAfterLogin(cmd, "test")
				return nil
			}})
		},
	}
}

// After a "yes", the login installs the tools and prints what each agent got.
// It is an install, not an auto-updater run: it counts no attempt and settles
// no version, and the run after the same login does nothing, also when the
// install failed. A later run repairs a failed install.
func TestAskAtLoginInstallsAfterAYes(t *testing.T) {
	tests := []struct {
		name  string
		input string
		// state is the stored state before the login; unaskedState if empty.
		state string
		// failInstall makes the skills download fail.
		failInstall bool
		// holdLock makes another CLI process hold the auto-install lock.
		holdLock    bool
		wantInstall bool
		// wantFailure is set when the run says it installed nothing.
		wantFailure bool
		wantState   consent.State
		wantOutcome []protos.AitoolsAutoInstallOutcome
	}{
		{
			name:        "yes",
			input:       "y\n",
			wantInstall: true,
			wantState:   consent.State{Consented: true, ConsentAsked: true, ID: "treatment-machine"},
		},
		{
			// A run settled the version before the user agreed (with the gate
			// off, say) and installed nothing, so the yes still installs.
			name:        "yes, after the version was settled",
			input:       "y\n",
			state:       `{"id": "treatment-machine", "last_version": "1.30.0", "last_run": "2026-01-02T03:04:05Z"}`,
			wantInstall: true,
			wantState:   consent.State{LastVersion: "1.30.0", LastRun: autoInstallTestNow, Consented: true, ConsentAsked: true, ID: "treatment-machine"},
		},
		{
			// A run failed to look the gate up before the user agreed and
			// started no install, so the yes still installs.
			name:        "yes, after a failed gate lookup",
			input:       "y\n",
			state:       `{"id": "treatment-machine", "last_version": "1.30.0", "attempts": 3, "last_run": "2026-01-02T03:04:05Z"}`,
			wantInstall: true,
			wantState:   consent.State{LastVersion: "1.30.0", Attempts: 3, LastRun: autoInstallTestNow, Consented: true, ConsentAsked: true, ID: "treatment-machine"},
		},
		{
			// The failed install leaves the record of the failed gate lookup
			// alone: a run repairs the install once that cycle is over.
			name:        "yes, after a failed gate lookup, and the install fails",
			input:       "y\n",
			state:       `{"id": "treatment-machine", "last_version": "1.30.0", "attempts": 3, "last_run": "2026-01-02T03:04:05Z"}`,
			failInstall: true,
			wantFailure: true,
			wantState:   consent.State{LastVersion: "1.30.0", Attempts: 3, LastRun: autoInstallTestNow, Consented: true, ConsentAsked: true, Installing: true, ID: "treatment-machine"},
		},
		{
			// The user waits for the answer to take effect, so a failure
			// is shown. A later run repairs the install.
			name:        "yes, and the install fails",
			input:       "y\n",
			failInstall: true,
			wantFailure: true,
			wantState:   consent.State{Consented: true, ConsentAsked: true, Installing: true, ID: "treatment-machine"},
		},
		{
			// Another CLI process runs auto-install, so this run installs
			// nothing and says so.
			name:        "yes, while another process holds the lock",
			input:       "y\n",
			holdLock:    true,
			wantFailure: true,
			wantState:   consent.State{Consented: true, ConsentAsked: true, ID: "treatment-machine"},
		},
		{
			// The opt-out settles the version, as it does on any run.
			name:        "no",
			input:       "n\n",
			wantState:   consent.State{LastVersion: "1.30.0", LastRun: autoInstallTestNow, OptedOut: true, ConsentAsked: true, ID: "treatment-machine"},
			wantOutcome: []protos.AitoolsAutoInstallOutcome{protos.AitoolsAutoInstallOutcomeSkippedOptOut},
		},
		{
			name:      "no answer",
			input:     "",
			wantState: consent.State{ConsentAsked: true, ID: "treatment-machine"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			state := tc.state
			if state == "" {
				state = unaskedState
			}
			home := setupAutoInstallHome(t, state)
			if tc.failInstall {
				t.Setenv("DATABRICKS_SKILLS_BASE_URL", "http://127.0.0.1:1")
			}
			if tc.holdLock {
				unlock, ok := consent.TryLock(t.Context())
				require.True(t, ok)
				t.Cleanup(unlock)
			}
			// The gate is read from the cached manifest that
			// setupAutoInstallHome writes.
			var events []protos.AitoolsAutoInstallOutcome
			var consents []protos.AitoolsConsentEvent
			cli := root.NewTree(t.Context(), root.WithAfterCommand(captureConsentEvents(captureAutoInstallEvents(autoUpdateAfterCommand, &events), &consents)), root.WithAfterLogin(AskAtLogin))
			cli.Add(newLoginStandIn())
			var stdout, stderr bytes.Buffer
			cli.SetIn(cmdio.FakeTTYReader(strings.NewReader(tc.input)))
			cli.SetOut(cmdio.FakeTTY(&stdout))
			cli.SetErr(cmdio.FakeTTY(&stderr))
			// The run's telemetry is buffered on the context of the command;
			// the upload at exit finds no workspace to send it to.

			err := cli.Execute(t.Context(), []string{"auth", "login"})

			require.NoError(t, err)
			assert.Empty(t, stdout.String())
			// The root command builds its own cmdio from these writers, so the
			// card's styling follows the environment; the assertions compare
			// the plain text. TestAskAtLogin checks the styling.
			out := ansi.Strip(stderr.String())
			saved := strings.Index(out, "Profile test was successfully saved")
			question := strings.Index(out, cursorQuestion)
			require.NotEqual(t, -1, saved)
			assert.Greater(t, question, saved, "the question follows the saved profile; stderr: %q", out)
			notice := strings.Index(out, "  ✓ Cursor  1 skill\n  Remove anytime: databricks aitools uninstall\n")
			if tc.wantInstall {
				assert.Greater(t, notice, question, "the notice follows the question; stderr: %q", out)
			} else {
				assert.Equal(t, -1, notice, "stderr: %q", out)
			}
			assert.Equal(t, tc.wantFailure, strings.Contains(out, notInstalledAfterYes), "stderr: %q", out)
			_, statErr := os.Stat(filepath.Join(home, ".cursor", "skills", "databricks-test", "SKILL.md"))
			assert.Equal(t, tc.wantInstall, statErr == nil, "Cursor has the skill")
			s, err := consent.Load(t.Context())
			require.NoError(t, err)
			assert.Equal(t, tc.wantState, s)
			assert.Equal(t, tc.wantOutcome, events)
			// Each login logs one consent event: the question logs a "no" or
			// no answer, the install after a "yes" logs the "yes", also when
			// it installs nothing.
			wantAnswer := map[string]protos.AitoolsConsentAnswer{
				"y\n": protos.AitoolsConsentAnswerConsented,
				"n\n": protos.AitoolsConsentAnswerOptedOut,
				"":    protos.AitoolsConsentAnswerUnanswered,
			}[tc.input]
			assert.Equal(t, []protos.AitoolsConsentEvent{{
				Occasion: protos.AitoolsConsentOccasionAuthLoginQuestion,
				Answer:   wantAnswer,
				Previous: protos.AitoolsStoredConsentUnknown,
			}}, consents)
		})
	}
}

// captureConsentEvents wraps after so each consent event buffered on the
// command context is appended to events.
func captureConsentEvents(after root.AfterCommand, events *[]protos.AitoolsConsentEvent) root.AfterCommand {
	return func(ctx context.Context, cmd *cobra.Command) os.Signal {
		sig := after(ctx, cmd)
		for _, e := range telemetry.BufferedEvents(ctx) {
			if e := e.AitoolsConsentEvent; e != nil {
				*events = append(*events, *e)
			}
		}
		return sig
	}
}

// captureAutoInstallEvents wraps after so the outcome of each auto-install
// event buffered on the command context is appended to events.
func captureAutoInstallEvents(after root.AfterCommand, events *[]protos.AitoolsAutoInstallOutcome) root.AfterCommand {
	return func(ctx context.Context, cmd *cobra.Command) os.Signal {
		sig := after(ctx, cmd)
		for _, e := range telemetry.BufferedEvents(ctx) {
			if e := e.AitoolsAutoInstallEvent; e != nil {
				*events = append(*events, e.Outcome)
			}
		}
		return sig
	}
}

// Ctrl+C right after the question was answered ends it as Ctrl+C at the
// question does: the consent stays unknown, the question is recorded as
// asked, and the run after the login returns the signal without installing,
// for the CLI to end by.
func TestAskAtLoginStopsWhenInterruptedAfterAnAnswer(t *testing.T) {
	home := setupAutoInstallHome(t, unaskedState)
	stubGate(t, true, nil)
	origNotify := notifyInterrupt
	t.Cleanup(func() { notifyInterrupt = origNotify })
	var caught []os.Signal
	notifyInterrupt = func(ctx context.Context, sigs ...os.Signal) (context.Context, func() os.Signal) {
		caught = sigs
		// The question reads the answer, and then Ctrl+C arrives.
		return ctx, func() os.Signal { return os.Interrupt }
	}
	ctx, _, stderr := loginContext(t, strings.NewReader("y\n"), loginTerminal{})
	cmd := &cobra.Command{Use: "login"}
	cmd.SetContext(ctx)

	sig := AskAtLogin(cmd, "test")

	assert.Equal(t, []os.Signal{os.Interrupt}, caught)
	assert.Equal(t, os.Interrupt, sig)
	assert.Contains(t, ansi.Strip(stderr.String()), cursorQuestion)
	assert.NoDirExists(t, filepath.Join(home, ".cursor", "skills"))
	s, err := consent.Load(ctx)
	require.NoError(t, err)
	assert.Equal(t, consent.State{ConsentAsked: true, ID: "treatment-machine"}, s)
	// The run after the login reports nothing; the question reports that it
	// got no answer.
	assert.Equal(t, []protos.DatabricksCliLog{
		consentEvent(protos.AitoolsConsentOccasionAuthLoginQuestion, protos.AitoolsConsentAnswerUnanswered, protos.AitoolsStoredConsentUnknown),
	}, telemetry.BufferedEvents(ctx))
}

// A panic in the question is recovered: the login goes on as if it was not
// asked.
func TestAskAtLoginRecoversFromAPanic(t *testing.T) {
	home := setupAutoInstallHome(t, unaskedState)
	t.Cleanup(func() { gateOn = installer.GateOn })
	gateOn = func(context.Context, string) (bool, error) { panic("boom") }
	ctx, stdout, stderr := loginContext(t, strings.NewReader("\n"), loginTerminal{})
	cmd := &cobra.Command{Use: "login"}
	cmd.SetContext(ctx)

	assert.NotPanics(t, func() { AskAtLogin(cmd, "test") })
	assert.Empty(t, stdout.String())
	assert.Empty(t, stderr.String())
	assert.Equal(t, unaskedState, readState(t, home))
}

// A panic once the question is shown is recovered too, and the question is
// logged as unanswered. The run still uploads it with the saved profile.
func TestAskAtLoginLogsAPanicAfterTheQuestionWasShown(t *testing.T) {
	setupAutoInstallHome(t, unaskedState)
	stubGate(t, true, nil)
	resolved, _ := stubBoundUploadConfig(t, nil)
	origNotify := notifyInterrupt
	t.Cleanup(func() { notifyInterrupt = origNotify })
	// The question starts catching Ctrl+C after it recorded that it asks.
	notifyInterrupt = func(context.Context, ...os.Signal) (context.Context, func() os.Signal) { panic("boom") }
	ctx, _, _ := loginContext(t, strings.NewReader("y\n"), loginTerminal{})
	cmd := &cobra.Command{Use: "login"}
	cmd.SetContext(ctx)

	assert.NotPanics(t, func() { AskAtLogin(cmd, "test") })
	s, err := consent.Load(ctx)
	require.NoError(t, err)
	assert.Equal(t, consent.State{ConsentAsked: true, ID: "treatment-machine"}, s)
	assert.Equal(t, []protos.DatabricksCliLog{
		consentEvent(protos.AitoolsConsentOccasionAuthLoginQuestion, protos.AitoolsConsentAnswerUnanswered, protos.AitoolsStoredConsentUnknown),
	}, telemetry.BufferedEvents(ctx))
	cfg, ok := telemetry.UploadConfig(ctx)
	require.True(t, ok, "the run uploads the event")
	assert.Same(t, resolved, cfg)
}

// A panic inside the install after a "yes" is recovered: the spinner is closed
// so cmdio.Wait returns, the signal handler is stopped, and the answer is still
// recorded so the automatic run after the login does nothing.
func TestAskAtLoginRecoversFromAPanicInTheInstall(t *testing.T) {
	home := setupAutoInstallHome(t, unaskedState)
	stubGate(t, true, nil)
	stubBoundUploadConfig(t, nil)
	origInstall := installSkillsForAgentsFn
	t.Cleanup(func() { installSkillsForAgentsFn = origInstall })
	installSkillsForAgentsFn = func(context.Context, installer.ManifestSource, []*agents.Agent, installer.InstallOptions) error {
		panic("boom in install")
	}
	origNotify := notifyInterrupt
	t.Cleanup(func() { notifyInterrupt = origNotify })
	var installStops int
	notifyCalls := 0
	notifyInterrupt = func(ctx context.Context, _ ...os.Signal) (context.Context, func() os.Signal) {
		notifyCalls++
		call := notifyCalls
		return ctx, func() os.Signal {
			if call == 2 {
				installStops++
			}
			return nil
		}
	}

	ctx, _, _ := loginContext(t, strings.NewReader("y\n"), loginTerminal{})
	ctx = installer.WithInstallRecord(ctx)
	cmd := &cobra.Command{Use: "login"}
	cmd.SetContext(ctx)

	assert.NotPanics(t, func() { AskAtLogin(cmd, "test") })
	// The spinner must be closed; otherwise cmdio.Wait would block forever.
	waited := make(chan struct{})
	go func() {
		cmdio.Wait(ctx)
		close(waited)
	}()
	select {
	case <-waited:
	case <-time.After(2 * time.Second):
		t.Fatal("cmdio.Wait blocked: spinner was not closed after panic in install")
	}
	assert.GreaterOrEqual(t, installStops, 1, "install signal handler must be stopped on panic")
	// The auto-updater after the login must not run another install.
	installSkillsForAgentsFn = func(context.Context, installer.ManifestSource, []*agents.Agent, installer.InstallOptions) error {
		t.Error("auto-updater ran after AskAtLogin already answered yes")
		return nil
	}
	assert.Nil(t, autoUpdateAfterCommand(ctx, cmd))
	assert.NoDirExists(t, filepath.Join(home, ".cursor", "skills"))
}

// Ctrl+C during the install after a "yes" in AskAtLogin returns the signal.
func TestAskAtLoginReturnsSignalFromInstall(t *testing.T) {
	setupAutoInstallHome(t, unaskedState)
	stubGate(t, true, nil)
	stubBoundUploadConfig(t, nil)
	origNotify := notifyInterrupt
	t.Cleanup(func() { notifyInterrupt = origNotify })
	notifyCalls := 0
	var cancelInstall context.CancelFunc
	notifyInterrupt = func(ctx context.Context, _ ...os.Signal) (context.Context, func() os.Signal) {
		notifyCalls++
		if notifyCalls == 1 {
			return ctx, func() os.Signal { return nil }
		}
		ictx, cancel := context.WithCancel(ctx)
		cancelInstall = cancel
		return ictx, func() os.Signal {
			cancel()
			return os.Interrupt
		}
	}
	origInstall := installSkillsForAgentsFn
	t.Cleanup(func() { installSkillsForAgentsFn = origInstall })
	installSkillsForAgentsFn = func(context.Context, installer.ManifestSource, []*agents.Agent, installer.InstallOptions) error {
		cancelInstall()
		return context.Canceled
	}

	ctx, _, _ := loginContext(t, strings.NewReader("y\n"), loginTerminal{})
	cmd := &cobra.Command{Use: "login"}
	cmd.SetContext(ctx)

	assert.Equal(t, os.Interrupt, AskAtLogin(cmd, "test"))
}

func TestParseConsentAnswer(t *testing.T) {
	for reply, want := range map[string]consent.Status{
		"":           consent.Unknown,
		"  \r":       consent.Unknown,
		"y":          consent.Given,
		"YES":        consent.Given,
		"n":          consent.OptedOut,
		" No ":       consent.OptedOut,
		"maybe":      consent.Unknown,
		"databricks": consent.Unknown,
	} {
		assert.Equal(t, want, parseConsentAnswer(reply), "reply %q", reply)
	}
}

// slowQuestionWriter is stderr that takes delay to write the line that takes
// the answer.
type slowQuestionWriter struct {
	lockedBuffer
	delay time.Duration
}

func (w *slowQuestionWriter) Write(p []byte) (int, error) {
	if strings.Contains(string(p), installQuestion) {
		time.Sleep(w.delay)
	}
	return w.lockedBuffer.Write(p)
}

// A "y" typed before the question does not agree even when showing the
// question takes longer than typedAheadWindow: the window starts once the
// question's write returns, so the "y", read at once after it, is discarded.
func TestAskConsentIgnoresAYesTypedBeforeASlowQuestion(t *testing.T) {
	setupAutoInstallHome(t, unaskedState)
	typedAheadWindow = 100 * time.Millisecond
	stderr := &slowQuestionWriter{delay: 3 * typedAheadWindow}
	ctx := cmdio.InContext(t.Context(), cmdio.NewTestIO(strings.NewReader("y\n"), io.Discard, stderr))

	got := askConsent(ctx, []string{"Cursor"}, "test")

	require.True(t, got.Asked)
	assert.Equal(t, consent.Unknown, got.Answer)
	assert.False(t, got.Stored)
	// The "y" is discarded, and stdin ends at the question asked again. The
	// card is shown once; only the line that takes the answer is asked again.
	assert.Equal(t, cursorQuestion+"\n"+installQuestion+"\n", ansi.Strip(stderr.String()))
	s, err := consent.Load(ctx)
	require.NoError(t, err)
	assert.Equal(t, consent.State{ConsentAsked: true, ID: "treatment-machine"}, s)
}

func TestJoinWithAnd(t *testing.T) {
	assert.Equal(t, "Cursor", joinWithAnd([]string{"Cursor"}))
	assert.Equal(t, "Claude Code and Cursor", joinWithAnd([]string{"Claude Code", "Cursor"}))
	assert.Equal(t, "Claude Code, Cursor, and Codex CLI", joinWithAnd([]string{"Claude Code", "Cursor", "Codex CLI"}))
}
