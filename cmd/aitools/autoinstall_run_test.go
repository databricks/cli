package aitools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/databricks/cli/libs/aitools/agents"
	"github.com/databricks/cli/libs/aitools/installer"
	"github.com/databricks/cli/libs/aitools/installer/consent"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/dbr"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/process"
	"github.com/databricks/cli/libs/skills"
	"github.com/databricks/cli/libs/telemetry"
	"github.com/databricks/cli/libs/telemetry/protos"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const autoInstallTestManifest = `{
  "version": "2",
  "updated_at": "2026-01-01T00:00:00Z",
  "skills": {
    "databricks-test": {"version": "1.0.0", "description": "Test skill", "files": ["SKILL.md"], "repo_dir": "skills"}
  }
}`

// autoInstallTestNow is the time of the runs setupAutoInstallHome prepares.
var autoInstallTestNow = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

// The hook asks nothing: on a machine whose user agreed, it installs whoever
// runs the CLI, also with no terminal and for a coding agent. These cases
// drive the hook the root command runs with each stream a test terminal or
// not; the rest of the terminal is detected as in a real run. Like the
// acceptance tests in acceptance/cmd/aitools/auto-install, they check only
// what the user and the backend see: the notice on stderr, the skills in
// Cursor's directory, the stored state and the telemetry event.
func TestAutoInstallWithConsent(t *testing.T) {
	tests := []struct {
		name  string
		state string
		// installState replaces the global install state file.
		installState string
		// unwritableSkillsDir puts a file where Cursor's skills directory
		// belongs, so Cursor cannot get the skills.
		unwritableSkillsDir bool
		env                 map[string]string
		// agent is a coding agent's env var, set to 1: the run is that
		// agent's call.
		agent string
		// stdinPiped, stdoutRedirected and stderrRedirected make that
		// stream not a terminal.
		stdinPiped       bool
		stdoutRedirected bool
		stderrRedirected bool

		wantSkills  bool
		wantState   consent.State
		wantOutcome protos.AitoolsAutoInstallOutcome
	}{
		{
			name:        "a terminal",
			wantSkills:  true,
			wantState:   consent.State{LastVersion: "1.30.0", LastRun: autoInstallTestNow, Consented: true, ID: "treatment-machine"},
			wantOutcome: protos.AitoolsAutoInstallOutcomeInstalled,
		},
		{
			name:             "stdout to a pager",
			stdoutRedirected: true,
			wantSkills:       true,
			wantState:        consent.State{LastVersion: "1.30.0", LastRun: autoInstallTestNow, Consented: true, ID: "treatment-machine"},
			wantOutcome:      protos.AitoolsAutoInstallOutcomeInstalled,
		},
		{
			// ssh, nohup, cron or an IDE extension.
			name:             "no terminal at all",
			stdinPiped:       true,
			stdoutRedirected: true,
			stderrRedirected: true,
			wantSkills:       true,
			wantState:        consent.State{LastVersion: "1.30.0", LastRun: autoInstallTestNow, Consented: true, ID: "treatment-machine"},
			wantOutcome:      protos.AitoolsAutoInstallOutcomeInstalled,
		},
		{
			name:             "a coding agent with no terminal",
			agent:            "CLAUDECODE",
			stdinPiped:       true,
			stdoutRedirected: true,
			stderrRedirected: true,
			wantSkills:       true,
			wantState:        consent.State{LastVersion: "1.30.0", LastRun: autoInstallTestNow, Consented: true, ID: "treatment-machine"},
			wantOutcome:      protos.AitoolsAutoInstallOutcomeInstalled,
		},
		{
			name:        "a coding agent in a terminal",
			agent:       "CURSOR_AGENT",
			wantSkills:  true,
			wantState:   consent.State{LastVersion: "1.30.0", LastRun: autoInstallTestNow, Consented: true, ID: "treatment-machine"},
			wantOutcome: protos.AitoolsAutoInstallOutcomeInstalled,
		},
		{
			name:        "a CLI process started by the CLI",
			env:         map[string]string{"DATABRICKS_CLI_SELF_EXEC": "1"},
			wantSkills:  true,
			wantState:   consent.State{LastVersion: "1.30.0", LastRun: autoInstallTestNow, Consented: true, ID: "treatment-machine"},
			wantOutcome: protos.AitoolsAutoInstallOutcomeInstalled,
		},
		{
			name:        "a retry",
			state:       `{"id": "treatment-machine", "consented": true, "last_version": "1.30.0", "attempts": 1}`,
			wantSkills:  true,
			wantState:   consent.State{LastVersion: "1.30.0", LastRun: autoInstallTestNow, Consented: true, ID: "treatment-machine"},
			wantOutcome: protos.AitoolsAutoInstallOutcomeInstalled,
		},
		{
			name:         "a planning failure is a failed attempt, retried later",
			installState: "not json",
			wantState:    consent.State{LastVersion: "1.30.0", Attempts: 1, LastAttempt: autoInstallTestNow, Consented: true, ID: "treatment-machine"},
			wantOutcome:  protos.AitoolsAutoInstallOutcomeFailed,
		},
		{
			// The failure goes only to the debug log, also in a terminal.
			name:        "a failed install is silent",
			env:         map[string]string{"DATABRICKS_SKILLS_BASE_URL": "http://127.0.0.1:1"},
			wantState:   consent.State{LastVersion: "1.30.0", Attempts: 1, LastAttempt: autoInstallTestNow, Consented: true, Installing: true, ID: "treatment-machine"},
			wantOutcome: protos.AitoolsAutoInstallOutcomeFailed,
		},
		{
			name:                "an agent that got no skills is a failed attempt, retried later",
			unwritableSkillsDir: true,
			agent:               "CLAUDECODE",
			stdinPiped:          true,
			stdoutRedirected:    true,
			stderrRedirected:    true,
			wantState:           consent.State{LastVersion: "1.30.0", Attempts: 1, LastAttempt: autoInstallTestNow, Consented: true, Installing: true, ID: "treatment-machine"},
			wantOutcome:         protos.AitoolsAutoInstallOutcomeFailed,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var agentEnv []string
			if tc.agent != "" {
				agentEnv = []string{tc.agent, "1"}
			}
			home := setupAutoInstallHome(t, tc.state, agentEnv...)
			if tc.installState != "" {
				dir := filepath.Join(home, ".databricks", "aitools", "skills")
				require.NoError(t, os.MkdirAll(dir, 0o755))
				require.NoError(t, os.WriteFile(filepath.Join(dir, ".state.json"), []byte(tc.installState), 0o600))
			}
			if tc.unwritableSkillsDir {
				require.NoError(t, os.WriteFile(filepath.Join(home, ".cursor", "skills"), nil, 0o644))
			}
			t.Setenv("TERM", "xterm")
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			var stdout, stderr bytes.Buffer
			// An answer to a question, which nobody asks.
			in := strings.NewReader("n\n")
			ctx := cmdio.InContext(t.Context(), cmdio.NewTestIOWith(in, &stdout, &stderr, cmdio.TestOptions{
				StdinTTY:  !tc.stdinPiped,
				StdoutTTY: !tc.stdoutRedirected,
				StderrTTY: !tc.stderrRedirected,
			}))
			ctx = telemetry.WithNewLogger(ctx)
			runAutoInstallHook(ctx)

			assert.Empty(t, stdout.String())
			wantStderr := ""
			if tc.wantSkills {
				wantStderr = "Installed Databricks AI tools for Cursor. Turn off: databricks aitools auto-install disable. Remove: databricks aitools uninstall\n"
			}
			assert.Equal(t, wantStderr, stderr.String())

			_, err := os.Stat(filepath.Join(home, ".cursor", "skills", "databricks-test", "SKILL.md"))
			assert.Equal(t, tc.wantSkills, err == nil, "Cursor has the skill")

			state, err := consent.Load(ctx)
			require.NoError(t, err)
			// Only an install that saved install state and did not finish
			// records its digest; TestAutoInstallRetriesAnAgentThatGotNoSkills
			// checks the value.
			assert.Equal(t, tc.unwritableSkillsDir, state.InstallStateDigest != "", "install state digest")
			state.InstallStateDigest = ""
			assert.Equal(t, tc.wantState, state)

			var outcomes []protos.AitoolsAutoInstallOutcome
			for _, e := range telemetry.BufferedEvents(ctx) {
				if e := e.AitoolsAutoInstallEvent; e != nil {
					outcomes = append(outcomes, e.Outcome)
					assert.Equal(t, tc.agent == "" && (!tc.stdinPiped || !tc.stdoutRedirected || !tc.stderrRedirected), e.Interactive)
					assert.Equal(t, protos.AitoolsHoldoutArmTreatment, e.HoldoutArm)
				}
			}
			assert.Equal(t, []protos.AitoolsAutoInstallOutcome{tc.wantOutcome}, outcomes)
		})
	}
}

// A run on a machine whose user never agreed stops before it changes or sends
// anything: it installs nothing, leaves the state file as it was (the version
// stays unsettled, and no machine ID is drawn), takes no run lock, looks no
// gate up and reports nothing.
func TestAutoInstallWithoutConsent(t *testing.T) {
	tests := []struct {
		name string
		// state seeds the state file; with none, the machine has no file.
		state string
		// agent is a coding agent's env var, set to 1.
		agent string
		// terminal makes every stream a test terminal.
		terminal bool
	}{
		{name: "no terminal", state: `{"id": "treatment-machine"}`},
		{name: "a terminal", state: `{"id": "treatment-machine"}`, terminal: true},
		{name: "a coding agent", state: `{"id": "treatment-machine"}`, agent: "CLAUDECODE"},
		{name: "no state file"},
		{name: "no machine ID yet", state: `{}`},
		{name: "a retry", state: `{"id": "treatment-machine", "last_version": "1.30.0", "attempts": 1, "last_attempt": "2000-01-01T00:00:00Z"}`},
		{name: "a holdout machine", state: `{"id": "holdout-machine"}`},
		{name: "a newer version", state: `{"id": "treatment-machine", "last_version": "1.29.0"}`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var agentEnv []string
			if tc.agent != "" {
				agentEnv = []string{tc.agent, "1"}
			}
			home := setupAutoInstallHome(t, tc.state, agentEnv...)
			stateFile := filepath.Join(home, ".databricks", "aitools", "auto-install.json")
			if tc.state == "" {
				require.NoError(t, os.Remove(stateFile))
			}
			before, _ := os.ReadFile(stateFile)
			t.Cleanup(func() { gateOn = installer.GateOn })
			gateOn = func(context.Context, string) (bool, error) {
				t.Error("the gate was looked up")
				return true, nil
			}
			var stderr bytes.Buffer
			if tc.terminal {
				t.Setenv("TERM", "xterm")
			}
			ctx := cmdio.InContext(t.Context(), cmdio.NewTestIOWith(strings.NewReader(""), io.Discard, &stderr, cmdio.TestOptions{
				StdinTTY:  tc.terminal,
				StdoutTTY: tc.terminal,
				StderrTTY: tc.terminal,
			}))
			ctx = telemetry.WithNewLogger(ctx)
			assert.Nil(t, runAutoInstallHook(ctx))

			assert.Empty(t, stderr.String())
			assert.NoDirExists(t, filepath.Join(home, ".cursor", "skills"))
			after, _ := os.ReadFile(stateFile)
			assert.Equal(t, string(before), string(after), "the state is not written")
			if tc.state == "" {
				assert.NoFileExists(t, stateFile)
			}
			assert.NoFileExists(t, filepath.Join(home, ".databricks", "aitools", "auto-install.lock"), "the run lock is not taken")
			assert.Empty(t, telemetry.BufferedEvents(ctx))
		})
	}
}

// A machine whose user agrees after a run of a version installs on the next
// run of that version: the run without the consent left the version unsettled.
func TestAutoInstallAfterConsentOnTheSameVersion(t *testing.T) {
	home := setupAutoInstallHome(t, `{"id": "treatment-machine"}`)
	outcomes, state := runAutoInstallAt(t, 0)
	assert.Empty(t, outcomes)
	assert.Equal(t, consent.State{ID: "treatment-machine"}, state)

	_, err := consent.Set(t.Context(), consent.Given)
	require.NoError(t, err)
	outcomes, state = runAutoInstallAt(t, time.Second)
	assert.Equal(t, []protos.AitoolsAutoInstallOutcome{protos.AitoolsAutoInstallOutcomeInstalled}, outcomes)
	assert.Equal(t, consent.State{LastVersion: "1.30.0", LastRun: autoInstallTestNow.Add(time.Second), Consented: true, ID: "treatment-machine"}, state)
	assert.FileExists(t, filepath.Join(home, ".cursor", "skills", "databricks-test", "SKILL.md"))
}

// A machine that cannot reach the compatibility manifest waits for the lookup
// once per day (or per new CLI version), not after every command.
func TestAutoInstallLooksTheGateUpOncePerDay(t *testing.T) {
	setupAutoInstallHome(t, "")
	lookups := 0
	t.Cleanup(func() { gateOn = installer.GateOn })
	gateOn = func(context.Context, string) (bool, error) {
		lookups++
		return false, errors.New("the compatibility manifest could not be fetched")
	}
	runAt := func(elapsed time.Duration) consent.State {
		now = func() time.Time { return autoInstallTestNow.Add(elapsed) }
		ctx := cmdio.MockDiscard(t.Context())
		ctx = telemetry.WithNewLogger(ctx)
		runAutoInstallHook(ctx)
		assert.Empty(t, telemetry.BufferedEvents(ctx))
		state, err := consent.Load(ctx)
		require.NoError(t, err)
		return state
	}

	want := consent.State{LastVersion: "1.30.0", Attempts: 3, LastRun: autoInstallTestNow, Consented: true, ID: "treatment-machine"}
	assert.Equal(t, want, runAt(0))
	assert.Equal(t, want, runAt(24*time.Hour-time.Second))
	assert.Equal(t, 1, lookups)

	// After 24 hours, the same CLI version looks the gate up again.
	wantNextDay := consent.State{LastVersion: "1.30.0", Attempts: 3, LastRun: autoInstallTestNow.Add(24 * time.Hour), Consented: true, ID: "treatment-machine"}
	assert.Equal(t, wantNextDay, runAt(24*time.Hour))
	assert.Equal(t, 2, lookups, "after the daily cooldown, the gate is looked up again")

	t.Setenv("DATABRICKS_AITOOLS_AUTO_INSTALL_CLI_VERSION", "1.31.0")
	runAt(24 * time.Hour)
	assert.Equal(t, 3, lookups, "a new version looks the gate up again")
}

// An interrupted lookup can still answer from a stale cached manifest that has
// the gate on. The run stops instead of installing: it records the version as
// a failed lookup does, and returns the signal for the CLI to end by.
func TestAutoInstallStopsWhenTheGateLookupIsInterrupted(t *testing.T) {
	home := setupAutoInstallHome(t, "")
	ctx := cmdio.MockDiscard(t.Context())
	ctx = telemetry.WithNewLogger(ctx)
	origNotify := notifyInterrupt
	t.Cleanup(func() {
		gateOn = installer.GateOn
		notifyInterrupt = origNotify
	})
	var caught []os.Signal
	var interrupt context.CancelFunc
	notifyInterrupt = func(ctx context.Context, sigs ...os.Signal) (context.Context, func() os.Signal) {
		caught = sigs
		ctx, interrupt = context.WithCancel(ctx)
		return ctx, func() os.Signal { return syscall.SIGHUP }
	}
	gateOn = func(context.Context, string) (bool, error) {
		interrupt()
		return true, nil
	}
	sig := runAutoInstallHook(ctx)

	assert.Equal(t, process.InterruptSignals(), caught)
	assert.Empty(t, telemetry.BufferedEvents(ctx))
	assert.NoDirExists(t, filepath.Join(home, ".cursor", "skills"))
	want := consent.State{LastVersion: "1.30.0", Attempts: 3, LastRun: autoInstallTestNow, Consented: true, ID: "treatment-machine"}
	state, err := consent.Load(ctx)
	require.NoError(t, err)
	assert.Equal(t, want, state)
	assert.Equal(t, syscall.SIGHUP, sig)
}

// A failed attempt is retried only after a wait that doubles with each failed
// attempt, so a source that stays broken does not slow down the commands that
// follow it.
func TestAutoInstallWaitsBeforeARetry(t *testing.T) {
	setupAutoInstallHome(t, "")
	skillsURL := os.Getenv("DATABRICKS_SKILLS_BASE_URL")
	t.Setenv("DATABRICKS_SKILLS_BASE_URL", "http://127.0.0.1:1")
	failed := []protos.AitoolsAutoInstallOutcome{protos.AitoolsAutoInstallOutcomeFailed}

	outcomes, state := runAutoInstallAt(t, 0)
	assert.Equal(t, failed, outcomes)
	assert.Equal(t, failedAttempts(1, 0), state)

	// Not due: nothing is attempted, recorded or reported.
	for _, elapsed := range []time.Duration{0, time.Second, 5*time.Minute - time.Second} {
		outcomes, state = runAutoInstallAt(t, elapsed)
		assert.Empty(t, outcomes, elapsed)
		assert.Equal(t, failedAttempts(1, 0), state, elapsed)
	}

	outcomes, state = runAutoInstallAt(t, 5*time.Minute)
	assert.Equal(t, failed, outcomes)
	assert.Equal(t, failedAttempts(2, 5*time.Minute), state)

	// The second wait is twice the first.
	outcomes, state = runAutoInstallAt(t, 15*time.Minute-time.Second)
	assert.Empty(t, outcomes)
	assert.Equal(t, failedAttempts(2, 5*time.Minute), state)
	outcomes, state = runAutoInstallAt(t, 15*time.Minute)
	assert.Equal(t, []protos.AitoolsAutoInstallOutcome{protos.AitoolsAutoInstallOutcomeRetriesExhausted}, outcomes, "the last attempt")
	assert.Equal(t, failedAttempts(3, 15*time.Minute), state)

	// A clock set back before the last attempt does not hold the retry off
	// until it catches up.
	require.NoError(t, consent.UpdateState(t.Context(), func(s *consent.State) {
		s.LastVersion = "1.30.0"
		s.Attempts = 1
		s.LastAttempt = autoInstallTestNow
		s.ID = "treatment-machine"
	}))
	outcomes, state = runAutoInstallAt(t, -time.Hour)
	assert.Equal(t, failed, outcomes)
	assert.Equal(t, failedAttempts(2, -time.Hour), state)

	// A new version does not wait for the old one's retry.
	t.Setenv("DATABRICKS_SKILLS_BASE_URL", skillsURL)
	t.Setenv("DATABRICKS_AITOOLS_AUTO_INSTALL_CLI_VERSION", "1.31.0")
	outcomes, state = runAutoInstallAt(t, -time.Hour)
	assert.Equal(t, []protos.AitoolsAutoInstallOutcome{protos.AitoolsAutoInstallOutcomeInstalled}, outcomes)
	assert.Equal(t, consent.State{LastVersion: "1.31.0", LastRun: autoInstallTestNow.Add(-time.Hour), Consented: true, ID: "treatment-machine"}, state)
}

// After 24 hours, the same CLI version runs auto-install again,
// both after a settled run and after exhausting retries.
func TestAutoInstallRunsAgainAfterCheckInterval(t *testing.T) {
	t.Run("settled run", func(t *testing.T) {
		setupAutoInstallHome(t, "")
		outcomes, state := runAutoInstallAt(t, 0)
		assert.Equal(t, []protos.AitoolsAutoInstallOutcome{protos.AitoolsAutoInstallOutcomeInstalled}, outcomes)
		assert.Equal(t, consent.State{LastVersion: "1.30.0", LastRun: autoInstallTestNow, Consented: true, ID: "treatment-machine"}, state)

		// Within 24h, nothing runs.
		outcomes, state = runAutoInstallAt(t, 24*time.Hour-time.Second)
		assert.Empty(t, outcomes)
		assert.Equal(t, consent.State{LastVersion: "1.30.0", LastRun: autoInstallTestNow, Consented: true, ID: "treatment-machine"}, state)

		// At 24h on the same CLI version, auto-install checks again and updates LastRun.
		outcomes, state = runAutoInstallAt(t, 24*time.Hour)
		assert.Equal(t, []protos.AitoolsAutoInstallOutcome{protos.AitoolsAutoInstallOutcomeUpToDate}, outcomes)
		assert.Equal(t, consent.State{LastVersion: "1.30.0", LastRun: autoInstallTestNow.Add(24 * time.Hour), Consented: true, ID: "treatment-machine"}, state)
	})

	t.Run("retries exhausted", func(t *testing.T) {
		lastAttempt := autoInstallTestNow.Format(time.RFC3339)
		exhausted := fmt.Sprintf(`{"id": "treatment-machine", "consented": true, "last_version": "1.30.0", "attempts": 3, "last_attempt": %q, "installing": true}`, lastAttempt)
		home := setupAutoInstallHome(t, exhausted)

		// Before 24h after the last attempt, nothing retries.
		outcomes, _ := runAutoInstallAt(t, 24*time.Hour-time.Second)
		assert.Empty(t, outcomes)

		// At 24h after the last attempt, the same CLI version retries and succeeds.
		outcomes, state := runAutoInstallAt(t, 24*time.Hour)
		assert.Equal(t, []protos.AitoolsAutoInstallOutcome{protos.AitoolsAutoInstallOutcomeInstalled}, outcomes)
		assert.Equal(t, consent.State{LastVersion: "1.30.0", LastRun: autoInstallTestNow.Add(24 * time.Hour), Consented: true, ID: "treatment-machine"}, state)
		assert.FileExists(t, filepath.Join(home, ".cursor", "skills", "databricks-test", "SKILL.md"))
	})
}

// A first install that saved install state but did not give Cursor the skills
// is retried as a first install, so Cursor gets them once its skills
// directory can be written.
func TestAutoInstallRetriesAnAgentThatGotNoSkills(t *testing.T) {
	home := setupAutoInstallHome(t, "")
	skillsDir := filepath.Join(home, ".cursor", "skills")
	require.NoError(t, os.WriteFile(skillsDir, nil, 0o644))

	outcomes, state := runAutoInstallAt(t, 0)
	assert.Equal(t, []protos.AitoolsAutoInstallOutcome{protos.AitoolsAutoInstallOutcomeFailed}, outcomes)
	installState, err := installer.LoadState(filepath.Join(home, ".databricks", "aitools", "skills"))
	require.NoError(t, err)
	require.NotNil(t, installState, "the skills are recorded")
	// The digest marks the saved install state as the unfinished install's
	// own; the installer's tests pin what it covers.
	assert.NotEmpty(t, state.InstallStateDigest)
	state.InstallStateDigest = ""
	assert.Equal(t, failedAttempts(1, 0), state)

	require.NoError(t, os.Remove(skillsDir))
	outcomes, state = runAutoInstallAt(t, 5*time.Minute)
	assert.Equal(t, []protos.AitoolsAutoInstallOutcome{protos.AitoolsAutoInstallOutcomeInstalled}, outcomes)
	assert.Equal(t, consent.State{LastVersion: "1.30.0", LastRun: autoInstallTestNow.Add(5 * time.Minute), Consented: true, ID: "treatment-machine"}, state)
	assert.FileExists(t, filepath.Join(skillsDir, "databricks-test", "SKILL.md"))
}

// A first install after a yes at login that gives Claude Code its plugin but
// is refused Cursor's skills, because the user put a skill of that name into
// Cursor's skills directory, stays unfinished: a later version finishes it
// once the user has moved that skill out, instead of updating the install
// state that holds only the plugin, which would never give Cursor the skills.
// Claude Code, which has its plugin, is left out of that install.
func TestAutoInstallFinishesAMixedInstallRefusedTheSkills(t *testing.T) {
	home := setupAutoInstallHome(t, "")
	require.NoError(t, os.MkdirAll(filepath.Join(home, ".claude"), 0o755))
	fakeBinsOnPath(t, "claude")
	orig, origInstalled := installPluginForAgentFn, pluginAlreadyInstalledFn
	t.Cleanup(func() { installPluginForAgentFn, pluginAlreadyInstalledFn = orig, origInstalled })
	pluginInstalls := 0
	installPluginForAgentFn = func(_ context.Context, _ *agents.Agent, scope, _ string) (installer.PluginRecord, error) {
		pluginInstalls++
		return installer.PluginRecord{Marketplace: "databricks-agent-skills", Plugin: "databricks", Scope: scope, Version: "0.2.6"}, nil
	}
	pluginAlreadyInstalledFn = func(context.Context, *agents.Agent, string) bool { return pluginInstalls > 0 }
	handPlaced := filepath.Join(home, ".cursor", "skills", "databricks-test")
	require.NoError(t, os.MkdirAll(handPlaced, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(handPlaced, "NOTES.md"), []byte("my notes"), 0o644))
	installed := []protos.AitoolsAutoInstallOutcome{protos.AitoolsAutoInstallOutcomeInstalled}

	_, outcomes, state := runAutoInstallAfterLogin(t, telemetry.WithNewLogger(cmdio.MockDiscard(t.Context())))
	assert.Empty(t, outcomes, "the install after a yes is no automatic run")
	installState, err := installer.LoadState(filepath.Join(home, ".databricks", "aitools", "skills"))
	require.NoError(t, err)
	require.NotNil(t, installState, "the plugin is recorded")
	assert.Contains(t, installState.Plugins, "claude-code")
	assert.Empty(t, installState.Skills)
	digest := state.InstallStateDigest
	assert.NotEmpty(t, digest, "the saved install state is the unfinished install's own")
	state.InstallStateDigest = ""
	assert.Equal(t, consent.State{Installing: true, PluginAgents: []string{agents.NameClaudeCode}, Consented: true, ID: "treatment-machine"}, state)
	assert.NoFileExists(t, filepath.Join(handPlaced, "SKILL.md"))
	assert.Equal(t, 1, pluginInstalls)

	// While the skill is still there, a later version installs nothing again.
	t.Setenv("DATABRICKS_AITOOLS_AUTO_INSTALL_CLI_VERSION", "1.31.0")
	outcomes, state = runAutoInstallAt(t, 0)
	assert.Equal(t, []protos.AitoolsAutoInstallOutcome{protos.AitoolsAutoInstallOutcomeKept}, outcomes)
	assert.Equal(t, consent.State{LastVersion: "1.31.0", LastRun: autoInstallTestNow, Installing: true, PluginAgents: []string{agents.NameClaudeCode}, InstallStateDigest: digest, Consented: true, ID: "treatment-machine"}, state)
	assert.Equal(t, 1, pluginInstalls)

	require.NoError(t, os.RemoveAll(handPlaced))
	t.Setenv("DATABRICKS_AITOOLS_AUTO_INSTALL_CLI_VERSION", "1.32.0")
	outcomes, state = runAutoInstallAt(t, 0)
	assert.Equal(t, installed, outcomes)
	assert.Equal(t, consent.State{LastVersion: "1.32.0", LastRun: autoInstallTestNow, Consented: true, ID: "treatment-machine"}, state)
	assert.FileExists(t, filepath.Join(handPlaced, "SKILL.md"))
	assert.Equal(t, 1, pluginInstalls)
	installState, err = installer.LoadState(filepath.Join(home, ".databricks", "aitools", "skills"))
	require.NoError(t, err)
	assert.Contains(t, installState.Plugins, "claude-code", "the plugin is still recorded")
}

// A first install refused the skills before it wrote anything leaves nothing
// to finish, so the version is settled as a plain kept: a later version
// treats skills without install state in the global directory as the user's.
// The user may have moved the skill there out of Cursor's skills directory.
func TestAutoInstallSettlesARefusalThatWroteNothing(t *testing.T) {
	home := setupAutoInstallHome(t, "", "CLAUDECODE", "1")
	handPlaced := filepath.Join(home, ".cursor", "skills", "databricks-test")
	require.NoError(t, os.MkdirAll(handPlaced, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(handPlaced, "SKILL.md"), []byte("my own skill"), 0o644))
	kept := []protos.AitoolsAutoInstallOutcome{protos.AitoolsAutoInstallOutcomeKept}

	outcomes, state := runAutoInstallAt(t, 0)
	assert.Equal(t, kept, outcomes)
	assert.Equal(t, consent.State{LastVersion: "1.30.0", LastRun: autoInstallTestNow, Consented: true, ID: "treatment-machine"}, state)

	moved := filepath.Join(home, ".databricks", "aitools", "skills", "databricks-test")
	require.NoError(t, os.MkdirAll(filepath.Dir(moved), 0o755))
	require.NoError(t, os.Rename(handPlaced, moved))
	t.Setenv("DATABRICKS_AITOOLS_AUTO_INSTALL_CLI_VERSION", "1.31.0")
	outcomes, state = runAutoInstallAt(t, 0)
	assert.Equal(t, kept, outcomes)
	assert.Equal(t, consent.State{LastVersion: "1.31.0", LastRun: autoInstallTestNow, Consented: true, ID: "treatment-machine"}, state)
	data, err := os.ReadFile(filepath.Join(moved, "SKILL.md"))
	require.NoError(t, err)
	assert.Equal(t, "my own skill", string(data))
}

// A first install that did not finish left skills without install state in
// the global directory. When a retry is refused the skills because of a skill
// the user put into Cursor's skills directory, the install stays unfinished,
// so a later version finishes it instead of keeping the skills it left as the
// user's.
func TestAutoInstallKeepsAnUnfinishedInstallRefusedTheSkills(t *testing.T) {
	home := setupAutoInstallHome(t, `{"id": "treatment-machine", "consented": true, "installing": true}`, "CLAUDECODE", "1")
	left := filepath.Join(home, ".databricks", "aitools", "skills", "databricks-test")
	require.NoError(t, os.MkdirAll(left, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(left, "SKILL.md"), []byte("---\nname: databricks-test\n---\n"), 0o644))
	handPlaced := filepath.Join(home, ".cursor", "skills", "databricks-test")
	require.NoError(t, os.MkdirAll(handPlaced, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(handPlaced, "NOTES.md"), []byte("my notes"), 0o644))

	outcomes, state := runAutoInstallAt(t, 0)
	assert.Equal(t, []protos.AitoolsAutoInstallOutcome{protos.AitoolsAutoInstallOutcomeKept}, outcomes)
	assert.Equal(t, consent.State{LastVersion: "1.30.0", LastRun: autoInstallTestNow, Installing: true, Consented: true, ID: "treatment-machine"}, state)
	assert.NoFileExists(t, filepath.Join(handPlaced, "SKILL.md"))

	require.NoError(t, os.RemoveAll(handPlaced))
	t.Setenv("DATABRICKS_AITOOLS_AUTO_INSTALL_CLI_VERSION", "1.31.0")
	outcomes, state = runAutoInstallAt(t, 0)
	assert.Equal(t, []protos.AitoolsAutoInstallOutcome{protos.AitoolsAutoInstallOutcomeInstalled}, outcomes)
	assert.Equal(t, consent.State{LastVersion: "1.31.0", LastRun: autoInstallTestNow, Consented: true, ID: "treatment-machine"}, state)
	assert.FileExists(t, filepath.Join(handPlaced, "SKILL.md"))
}

// claudeAndCursorHome is setupAutoInstallHome with Claude Code, whose CLI is on
// PATH, next to Cursor. It returns the home directory and the number of plugin
// installs, which each check that they run without a time limit.
func claudeAndCursorHome(t *testing.T) (home string, pluginInstalls *int) {
	t.Helper()
	home = setupAutoInstallHome(t, "")
	require.NoError(t, os.MkdirAll(filepath.Join(home, ".claude"), 0o755))
	fakeBinsOnPath(t, "claude")
	orig := installPluginForAgentFn
	t.Cleanup(func() { installPluginForAgentFn = orig })
	pluginInstalls = new(int)
	installPluginForAgentFn = func(ctx context.Context, _ *agents.Agent, scope, _ string) (installer.PluginRecord, error) {
		*pluginInstalls++
		_, limited := ctx.Deadline()
		assert.False(t, limited, "a plugin install has no time limit")
		if err := ctx.Err(); err != nil {
			return installer.PluginRecord{}, err
		}
		return installer.PluginRecord{Marketplace: "databricks-agent-skills", Plugin: "databricks", Scope: scope, Version: "0.2.6"}, nil
	}
	return home, pluginInstalls
}

// runAutoInstallAfterLogin runs what `auth login` runs after a "yes" in ctx
// (see loginContext): the install, then the run after the command as the root
// command runs it. It returns the signal that stopped them, the auto-install
// outcomes reported and the stored state.
func runAutoInstallAfterLogin(t *testing.T, ctx context.Context) (os.Signal, []protos.AitoolsAutoInstallOutcome, consent.State) {
	t.Helper()
	// The login and the run after it are one execution.
	ctx = consent.WithDeclineRecord(installer.WithInstallRecord(ctx))
	prior, err := consent.Load(ctx)
	require.NoError(t, err)
	// The question offered the first install that the machine had then.
	offer, err := installer.PlanGlobal(quietContext(ctx), installDeps(), prior, agentCLIsStoppable)
	require.NoError(t, err)
	sig := installAfterYes(ctx, offer)
	if sig == nil {
		cmd := &cobra.Command{Use: "login"}
		cmd.SetContext(ctx)
		sig = autoUpdateAfterCommand(cmd.Context(), cmd)
	}
	var outcomes []protos.AitoolsAutoInstallOutcome
	for _, e := range telemetry.BufferedEvents(ctx) {
		if e := e.AitoolsAutoInstallEvent; e != nil {
			outcomes = append(outcomes, e.Outcome)
		}
	}
	state, err := consent.Load(ctx)
	require.NoError(t, err)
	return sig, outcomes, state
}

// The run after a yes at login installs as `databricks aitools install` does:
// Claude Code gets the plugin through its CLI, without a time limit. The
// installer's own lines are not shown: one line per agent, in the order the
// question named them, says what it got.
func TestAutoInstallAfterAYesInstallsThePlugin(t *testing.T) {
	home, pluginInstalls := claudeAndCursorHome(t)
	stubLegacyCleanup(t)
	ctx, _, stderr := loginContext(t, strings.NewReader(""), loginTerminal{})

	sig, outcomes, state := runAutoInstallAfterLogin(t, ctx)

	assert.Nil(t, sig)

	assert.Empty(t, outcomes, "the install after a yes is no automatic run")
	assert.Equal(t, consent.State{Consented: true, ID: "treatment-machine"}, state)
	assert.Equal(t, 1, *pluginInstalls)
	assert.NoDirExists(t, filepath.Join(home, ".claude", "skills"))
	assert.FileExists(t, filepath.Join(home, ".cursor", "skills", "databricks-test", "SKILL.md"))
	out := ansi.Strip(stderr.String())
	assert.NotContains(t, out, "Installing databricks plugin for Claude Code...")
	assert.True(t, strings.HasPrefix(out, "\n"), "a blank line follows the answer; stderr: %q", out)
	assert.True(t, strings.HasSuffix(out, afterYesRows(
		"✓ Claude Code  databricks plugin v0.2.6",
		"✓ Cursor       1 skill",
		"Remove anytime: databricks aitools uninstall",
	)), "stderr: %q", out)
	assert.NotContains(t, out, notInstalledAfterYes)
}

// A global `databricks aitools install` stores the consent when it starts, so
// one that fails is consent too, and records the install in progress: the
// next command installs the tools.
func TestAutoInstallInstallsAfterAFailedInstallCommand(t *testing.T) {
	home := setupAutoInstallHome(t, `{"id": "treatment-machine"}`)
	skillsURL := os.Getenv("DATABRICKS_SKILLS_BASE_URL")
	// The skills download fails during the install.
	t.Setenv("DATABRICKS_SKILLS_BASE_URL", "http://127.0.0.1:1")

	ctx, err := runInstall(t, cmdio.MockDiscard(t.Context()), "--scope=global", "--skills-only")

	require.Error(t, err)
	assert.NoDirExists(t, filepath.Join(home, ".cursor", "skills"))
	state, err := consent.Load(ctx)
	require.NoError(t, err)
	assert.Equal(t, consent.State{Consented: true, Installing: true, ID: "treatment-machine"}, state)

	t.Setenv("DATABRICKS_SKILLS_BASE_URL", skillsURL)
	outcomes, state := runAutoInstallAt(t, time.Second)

	assert.Equal(t, []protos.AitoolsAutoInstallOutcome{protos.AitoolsAutoInstallOutcomeInstalled}, outcomes)
	assert.FileExists(t, filepath.Join(home, ".cursor", "skills", "databricks-test", "SKILL.md"))
	assert.Equal(t, consent.State{LastVersion: "1.30.0", LastRun: autoInstallTestNow.Add(time.Second), Consented: true, ID: "treatment-machine"}, state)
}

// A global `databricks aitools install` that stopped partway, because the
// skills of Cursor, which it named, could not be written, stays in progress:
// the next command finishes it, and Cursor gets the skill.
func TestAutoInstallFinishesAnInstallCommandThatFailedPartway(t *testing.T) {
	home := setupAutoInstallHome(t, `{"id": "treatment-machine"}`)
	// OpenCode's directories differ by platform (APPDATA on Windows).
	opencode := agents.ByName(agents.NameOpenCode)
	openCodeDir, err := opencode.ConfigDir(t.Context())
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(openCodeDir, 0o755))
	openCodeSkills, err := opencode.SkillsDir(t.Context())
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(home, ".cursor", "skills"), nil, 0o644))

	ctx, err := runInstall(t, cmdio.MockDiscard(t.Context()), "--scope=global", "--skills-only", "--agents=cursor,opencode")

	require.Error(t, err)
	assert.FileExists(t, filepath.Join(openCodeSkills, "databricks-test", "SKILL.md"))
	state, err := consent.Load(ctx)
	require.NoError(t, err)
	assert.True(t, state.Installing, "the install is in progress")
	assert.NotEmpty(t, state.InstallStateDigest, "the install state it saved is its own")

	require.NoError(t, os.Remove(filepath.Join(home, ".cursor", "skills")))
	outcomes, state := runAutoInstallAt(t, time.Second)

	assert.Equal(t, []protos.AitoolsAutoInstallOutcome{protos.AitoolsAutoInstallOutcomeInstalled}, outcomes)
	assert.FileExists(t, filepath.Join(home, ".cursor", "skills", "databricks-test", "SKILL.md"))
	assert.Equal(t, consent.State{LastVersion: "1.30.0", LastRun: autoInstallTestNow.Add(time.Second), Consented: true, ID: "treatment-machine"}, state)
}

// What Ctrl+C leaves of a global install, `databricks aitools install` or the
// skills install of `databricks apps init`, is the record of an install in
// progress: the next command finishes it.
func TestAutoInstallFinishesAGlobalInstallKilledPartway(t *testing.T) {
	for _, tc := range []struct {
		name    string
		install func(ctx context.Context) error
	}{
		{name: "aitools install", install: func(ctx context.Context) error {
			_, err := runInstall(t, ctx, "--scope=global", "--skills-only")
			return err
		}},
		{name: "apps init", install: installer.InstallAfterAppsInitYes},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := setupAutoInstallHome(t, `{"id": "treatment-machine"}`)
			src := serveTwoSkills(t)
			ctx, cancel := context.WithCancel(telemetry.WithNewLogger(cmdio.MockDiscard(t.Context())))
			defer cancel()
			// What is on disk while databricks-b downloads is what Ctrl+C
			// leaves: it ends the CLI.
			var killed consent.State
			src.onStall = func() {
				var err error
				killed, err = consent.Load(ctx)
				assert.NoError(t, err)
				cancel()
			}

			_ = tc.install(ctx)
			require.True(t, killed.Installing, "the install is in progress while it runs")
			require.NoError(t, consent.UpdateState(t.Context(), func(s *consent.State) { *s = killed }))

			src.stalled.Store(false)
			outcomes, _ := runAutoInstallAt(t, time.Second)

			assert.Equal(t, []protos.AitoolsAutoInstallOutcome{protos.AitoolsAutoInstallOutcomeInstalled}, outcomes)
			assert.Equal(t, map[string]string{"databricks-a": "1.0.0", "databricks-b": "1.0.0"}, recordedSkills(t, home))
			assert.FileExists(t, filepath.Join(home, ".cursor", "skills", "databricks-b", "SKILL.md"))
		})
	}
}

// The install after a yes at login is no run of auto-install: one that failed
// counts no attempt and stays in progress, so the next command finishes it at
// once instead of after the retry delay.
func TestAutoInstallFinishesAFailedInstallAfterAYesOnTheNextCommand(t *testing.T) {
	home := setupAutoInstallHome(t, `{"id": "treatment-machine", "consented": true}`)
	skillsURL := os.Getenv("DATABRICKS_SKILLS_BASE_URL")
	// The skills download fails during the login.
	t.Setenv("DATABRICKS_SKILLS_BASE_URL", "http://127.0.0.1:1")
	ctx, _, stderr := loginContext(t, strings.NewReader(""), loginTerminal{})

	sig, outcomes, state := runAutoInstallAfterLogin(t, ctx)

	require.Nil(t, sig)
	assert.Empty(t, outcomes)
	assert.Equal(t, consent.State{Consented: true, Installing: true, ID: "treatment-machine"}, state)
	assert.Contains(t, ansi.Strip(stderr.String()), notInstalledAfterYes)

	// The next command, a second later, finishes the install.
	t.Setenv("DATABRICKS_SKILLS_BASE_URL", skillsURL)
	outcomes, state = runAutoInstallAt(t, time.Second)

	assert.Equal(t, []protos.AitoolsAutoInstallOutcome{protos.AitoolsAutoInstallOutcomeInstalled}, outcomes)
	assert.FileExists(t, filepath.Join(home, ".cursor", "skills", "databricks-test", "SKILL.md"))
	assert.Equal(t, consent.State{LastVersion: "1.30.0", LastRun: autoInstallTestNow.Add(time.Second), Consented: true, ID: "treatment-machine"}, state)
}

// The install after a yes makes the first install that the question offered,
// as `databricks aitools install` would: an installation that another CLI
// process made while the question waited does not turn it into an update.
func TestAutoInstallAfterAYesInstallsWhatTheQuestionOffered(t *testing.T) {
	home := setupAutoInstallHome(t, `{"id": "treatment-machine", "consented": true}`)
	ctx, _, stderr := loginContext(t, strings.NewReader(""), loginTerminal{})
	prior, err := consent.Load(ctx)
	require.NoError(t, err)
	offer, err := installer.PlanGlobal(quietContext(ctx), installDeps(), prior, agentCLIsStoppable)
	require.NoError(t, err)
	require.NotEmpty(t, offer.Plan, "the question offers a first install")
	// Another CLI process installs while the question waits.
	dir, err := installer.GlobalSkillsDir(ctx)
	require.NoError(t, err)
	require.NoError(t, installer.SaveState(dir, &installer.InstallState{SchemaVersion: installer.CurrentSchemaVersion, Release: "v0.1.0", Skills: map[string]string{"databricks-test": "0.1.0"}}))

	sig := installAfterYes(ctx, offer)

	assert.Nil(t, sig)
	assert.FileExists(t, filepath.Join(home, ".cursor", "skills", "databricks-test", "SKILL.md"))
	out := ansi.Strip(stderr.String())
	assert.Contains(t, out, "  ✓ Cursor  ", "the install reports the offered agents")
	assert.NotContains(t, out, notInstalledAfterYes)
	state, err := consent.Load(ctx)
	require.NoError(t, err)
	assert.Equal(t, consent.State{Consented: true, ID: "treatment-machine"}, state)
}

// afterYesRows is the end of what the run after a yes at login prints: lines,
// each indented as the question is.
func afterYesRows(lines ...string) string {
	var b strings.Builder
	for _, l := range lines {
		b.WriteString("  " + l + "\n")
	}
	return b.String()
}

// failPluginInstalls makes every plugin install fail.
func failPluginInstalls(t *testing.T) {
	orig := installPluginForAgentFn
	t.Cleanup(func() { installPluginForAgentFn = orig })
	installPluginForAgentFn = func(context.Context, *agents.Agent, string, string) (installer.PluginRecord, error) {
		return installer.PluginRecord{}, errors.New("claude-code: install-failed: network unreachable")
	}
}

// An agent that got nothing after a yes is named as not installed, and the
// next step finishes the install. Why it failed goes to the debug log only.
func TestAutoInstallAfterAYesReportsAFailedAgent(t *testing.T) {
	claudeAndCursorHome(t)
	failPluginInstalls(t)
	ctx, _, stderr := loginContext(t, strings.NewReader(""), loginTerminal{})

	sig, outcomes, _ := runAutoInstallAfterLogin(t, ctx)

	assert.Nil(t, sig)
	assert.Empty(t, outcomes)
	out := ansi.Strip(stderr.String())
	assert.True(t, strings.HasSuffix(out, afterYesRows(
		"✗ Claude Code  not installed",
		"✓ Cursor       1 skill",
		"To finish the install, run: databricks aitools install",
	)), "stderr: %q", out)
	assert.NotContains(t, out, "network unreachable")
}

// When the plugin installs after a yes but cannot be recorded, the install is
// not finished: the next step finishes it, and removal is not offered.
func TestAutoInstallAfterAYesReportsAPluginRecordFailure(t *testing.T) {
	claudeAndCursorHome(t)
	stubLegacyCleanup(t)
	orig := recordPluginInstallsFn
	t.Cleanup(func() { recordPluginInstallsFn = orig })
	recordPluginInstallsFn = func(context.Context, string, map[string]installer.PluginRecord, string) error {
		return errors.New("disk full")
	}
	ctx, _, stderr := loginContext(t, strings.NewReader(""), loginTerminal{})

	sig, outcomes, _ := runAutoInstallAfterLogin(t, ctx)

	assert.Nil(t, sig)
	assert.Empty(t, outcomes)
	out := ansi.Strip(stderr.String())
	assert.True(t, strings.HasSuffix(out, afterYesRows(
		"✓ Claude Code  databricks plugin version unknown",
		"✓ Cursor       1 skill",
		"To finish the install, run: databricks aitools install",
	)), "stderr: %q", out)
	assert.NotContains(t, out, "Remove anytime")
	assert.NotContains(t, out, notInstalledAfterYes)
}

// When no agent got its tools after a yes, the rows end with the line that
// says nothing was installed.
func TestAutoInstallAfterAYesReportsThatNothingWasInstalled(t *testing.T) {
	home, _ := claudeAndCursorHome(t)
	require.NoError(t, os.RemoveAll(filepath.Join(home, ".cursor")))
	failPluginInstalls(t)
	ctx, _, stderr := loginContext(t, strings.NewReader(""), loginTerminal{})

	sig, outcomes, _ := runAutoInstallAfterLogin(t, ctx)

	assert.Nil(t, sig)
	assert.Empty(t, outcomes)
	out := ansi.Strip(stderr.String())
	assert.True(t, strings.HasSuffix(out, "  ✗ Claude Code  not installed\n"+notInstalledAfterYes+"\n"), "stderr: %q", out)
}

// Ctrl+C during the install after a yes stops it. The attempt is counted and
// the consent stays, so a later run retries, and the signal is returned for
// the CLI to end by, without the line that says nothing was installed.
func TestAutoInstallAfterAYesStopsWhenInterrupted(t *testing.T) {
	home, pluginInstalls := claudeAndCursorHome(t)
	require.NoError(t, os.RemoveAll(filepath.Join(home, ".cursor")))
	origNotify := notifyInterrupt
	t.Cleanup(func() { notifyInterrupt = origNotify })
	var caught []os.Signal
	var interrupt context.CancelFunc
	notifyInterrupt = func(ctx context.Context, sigs ...os.Signal) (context.Context, func() os.Signal) {
		caught = sigs
		ctx, interrupt = context.WithCancel(ctx)
		return ctx, func() os.Signal { return os.Interrupt }
	}
	installPlugin := installPluginForAgentFn
	t.Cleanup(func() { installPluginForAgentFn = installPlugin })
	installPluginForAgentFn = func(ctx context.Context, a *agents.Agent, scope, ref string) (installer.PluginRecord, error) {
		// Ctrl+C arrives right as the plugin install starts.
		interrupt()
		return installPlugin(ctx, a, scope, ref)
	}
	ctx, _, stderr := loginContext(t, strings.NewReader(""), loginTerminal{})

	sig, outcomes, state := runAutoInstallAfterLogin(t, ctx)

	assert.Equal(t, process.InterruptSignals(), caught)
	assert.Equal(t, os.Interrupt, sig)
	assert.Empty(t, outcomes)
	assert.Equal(t, 1, *pluginInstalls)
	assert.NotContains(t, stderr.String(), notInstalledAfterYes)
	assert.NotContains(t, stderr.String(), "Installed Databricks AI tools")
	assert.Equal(t, consent.State{Consented: true, Installing: true, PluginAgents: []string{agents.NameClaudeCode}, ID: "treatment-machine"}, state)
}

// Ctrl+C while an agent CLI runs closes the progress spinner at once, before
// the install returns: the signal is raised again once the agent CLI stops,
// which ends the CLI with the cursor hidden unless the spinner showed it again.
func TestAutoInstallAfterAYesClosesTheSpinnerWhenInterrupted(t *testing.T) {
	claudeAndCursorHome(t)
	origNotify := notifyInterrupt
	t.Cleanup(func() { notifyInterrupt = origNotify })
	var interrupt context.CancelFunc
	notifyInterrupt = func(ctx context.Context, sigs ...os.Signal) (context.Context, func() os.Signal) {
		ctx, interrupt = context.WithCancel(ctx)
		return ctx, func() os.Signal { return os.Interrupt }
	}
	var stderr lockedBuffer
	ctx := cmdio.InContext(t.Context(), cmdio.NewTestIOWith(strings.NewReader(""), &bytes.Buffer{}, &stderr, cmdio.TestOptions{
		StdinTTY:  true,
		StdoutTTY: true,
		StderrTTY: true,
	}))
	ctx = telemetry.WithNewLogger(dbr.MockRuntime(ctx, dbr.Environment{}))
	installPlugin := installPluginForAgentFn
	t.Cleanup(func() { installPluginForAgentFn = installPlugin })
	installPluginForAgentFn = func(ctx context.Context, a *agents.Agent, scope, ref string) (installer.PluginRecord, error) {
		// Ctrl+C arrives while the agent CLI runs.
		interrupt()
		assert.Eventually(t, func() bool { return strings.Contains(stderr.String(), ansi.ShowCursor) }, 10*time.Second, time.Millisecond, "the spinner is closed while the agent CLI runs")
		return installPlugin(ctx, a, scope, ref)
	}

	sig, _, _ := runAutoInstallAfterLogin(t, ctx)

	assert.Equal(t, os.Interrupt, sig)
}

// Ctrl+C during the plugin install, after Cursor got its skills, still leaves
// the install unfinished: the version is not settled. A later run, one without
// the question, finishes it within installTimeout and runs no agent CLI: it
// leaves Claude Code for its plugin, without skill files.
func TestAutoInstallAfterAYesInterruptedAfterTheSkillsIsNotDone(t *testing.T) {
	home, pluginInstalls := claudeAndCursorHome(t)
	origNotify := notifyInterrupt
	t.Cleanup(func() { notifyInterrupt = origNotify })
	var interrupt context.CancelFunc
	notifyInterrupt = func(ctx context.Context, sigs ...os.Signal) (context.Context, func() os.Signal) {
		ctx, interrupt = context.WithCancel(ctx)
		return ctx, func() os.Signal { return os.Interrupt }
	}
	installPlugin := installPluginForAgentFn
	installPluginForAgentFn = func(ctx context.Context, a *agents.Agent, scope, ref string) (installer.PluginRecord, error) {
		// Ctrl+C arrives while the agent CLI runs.
		interrupt()
		return installPlugin(ctx, a, scope, ref)
	}
	ctx, _, stderr := loginContext(t, strings.NewReader(""), loginTerminal{})

	sig, outcomes, state := runAutoInstallAfterLogin(t, ctx)

	assert.Equal(t, os.Interrupt, sig)
	assert.Empty(t, outcomes)
	assert.Equal(t, 1, *pluginInstalls)
	assert.NotContains(t, stderr.String(), "Installed Databricks AI tools")
	assert.Zero(t, state.Attempts, "the install after a yes counts no attempt")
	assert.True(t, state.Installing)
	assert.Equal(t, []string{agents.NameClaudeCode}, state.PluginAgents)

	notifyInterrupt = origNotify
	installPluginForAgentFn = installPlugin
	installSkills := installSkillsForAgentsFn
	t.Cleanup(func() { installSkillsForAgentsFn = installSkills })
	var skillsFor []string
	installSkillsForAgentsFn = func(ctx context.Context, src installer.ManifestSource, targets []*agents.Agent, opts installer.InstallOptions) error {
		_, limited := ctx.Deadline()
		assert.True(t, limited, "the skills install has a time limit")
		for _, a := range targets {
			skillsFor = append(skillsFor, a.DisplayName)
		}
		return installSkills(ctx, src, targets, opts)
	}
	outcomes, state = runAutoInstallAt(t, 5*time.Minute)

	assert.Equal(t, []protos.AitoolsAutoInstallOutcome{protos.AitoolsAutoInstallOutcomeInstalled}, outcomes)
	assert.Equal(t, 1, *pluginInstalls)
	assert.Equal(t, []string{"Cursor"}, skillsFor)
	assert.NoDirExists(t, filepath.Join(home, ".claude", "skills"))
	assert.FileExists(t, filepath.Join(home, ".cursor", "skills", "databricks-test", "SKILL.md"))
	assert.Equal(t, consent.State{LastVersion: "1.30.0", LastRun: autoInstallTestNow.Add(5 * time.Minute), Consented: true, ID: "treatment-machine"}, state)
}

// The later run, one without the question, that finishes an install stopped
// after the skills keeps a skill the user edited since: Pi, set up after the
// install stopped, gets the edited skill, and Claude Code is still left for
// its plugin.
func TestAutoInstallFinishingAnInterruptedInstallKeepsEditedSkills(t *testing.T) {
	tests := []struct {
		name string
		kiro bool
	}{
		{
			name: "Cursor and Kiro link to the global directory",
			kiro: true,
		},
		{
			name: "Cursor alone has a copy",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			home, pluginInstalls := claudeAndCursorHome(t)
			if tc.kiro {
				// Kiro gets the skills with Cursor, so both link to the global directory.
				require.NoError(t, os.MkdirAll(filepath.Join(home, ".kiro"), 0o755))
			}
			origNotify := notifyInterrupt
			t.Cleanup(func() { notifyInterrupt = origNotify })
			var interrupt context.CancelFunc
			notifyInterrupt = func(ctx context.Context, sigs ...os.Signal) (context.Context, func() os.Signal) {
				ctx, interrupt = context.WithCancel(ctx)
				return ctx, func() os.Signal { return os.Interrupt }
			}
			installPlugin := installPluginForAgentFn
			installPluginForAgentFn = func(ctx context.Context, a *agents.Agent, scope, ref string) (installer.PluginRecord, error) {
				// Ctrl+C arrives while the agent CLI runs.
				interrupt()
				return installPlugin(ctx, a, scope, ref)
			}
			ctx, _, _ := loginContext(t, strings.NewReader(""), loginTerminal{})
			sig, _, state := runAutoInstallAfterLogin(t, ctx)
			require.Equal(t, os.Interrupt, sig)
			require.Equal(t, []string{agents.NameClaudeCode}, state.PluginAgents)
			cursorSkill := filepath.Join(home, ".cursor", "skills", "databricks-test")
			fi, err := os.Lstat(cursorSkill)
			require.NoError(t, err)
			if !tc.kiro {
				// The only agent with skill files gets a copy, which the edit below
				// leaves different from the global directory.
				require.Zero(t, fi.Mode()&os.ModeSymlink)
			} else if fi.Mode()&os.ModeSymlink == 0 {
				t.Skip("cannot create symlinks")
			}

			edited := filepath.Join(home, ".databricks", "aitools", "skills", "databricks-test", "SKILL.md")
			require.NoError(t, os.WriteFile(edited, []byte("my edits"), 0o644))
			require.NoError(t, os.MkdirAll(filepath.Join(home, ".pi", "agent"), 0o755))
			notifyInterrupt = origNotify
			installPluginForAgentFn = installPlugin
			outcomes, state := runAutoInstallAt(t, 5*time.Minute)

			assert.Equal(t, []protos.AitoolsAutoInstallOutcome{protos.AitoolsAutoInstallOutcomeInstalled}, outcomes)
			assert.Equal(t, 1, *pluginInstalls)
			assert.NoDirExists(t, filepath.Join(home, ".claude", "skills"))
			for _, path := range []string{edited, filepath.Join(home, ".pi", "agent", "skills", "databricks-test", "SKILL.md")} {
				content, err := os.ReadFile(path)
				require.NoError(t, err)
				assert.Equal(t, "my edits", string(content), path)
			}
			assert.Equal(t, consent.State{LastVersion: "1.30.0", LastRun: autoInstallTestNow.Add(5 * time.Minute), Consented: true, ID: "treatment-machine"}, state)
		})
	}
}

// On Unix a signal caught while the agent CLI runs ends the CLI before the
// install returns (see process.BackgroundInGroup). The state it ends with,
// after Cursor's skills wrote install state, still has the digest of that
// install state, and the agents the install gives their plugin, so a later run
// finishes the install and leaves Claude Code for its plugin.
func TestAutoInstallAfterAYesSavesTheDigestBeforeThePluginInstall(t *testing.T) {
	_, pluginInstalls := claudeAndCursorHome(t)
	installPlugin := installPluginForAgentFn
	var next toolsPlan
	installPluginForAgentFn = func(ctx context.Context, a *agents.Agent, scope, ref string) (installer.PluginRecord, error) {
		// The state the CLI would end with here.
		killed, err := consent.Load(ctx)
		require.NoError(t, err)
		require.True(t, killed.Installing)
		require.NotEmpty(t, killed.InstallStateDigest)
		// A later run has no yes at login.
		next, err = planTools(ctx, killed, false)
		require.NoError(t, err)
		return installPlugin(ctx, a, scope, ref)
	}
	ctx, _, _ := loginContext(t, strings.NewReader(""), loginTerminal{})

	runAutoInstallAfterLogin(t, ctx)

	assert.Equal(t, 1, *pluginInstalls)
	assert.True(t, next.fresh())
	assert.Equal(t, []string{"Cursor"}, planAgentNames(next.plan))
}

// runAutoInstallAt runs the hook at autoInstallTestNow plus elapsed and returns
// the reported outcomes and the stored state.
func runAutoInstallAt(t *testing.T, elapsed time.Duration) ([]protos.AitoolsAutoInstallOutcome, consent.State) {
	return runAutoInstallIn(t, cmdio.MockDiscard(t.Context()), elapsed)
}

// runAutoInstallIn is runAutoInstallAt for the hook run with ctx.
func runAutoInstallIn(t *testing.T, ctx context.Context, elapsed time.Duration) ([]protos.AitoolsAutoInstallOutcome, consent.State) {
	now = func() time.Time { return autoInstallTestNow.Add(elapsed) }
	ctx = telemetry.WithNewLogger(ctx)
	runAutoInstallHook(ctx)
	var outcomes []protos.AitoolsAutoInstallOutcome
	for _, e := range telemetry.BufferedEvents(ctx) {
		if e := e.AitoolsAutoInstallEvent; e != nil {
			outcomes = append(outcomes, e.Outcome)
		}
	}
	state, err := consent.Load(ctx)
	require.NoError(t, err)
	return outcomes, state
}

// failedAttempts is the state after attempts failed first installs of 1.30.0,
// the last at autoInstallTestNow plus elapsed.
func failedAttempts(attempts int, elapsed time.Duration) consent.State {
	return consent.State{LastVersion: "1.30.0", Attempts: attempts, LastAttempt: autoInstallTestNow.Add(elapsed), Consented: true, Installing: true, ID: "treatment-machine"}
}

// A machine with no agent to install for skips before the gate lookup, so a
// cron job or a job pod does not wait for it on every run. The version is not
// settled, so an agent set up later is still found.
func TestAutoInstallSkipsTheGateLookup(t *testing.T) {
	home := setupAutoInstallHome(t, "")
	require.NoError(t, os.RemoveAll(filepath.Join(home, ".cursor")))
	t.Cleanup(func() { gateOn = installer.GateOn })
	gateOn = func(context.Context, string) (bool, error) {
		t.Error("the gate was looked up")
		return true, nil
	}
	ctx := cmdio.MockDiscard(t.Context())
	ctx = telemetry.WithNewLogger(ctx)
	runAutoInstallHook(ctx)
	assert.Empty(t, telemetry.BufferedEvents(ctx))
	state, err := consent.Load(ctx)
	require.NoError(t, err)
	assert.Equal(t, consent.State{Consented: true, ID: "treatment-machine"}, state, "the version is not settled")
}

// DATABRICKS_CLI_DISABLE_AGENT_FEATURES turns auto-install off: no gate lookup, no install.
func TestAutoInstallOffWithAgentFeaturesDisabled(t *testing.T) {
	for _, tc := range []struct {
		name     string
		disabled []string
		install  bool
	}{
		{name: "unset", install: true},
		{name: "true", disabled: []string{"DATABRICKS_CLI_DISABLE_AGENT_FEATURES", "1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			agentEnv := append([]string{"CLAUDECODE", "1"}, tc.disabled...)
			home := setupAutoInstallHome(t, "", agentEnv...)
			lookups := 0
			t.Cleanup(func() { gateOn = installer.GateOn })
			gateOn = func(context.Context, string) (bool, error) {
				lookups++
				return true, nil
			}
			ctx := cmdio.MockDiscard(t.Context())
			ctx = telemetry.WithNewLogger(ctx)
			runAutoInstallHook(ctx)
			if tc.install {
				assert.Equal(t, 1, lookups)
				assert.FileExists(t, filepath.Join(home, ".cursor", "skills", "databricks-test", "SKILL.md"))
				return
			}
			assert.Zero(t, lookups)
			assert.NoDirExists(t, filepath.Join(home, ".cursor", "skills"))
			assert.Empty(t, telemetry.BufferedEvents(ctx))
			state, err := consent.Load(ctx)
			require.NoError(t, err)
			assert.Equal(t, consent.State{Consented: true, ID: "treatment-machine"}, state, "the seeded state is left as it was")
		})
	}
}

// With DATABRICKS_NOT_AN_AGENT set, a coding agent's run is not an agent's call: auto-install neither asks nor
// installs, and it does not look the gate up.
func TestAutoInstallSkipsUnderNotAnAgent(t *testing.T) {
	home := setupAutoInstallHome(t, "", "CLAUDECODE", "1")
	t.Cleanup(func() { gateOn = installer.GateOn })
	gateOn = func(context.Context, string) (bool, error) {
		t.Error("the gate was looked up")
		return true, nil
	}
	ctx := cmdio.MockDiscard(t.Context())
	ctx = telemetry.WithNewLogger(ctx)
	ctx = env.Set(ctx, "DATABRICKS_NOT_AN_AGENT", "1")
	runAutoInstallHook(ctx)
	assert.Empty(t, telemetry.BufferedEvents(ctx))
	assert.NoDirExists(t, filepath.Join(home, ".cursor", "skills"))
}

// Root running in a user's home (sudo with HOME kept) leaves the home alone:
// it takes no lock, reads and writes no state, looks no gate up and installs
// nothing, so the user's own runs can still write there. The same run as the
// user installs.
func TestAutoInstallSkipsRootInAUserHome(t *testing.T) {
	t.Run("root in a user's home", func(t *testing.T) {
		ctx, home, lookups := runRootInUserHome(t, true)
		assert.NoDirExists(t, filepath.Join(home, ".databricks"))
		assert.NoDirExists(t, filepath.Join(home, ".cursor", "skills"))
		assert.Zero(t, *lookups)
		assert.Empty(t, telemetry.BufferedEvents(ctx))
	})
	t.Run("the user", func(t *testing.T) {
		ctx, home, lookups := runRootInUserHome(t, false)
		assert.FileExists(t, filepath.Join(home, ".cursor", "skills", "databricks-test", "SKILL.md"))
		assert.Equal(t, 1, *lookups)
		state, err := consent.Load(ctx)
		require.NoError(t, err)
		assert.Equal(t, consent.State{LastVersion: "1.30.0", LastRun: autoInstallTestNow, Consented: true, ID: "treatment-machine"}, state)
	})
}

// runRootInUserHome runs the hook in a fresh home, as root in a user's home
// when rootInHome is set, and counts the gate lookups.
func runRootInUserHome(t *testing.T, rootInHome bool) (ctx context.Context, home string, lookups *int) {
	home = setupAutoInstallHome(t, "")
	if rootInHome {
		// The state the setup seeds would hide a state file or lock file
		// the run creates.
		require.NoError(t, os.RemoveAll(filepath.Join(home, ".databricks")))
	}
	t.Cleanup(func() { rootInUserHome = installer.RootInUserHome })
	rootInUserHome = func(context.Context) bool { return rootInHome }
	lookups = new(int)
	t.Cleanup(func() { gateOn = installer.GateOn })
	gateOn = func(context.Context, string) (bool, error) {
		*lookups++
		return true, nil
	}
	ctx = cmdio.MockDiscard(t.Context())
	ctx = telemetry.WithNewLogger(ctx)
	runAutoInstallHook(ctx)
	return ctx, home, lookups
}

// `databricks aitools auto-install disable` run in another terminal while the
// run looks the gate up stops the install.
func TestAutoInstallStopsAtAnOptOutStoredWhileItDecides(t *testing.T) {
	home := setupAutoInstallHome(t, "")
	t.Cleanup(func() { gateOn = installer.GateOn })
	gateOn = func(ctx context.Context, _ string) (bool, error) {
		_, err := consent.Set(ctx, consent.OptedOut)
		require.NoError(t, err)
		return true, nil
	}
	ctx := cmdio.MockDiscard(t.Context())
	ctx = telemetry.WithNewLogger(ctx)
	runAutoInstallHook(ctx)

	assert.NoDirExists(t, filepath.Join(home, ".cursor", "skills"))
	state, err := consent.Load(ctx)
	require.NoError(t, err)
	assert.Equal(t, consent.State{LastVersion: "1.30.0", LastRun: autoInstallTestNow, OptedOut: true, ID: "treatment-machine"}, state)
	var outcomes []protos.AitoolsAutoInstallOutcome
	for _, e := range telemetry.BufferedEvents(ctx) {
		if e := e.AitoolsAutoInstallEvent; e != nil {
			outcomes = append(outcomes, e.Outcome)
		}
	}
	assert.Equal(t, []protos.AitoolsAutoInstallOutcome{protos.AitoolsAutoInstallOutcomeSkippedOptOut}, outcomes)
}

// A global uninstall started while a run installs fails before it removes
// anything, instead of the run putting the tools back after the uninstall
// reported success. Once the run is done, it removes what the run installed.
func TestUninstallFailsWhileAnAutoInstallRuns(t *testing.T) {
	home := setupAutoInstallHome(t, "")
	noTelemetryAuth(t)
	skill := filepath.Join(home, ".cursor", "skills", "databricks-test", "SKILL.md")

	orig := uninstallSkillsFn
	t.Cleanup(func() { uninstallSkillsFn = orig })
	removals := 0
	uninstallSkillsFn = func(context.Context, installer.UninstallOptions) (*installer.UninstallResult, error) {
		removals++
		assert.FileExists(t, skill, "the run finished installing before the uninstall removed anything")
		return &installer.UninstallResult{SkillsChanged: 1}, nil
	}
	ctx := cmdio.MockDiscard(t.Context())
	uninstall := func() error {
		cmd := NewUninstallCmd()
		cmd.SetContext(ctx)
		cmd.SetArgs([]string{"--scope", "global"})
		cmd.SilenceErrors = true
		cmd.SilenceUsage = true
		return cmd.Execute()
	}

	t.Cleanup(func() { gateOn = installer.GateOn })
	// The run holds the auto-install lock while it looks the gate up.
	gateOn = func(context.Context, string) (bool, error) {
		err := uninstall()
		assert.ErrorContains(t, err, "an automatic installation of Databricks AI tools is running; run this command again when it finishes")
		assert.Zero(t, removals)
		return true, nil
	}
	runAutoInstallHook(telemetry.WithNewLogger(cmdio.MockDiscard(t.Context())))
	require.FileExists(t, skill)
	state, err := consent.Load(ctx)
	require.NoError(t, err)
	assert.False(t, state.OptedOut, "the failed uninstall stores no opt-out")

	require.NoError(t, uninstall())
	assert.Equal(t, 1, removals)
	state, err = consent.Load(ctx)
	require.NoError(t, err)
	assert.Equal(t, consent.State{LastVersion: "1.30.0", LastRun: autoInstallTestNow, OptedOut: true, ID: "treatment-machine"}, state)
}

// A global installation the CLI made counts as the user's consent on a run
// that could auto-install. The machine settled the version already, so the
// runs install nothing and only the consent changes. Only a run that stores
// the consent logs the consent event.
func TestAutoInstallStoresTheConsentOfAnExistingInstall(t *testing.T) {
	const settled = `{"id": "treatment-machine", "last_version": "1.30.0", "last_run": "2026-01-02T03:04:05Z"}`
	tests := []struct {
		name  string
		state string
		// global and project write install state in that scope.
		global  bool
		project bool
		// mcpOnly writes global install state that records only MCP servers.
		mcpOnly bool
		// untracked puts skills in the global directory without install state.
		untracked bool
		env       []string
		want      consent.Status
		// wantEvent is set when the run stores the consent, the only case
		// that logs the consent event.
		wantEvent bool
	}{
		{name: "global install state", global: true, want: consent.Given, wantEvent: true},
		{name: "no installation", want: consent.Unknown},
		{name: "skills without install state", untracked: true, want: consent.Unknown},
		{name: "a project installation", project: true, want: consent.Unknown},
		{name: "global install state of MCP servers only", mcpOnly: true, want: consent.Unknown},
		{name: "an opt-out stays", state: `{"id": "treatment-machine", "last_version": "1.30.0", "last_run": "2026-01-02T03:04:05Z", "opted_out": true}`, global: true, want: consent.OptedOut},
		{name: "a consent stays", state: `{"id": "treatment-machine", "last_version": "1.30.0", "last_run": "2026-01-02T03:04:05Z", "consented": true}`, global: true, want: consent.Given},
		{name: "not in CI", global: true, env: []string{"CI", "true"}, want: consent.Unknown},
		{name: "not with the environment opt-out", global: true, env: []string{consent.EnvVar, "false"}, want: consent.Unknown},
		{name: "not on a development build", global: true, env: []string{"DATABRICKS_AITOOLS_AUTO_INSTALL_CLI_VERSION", "1.30.0-dev+abcdef123456"}, want: consent.Unknown},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			state := tc.state
			if state == "" {
				state = settled
			}
			home := setupAutoInstallHome(t, state, tc.env...)
			globalDir := filepath.Join(home, ".databricks", "aitools", "skills")
			project := t.TempDir()
			t.Chdir(project)
			recorded := &installer.InstallState{SchemaVersion: installer.CurrentSchemaVersion, Skills: map[string]string{"databricks-test": "1.0.0"}}
			if tc.global {
				require.NoError(t, installer.SaveState(globalDir, recorded))
			}
			if tc.project {
				require.NoError(t, installer.SaveState(filepath.Join(project, ".databricks", "aitools", "skills"), recorded))
			}
			if tc.mcpOnly {
				require.NoError(t, os.MkdirAll(globalDir, 0o755))
				require.NoError(t, os.WriteFile(filepath.Join(globalDir, ".state.json"), []byte(`{"mcp": {"servers": {}}}`), 0o600))
			}
			if tc.untracked {
				require.NoError(t, os.MkdirAll(filepath.Join(globalDir, "databricks-test"), 0o755))
				require.NoError(t, os.WriteFile(filepath.Join(globalDir, "databricks-test", "SKILL.md"), []byte("mine"), 0o644))
			}
			t.Cleanup(func() { gateOn = installer.GateOn })
			gateOn = func(context.Context, string) (bool, error) {
				t.Error("the gate was looked up")
				return true, nil
			}
			ctx := telemetry.WithNewLogger(cmdio.MockDiscard(t.Context()))
			runAutoInstallHook(ctx)

			got, err := consent.Load(ctx)
			require.NoError(t, err)
			assert.Equal(t, tc.want, got.Consent())
			var seeded consent.State
			require.NoError(t, json.Unmarshal([]byte(state), &seeded))
			got.OptedOut, got.Consented = seeded.OptedOut, seeded.Consented
			assert.Equal(t, seeded, got, "nothing else changes")
			var wantEvents []protos.DatabricksCliLog
			if tc.wantEvent {
				wantEvents = append(wantEvents, consentEvent(protos.AitoolsConsentOccasionExistingInstall, protos.AitoolsConsentAnswerConsented, protos.AitoolsStoredConsentUnknown))
			}
			assert.Equal(t, wantEvents, consentEvents(ctx))
			assert.Len(t, telemetry.BufferedEvents(ctx), len(wantEvents), "the run logs no other event")
		})
	}
}

func TestToolsPlanNewAgents(t *testing.T) {
	claude := &agents.Agent{DisplayName: "Claude Code"}
	cursor := &agents.Agent{DisplayName: "Cursor"}
	codex := &agents.Agent{DisplayName: "Codex CLI"}
	plan := []installer.AgentPlanItem{
		{Agent: claude, Delivery: installer.DeliveryPlugin},
		{Agent: cursor, Delivery: installer.DeliverySkills},
		{Agent: codex, Delivery: installer.DeliveryPlugin, CliMissing: true},
	}

	assert.Equal(t, []string{"Claude Code", "Cursor"}, toolsPlan{plan: plan}.newAgents())
	assert.Empty(t, toolsPlan{plan: plan[2:]}.newAgents(), "an agent that keeps its plugin gets nothing")
	assert.Empty(t, toolsPlan{existing: &installer.InstallState{}, plan: plan}.newAgents(), "an update names no new agent")
}

// runAutoInstallHook runs the hook as the root command does after
// `databricks jobs list` succeeded, and returns the signal it caught.
func runAutoInstallHook(ctx context.Context) os.Signal {
	// Each run stands for a command of its own, with the records that the
	// root command gives each execution.
	ctx = consent.WithDeclineRecord(installer.WithInstallRecord(ctx))
	ctx = dbr.MockRuntime(ctx, dbr.Environment{})
	root := &cobra.Command{Use: "databricks"}
	jobs := &cobra.Command{Use: "jobs"}
	list := &cobra.Command{Use: "list"}
	root.AddCommand(jobs)
	jobs.AddCommand(list)
	list.SetContext(ctx)
	return autoUpdateAfterCommand(list.Context(), list)
}

// setupAutoInstallHome gives the run a clean environment with Cursor's config
// dir, a skills server, the gate on and a released CLI version. state seeds
// the auto-install state (by default, a treatment-arm machine id and the
// user's consent). env adds key/value pairs to the environment, such as a
// coding agent's env var.
func setupAutoInstallHome(t *testing.T, state string, env ...string) string {
	t.Helper()
	home := t.TempDir()
	cacheDir := t.TempDir()
	url := serveSkills(t, autoInstallTestManifest, map[string]string{
		"/test-ref/skills/databricks-test/SKILL.md": "---\nname: databricks-test\n---\n",
	})
	kv := []string{
		"HOME", home,
		"USERPROFILE", home,
		"XDG_CONFIG_HOME", filepath.Join(home, ".config"),
		"APPDATA", filepath.Join(home, "AppData", "Roaming"),
		"DATABRICKS_CACHE_DIR", cacheDir,
		"DATABRICKS_SKILLS_REF", "test-ref",
		"DATABRICKS_SKILLS_BASE_URL", url,
		"DATABRICKS_AITOOLS_AUTO_INSTALL_CLI_VERSION", "1.30.0",
		// The tests that run the root command get their cmdio from this
		// environment, and color follows TERM; without one the card is plain.
		"TERM", "xterm-256color",
	}
	kv = append(kv, env...)
	// Windows sockets need SystemRoot.
	if v, ok := os.LookupEnv("SystemRoot"); ok {
		kv = append(kv, "SystemRoot", v)
	}
	isolateAgents(t, kv...)
	t.Cleanup(func() { now = time.Now })
	now = func() time.Time { return autoInstallTestNow }
	// A test's stdin holds the answer before the question is shown, so the
	// answer must not be discarded as typed ahead.
	prevWindow := typedAheadWindow
	t.Cleanup(func() { typedAheadWindow = prevWindow })
	typedAheadWindow = 0
	setAgentCLIsStoppable(t, true)

	require.NoError(t, os.MkdirAll(filepath.Join(home, ".cursor"), 0o755))
	if state == "" {
		state = `{"id": "treatment-machine", "consented": true}`
	}
	stateDir := filepath.Join(home, ".databricks", "aitools")
	require.NoError(t, os.MkdirAll(stateDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(stateDir, "auto-install.json"), []byte(state), 0o600))
	gate := `{"0.0.0": {"appkit": "0.84.0", "skills": "0.2.30", "auto_install": true}}`
	require.NoError(t, os.WriteFile(filepath.Join(cacheDir, "compat-manifest.json"), []byte(gate), 0o600))
	return home
}

// twoSkillsManifest lists two skills: databricks-a, then databricks-b.
const twoSkillsManifest = `{
  "version": "2",
  "updated_at": "2026-01-01T00:00:00Z",
  "skills": {
    "databricks-a": {"version": "1.0.0", "description": "Skill A", "files": ["SKILL.md"], "repo_dir": "skills"},
    "databricks-b": {"version": "1.0.0", "description": "Skill B", "files": ["SKILL.md"], "repo_dir": "skills"}
  }
}`

// twoSkillsSource is a skills source with twoSkillsManifest whose
// databricks-b file stalls while stalled is set: it answers only once the
// request ends. onStall runs when a request for it stalls. fetched counts the
// requests per skill file path.
type twoSkillsSource struct {
	url     string
	stalled atomic.Bool
	onStall func()
	mu      sync.Mutex
	fetched map[string]int
}

func serveTwoSkills(t *testing.T) *twoSkillsSource {
	s := &twoSkillsSource{fetched: map[string]int{}}
	s.stalled.Store(true)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/test-ref/manifest.json":
			_, _ = io.WriteString(w, twoSkillsManifest)
			return
		case "/test-ref/skills/databricks-a/SKILL.md", "/test-ref/skills/databricks-b/SKILL.md":
		default:
			http.NotFound(w, r)
			return
		}
		s.mu.Lock()
		s.fetched[r.URL.Path]++
		s.mu.Unlock()
		if strings.Contains(r.URL.Path, "databricks-b") && s.stalled.Load() {
			if s.onStall != nil {
				s.onStall()
			}
			<-r.Context().Done()
			return
		}
		name := strings.Split(r.URL.Path, "/")[3]
		_, _ = io.WriteString(w, "---\nname: "+name+"\n---\n")
	}))
	t.Cleanup(srv.Close)
	s.url = srv.URL
	t.Setenv("DATABRICKS_SKILLS_BASE_URL", srv.URL)
	return s
}

// fetches returns how often the file of skill was requested.
func (s *twoSkillsSource) fetches(skill string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.fetched["/test-ref/skills/"+skill+"/SKILL.md"]
}

// autoInstallEvents returns the auto-install events buffered in ctx.
func autoInstallEvents(ctx context.Context) []protos.AitoolsAutoInstallEvent {
	var events []protos.AitoolsAutoInstallEvent
	for _, e := range telemetry.BufferedEvents(ctx) {
		if e := e.AitoolsAutoInstallEvent; e != nil {
			events = append(events, *e)
		}
	}
	return events
}

// recordedSkills returns the skills the install record in the global skills
// directory of home lists.
func recordedSkills(t *testing.T, home string) map[string]string {
	state, err := installer.LoadState(filepath.Join(home, ".databricks", "aitools", "skills"))
	require.NoError(t, err)
	require.NotNil(t, state, "the install record")
	return state.Skills
}

// An install after a command that runs out of time fails the attempt with the
// timeout category, and records the skills it finished, so the next attempt
// fetches only the rest.
func TestAutoInstallRecordsFinishedSkillsWhenItRunsOutOfTime(t *testing.T) {
	home := setupAutoInstallHome(t, "")
	src := serveTwoSkills(t)
	origTimeout := installTimeout
	t.Cleanup(func() { installTimeout = origTimeout })
	installTimeout = 500 * time.Millisecond
	ctx := telemetry.WithNewLogger(cmdio.MockDiscard(t.Context()))

	assert.Nil(t, runAutoInstallHook(ctx))

	events := autoInstallEvents(ctx)
	require.Len(t, events, 1)
	assert.Equal(t, protos.AitoolsAutoInstallOutcomeFailed, events[0].Outcome)
	assert.Equal(t, protos.AitoolsErrorCategoryTimeout, events[0].ErrorCategory)
	assert.Equal(t, map[string]string{"databricks-a": "1.0.0"}, recordedSkills(t, home))
	assert.FileExists(t, filepath.Join(home, ".cursor", "skills", "databricks-a", "SKILL.md"))
	assert.NoDirExists(t, filepath.Join(home, ".cursor", "skills", "databricks-b"))
	state, err := consent.Load(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, state.Attempts)
	assert.True(t, state.Installing)

	src.stalled.Store(false)
	outcomes, state := runAutoInstallAt(t, 5*time.Minute)

	assert.Equal(t, []protos.AitoolsAutoInstallOutcome{protos.AitoolsAutoInstallOutcomeInstalled}, outcomes)
	assert.Equal(t, consent.State{LastVersion: "1.30.0", LastRun: autoInstallTestNow.Add(5 * time.Minute), Consented: true, ID: "treatment-machine"}, state)
	assert.Equal(t, 1, src.fetches("databricks-a"), "the next attempt skips the finished skill")
	assert.Equal(t, map[string]string{"databricks-a": "1.0.0", "databricks-b": "1.0.0"}, recordedSkills(t, home))
	assert.FileExists(t, filepath.Join(home, ".cursor", "skills", "databricks-b", "SKILL.md"))
}

// A first install killed partway through, before the attempt gets control
// back, leaves the install state of the skills it finished and the digest of
// that state. The next run finishes it as a first install: an update of the
// pinned release would find that release up to date and settle the version
// with databricks-b missing.
func TestAutoInstallFinishesAFirstInstallKilledPartway(t *testing.T) {
	home := setupAutoInstallHome(t, "")
	src := serveTwoSkills(t)
	origTimeout := installTimeout
	t.Cleanup(func() { installTimeout = origTimeout })
	installTimeout = 500 * time.Millisecond
	ctx := telemetry.WithNewLogger(cmdio.MockDiscard(t.Context()))
	// What is on disk while databricks-b downloads is what a kill leaves.
	var killed consent.State
	src.onStall = func() {
		var err error
		killed, err = consent.Load(ctx)
		assert.NoError(t, err)
	}

	assert.Nil(t, runAutoInstallHook(ctx))
	require.NoError(t, consent.UpdateState(ctx, func(s *consent.State) { s.InstallStateDigest = killed.InstallStateDigest }))

	src.stalled.Store(false)
	outcomes, _ := runAutoInstallAt(t, 5*time.Minute)

	assert.Equal(t, []protos.AitoolsAutoInstallOutcome{protos.AitoolsAutoInstallOutcomeInstalled}, outcomes)
	assert.Equal(t, map[string]string{"databricks-a": "1.0.0", "databricks-b": "1.0.0"}, recordedSkills(t, home))
	assert.FileExists(t, filepath.Join(home, ".cursor", "skills", "databricks-b", "SKILL.md"))
}

// Ctrl+C, a request to terminate or the terminal closing during the install
// after a command stops it. The skills it finished are recorded, the attempt
// fails with the interrupted category, and the signal is returned so that the
// CLI ends by it and the shell stops the script that ran the command.
func TestAutoInstallAfterACommandStopsWhenInterrupted(t *testing.T) {
	home := setupAutoInstallHome(t, "")
	src := serveTwoSkills(t)
	origNotify := notifyInterrupt
	t.Cleanup(func() { notifyInterrupt = origNotify })
	var caught []os.Signal
	var interrupted atomic.Bool
	calls := 0
	notifyInterrupt = func(ctx context.Context, sigs ...os.Signal) (context.Context, func() os.Signal) {
		calls++
		if calls == 1 {
			// The gate lookup.
			return ctx, func() os.Signal { return nil }
		}
		caught = sigs
		ctx, cancel := context.WithCancel(ctx)
		// Ctrl+C arrives while the second skill downloads.
		src.onStall = func() {
			interrupted.Store(true)
			cancel()
		}
		return ctx, func() os.Signal {
			cancel()
			if interrupted.Load() {
				return os.Interrupt
			}
			return nil
		}
	}
	ctx := telemetry.WithNewLogger(cmdio.MockDiscard(t.Context()))

	assert.Equal(t, os.Interrupt, runAutoInstallHook(ctx))

	assert.Equal(t, process.InterruptSignals(), caught)
	events := autoInstallEvents(ctx)
	require.Len(t, events, 1)
	assert.Equal(t, protos.AitoolsAutoInstallOutcomeFailed, events[0].Outcome)
	assert.Equal(t, protos.AitoolsErrorCategoryCommandInterrupted, events[0].ErrorCategory)
	assert.Equal(t, map[string]string{"databricks-a": "1.0.0"}, recordedSkills(t, home))
	assert.NoDirExists(t, filepath.Join(home, ".cursor", "skills", "databricks-b"))
	state, err := consent.Load(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, state.Attempts)
	assert.Equal(t, autoInstallTestNow, state.LastAttempt)
}

// serveReleases serves the skills of every ref: the manifest that manifests
// names for it, or autoInstallTestManifest, and the file of databricks-test.
func serveReleases(t *testing.T, manifests map[string]string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ref, path, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
		switch path {
		case "manifest.json":
			manifest, ok := manifests[ref]
			if !ok {
				manifest = autoInstallTestManifest
			}
			_, _ = io.WriteString(w, manifest)
		case "skills/databricks-test/SKILL.md":
			_, _ = io.WriteString(w, "---\nname: databricks-test\n---\n")
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// runAutoInstallEvents runs the hook as version and returns the auto-install
// events it reported.
func runAutoInstallEvents(t *testing.T, version string) []protos.AitoolsAutoInstallEvent {
	t.Setenv("DATABRICKS_AITOOLS_AUTO_INSTALL_CLI_VERSION", version)
	ctx := telemetry.WithNewLogger(cmdio.MockDiscard(t.Context()))
	runAutoInstallHook(ctx)
	return autoInstallEvents(ctx)
}

// releases returns the outcome and the releases of events.
func releases(events []protos.AitoolsAutoInstallEvent) [][4]string {
	var out [][4]string
	for _, e := range events {
		out = append(out, [4]string{string(e.Outcome), e.FromRelease, e.ToRelease, e.LatestRelease})
	}
	return out
}

// The event of a run that installs or updates the tools reports the release
// the machine was on and the one it ended on, as <major>.<minor>.<patch>. A
// release that DATABRICKS_SKILLS_REF names is no latest release.
func TestAutoInstallReportsReleases(t *testing.T) {
	setupAutoInstallHome(t, "")
	t.Setenv("DATABRICKS_SKILLS_BASE_URL", serveReleases(t, map[string]string{
		"v0.2.0": strings.Replace(autoInstallTestManifest, `"version": "1.0.0"`, `"version": "0.9.0"`, 1),
	}))

	t.Setenv("DATABRICKS_SKILLS_REF", "v0.2.0")
	assert.Equal(t, [][4]string{{"INSTALLED", "", "0.2.0", ""}}, releases(runAutoInstallEvents(t, "1.30.0")), "a first install")

	t.Setenv("DATABRICKS_SKILLS_REF", "v0.3.0")
	assert.Equal(t, [][4]string{{"INSTALLED", "0.2.0", "0.3.0", ""}}, releases(runAutoInstallEvents(t, "1.31.0")), "an update")
	assert.Equal(t, [][4]string{{"UP_TO_DATE", "0.3.0", "0.3.0", ""}}, releases(runAutoInstallEvents(t, "1.32.0")), "up to date")
}

// A ref that is no release, such as a branch, is reported as no release.
func TestAutoInstallReportsNoReleaseForABranch(t *testing.T) {
	setupAutoInstallHome(t, "")
	assert.Equal(t, [][4]string{{"INSTALLED", "", "", ""}}, releases(runAutoInstallEvents(t, "1.30.0")))
}

// A run that tracks the latest release reports it without a second lookup,
// and reports no latest release when the lookup failed: the release it
// installed is then a fallback.
func TestAutoInstallReportsTheLatestReleaseWithOneLookup(t *testing.T) {
	for _, tc := range []struct {
		name       string
		lookupErr  error
		wantLatest string
	}{
		{name: "the lookup answers", wantLatest: "0.3.0"},
		{name: "the lookup fails", lookupErr: errors.New("no route to the skills host")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setupAutoInstallHome(t, "")
			t.Setenv("DATABRICKS_SKILLS_REF", "")
			t.Setenv("DATABRICKS_SKILLS_BASE_URL", serveReleases(t, nil))
			compat := `{"0.0.0": {"appkit": "0.84.0", "skills": "0.0.1", "use_latest": true, "auto_install": true}}`
			require.NoError(t, os.WriteFile(filepath.Join(os.Getenv("DATABRICKS_CACHE_DIR"), "compat-manifest.json"), []byte(compat), 0o600))
			prev := skills.LatestSkillsReleaseRefFn
			t.Cleanup(func() { skills.LatestSkillsReleaseRefFn = prev })
			lookups := 0
			skills.LatestSkillsReleaseRefFn = func(context.Context) (string, error) {
				lookups++
				if tc.lookupErr != nil {
					return "", tc.lookupErr
				}
				return "v0.3.0", nil
			}

			events := runAutoInstallEvents(t, "1.30.0")
			require.Len(t, events, 1)
			assert.Equal(t, protos.AitoolsAutoInstallOutcomeInstalled, events[0].Outcome)
			assert.NotEmpty(t, events[0].ToRelease)
			assert.Equal(t, tc.wantLatest, events[0].LatestRelease)
			assert.Equal(t, 1, lookups, "latest-release lookups")
		})
	}
}

// A run that a compatibility pin sends to a release reports no latest
// release: it did not look the latest one up.
func TestAutoInstallReportsNoLatestReleaseForACompatibilityPin(t *testing.T) {
	setupAutoInstallHome(t, "")
	t.Setenv("DATABRICKS_SKILLS_REF", "")
	t.Setenv("DATABRICKS_SKILLS_BASE_URL", serveReleases(t, nil))
	compat := `{"0.0.0": {"appkit": "0.84.0", "skills": "0.3.0", "auto_install": true}}`
	require.NoError(t, os.WriteFile(filepath.Join(os.Getenv("DATABRICKS_CACHE_DIR"), "compat-manifest.json"), []byte(compat), 0o600))
	prev := skills.LatestSkillsReleaseRefFn
	t.Cleanup(func() { skills.LatestSkillsReleaseRefFn = prev })
	skills.LatestSkillsReleaseRefFn = func(context.Context) (string, error) {
		t.Error("a pinned run looked the latest release up")
		return "", errors.New("unexpected lookup")
	}

	assert.Equal(t, [][4]string{{"INSTALLED", "", "0.3.0", ""}}, releases(runAutoInstallEvents(t, "1.30.0")))
}

// trackLatestWithoutALookup makes the run track the latest release, and
// fails the test when it looks that release up.
func trackLatestWithoutALookup(t *testing.T) {
	t.Helper()
	t.Setenv("DATABRICKS_SKILLS_REF", "")
	compat := `{"0.0.0": {"appkit": "0.84.0", "skills": "0.0.1", "use_latest": true, "auto_install": true}}`
	require.NoError(t, os.WriteFile(filepath.Join(os.Getenv("DATABRICKS_CACHE_DIR"), "compat-manifest.json"), []byte(compat), 0o600))
	prev := skills.LatestSkillsReleaseRefFn
	t.Cleanup(func() { skills.LatestSkillsReleaseRefFn = prev })
	skills.LatestSkillsReleaseRefFn = func(context.Context) (string, error) {
		t.Error("a run that tried no install looked the latest release up")
		return "", errors.New("unexpected lookup")
	}
}

// A run that keeps skills without install state tries no install, so it
// reports no latest release and makes no lookup for the event.
func TestAutoInstallReportsNoLatestReleaseWhenItKeepsUntrackedSkills(t *testing.T) {
	home := setupAutoInstallHome(t, "")
	trackLatestWithoutALookup(t)
	require.NoError(t, os.MkdirAll(filepath.Join(home, ".databricks", "aitools", "skills", "databricks-mine"), 0o755))

	assert.Equal(t, [][4]string{{"KEPT", "", "", ""}}, releases(runAutoInstallEvents(t, "1.30.0")))
}

// A run whose every agent already has the plugin tries no install either.
func TestAutoInstallReportsNoLatestReleaseWhenEveryAgentHasThePlugin(t *testing.T) {
	home := setupAutoInstallHome(t, "")
	trackLatestWithoutALookup(t)
	require.NoError(t, os.RemoveAll(filepath.Join(home, ".cursor")))
	require.NoError(t, os.MkdirAll(filepath.Join(home, ".claude"), 0o755))
	orig := pluginAlreadyInstalledFn
	t.Cleanup(func() { pluginAlreadyInstalledFn = orig })
	pluginAlreadyInstalledFn = func(context.Context, *agents.Agent, string) bool { return true }

	assert.Equal(t, [][4]string{{"UP_TO_DATE", "", "", ""}}, releases(runAutoInstallEvents(t, "1.30.0")))
}

// A failed update reports the release the machine was on, and no other.
func TestAutoInstallReportsTheReleaseBeforeAFailedRun(t *testing.T) {
	setupAutoInstallHome(t, "")
	t.Setenv("DATABRICKS_SKILLS_BASE_URL", serveReleases(t, nil))
	t.Setenv("DATABRICKS_SKILLS_REF", "v0.2.0")
	assert.Equal(t, [][4]string{{"INSTALLED", "", "0.2.0", ""}}, releases(runAutoInstallEvents(t, "1.30.0")))

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)
	t.Setenv("DATABRICKS_SKILLS_BASE_URL", srv.URL)
	t.Setenv("DATABRICKS_SKILLS_REF", "v0.3.0")
	assert.Equal(t, [][4]string{{"FAILED", "0.2.0", "", ""}}, releases(runAutoInstallEvents(t, "1.31.0")))
}
