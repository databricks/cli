package geniecode

import (
	"context"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/databricks/cli/libs/agent"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/dbr"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/telemetry"
	"github.com/databricks/cli/libs/telemetry/protos"
	"github.com/databricks/cli/libs/versioncheck"
	"github.com/databricks/databricks-sdk-go/useragent"
	"github.com/spf13/cobra"
)

const (
	// humanRunsForTip is how many commands in a row a person must run before
	// the tip shows. One command at a terminal proves little: coding agents
	// and scripts can run in one too. The count stops here, so a streak that
	// waits for tipInterval costs no more writes.
	humanRunsForTip = 3

	// tipInterval is the least time between two tips.
	tipInterval = 7 * 24 * time.Hour

	// tipWidth keeps the tip readable in an 80-column terminal.
	tipWidth = 80
)

// TipState is what the terminal tip remembers between runs. It is stored with
// the auto-install state (see autoinstall.UpdateGenieCodeTip), so the CLI
// keeps one small state file and lock rather than adding another.
type TipState struct {
	// HumanRuns counts the latest commands in a row that a person ran, up to
	// humanRunsForTip.
	HumanRuns int `json:"human_runs,omitempty"`

	// LastShown is when the tip was last shown.
	LastShown time.Time `json:"last_shown,omitzero"`
}

// TipInputs is what cmd/root knows about the run that the tip cannot find out
// itself: shared libraries must not import libs/aitools.
type TipInputs struct {
	// CI is set when the CLI runs in continuous integration.
	CI bool

	// CalledByTool is set for a command that other programs call rather than
	// people: a credential helper, or a CLI process the CLI started.
	CalledByTool bool

	// RootInUserHome is set when the CLI runs as root in another user's home,
	// where writing the state would leave a file the user cannot change.
	RootInUserHome bool

	// Update applies change to the stored TipState and saves it when change
	// reports that it changed it.
	Update func(ctx context.Context, change func(*TipState) bool) error
}

// MaybeShowTip counts the command that just ended toward the Genie Code CLI
// tip, and prints the tip on stderr after humanRunsForTip commands in a row
// that a person ran, unless Genie Code CLI is on PATH or the tip was shown
// within tipInterval. cmd/root calls it once the command's output, and its
// error, have been written, so the tip never lands inside them. It is
// best-effort and makes no network calls of its own: a state it cannot read,
// lock or save shows no tip, it never fails the command, and a tip it shows is
// logged as a hint event that goes out with the run's telemetry upload.
func MaybeShowTip(ctx context.Context, cmd *cobra.Command, runErr error, in TipInputs) {
	defer func() {
		if r := recover(); r != nil {
			log.Debugf(ctx, "genie code tip: panic: %v", r)
		}
	}()
	kind := classify(gatherFacts(ctx, cmd, runErr, in))
	if kind == ignoredRun {
		return
	}
	now := time.Now()
	var show bool
	err := in.Update(ctx, func(s *TipState) bool {
		next, shows := step(*s, kind, now, Installed)
		changed := next.HumanRuns != s.HumanRuns || !next.LastShown.Equal(s.LastShown)
		*s, show = next, shows
		return changed
	})
	if err != nil {
		log.Debugf(ctx, "genie code tip: %v", err)
		return
	}
	if show {
		cmdio.LogString(ctx, "\n"+tipText(ctx))
		telemetry.Log(ctx, protos.DatabricksCliLog{
			AitoolsHintEvent: &protos.AitoolsHintEvent{HintKind: protos.AitoolsHintKindGenieCodeCliTip},
		})
	}
}

// tipText is the tip. It names no way to turn it off; the agent features
// switch (see Disabled) turns it off silently, with the other agent nudges.
// It gives the install command for each operating system, as the sign-in
// page's tabs do. The commands are longer than tipWidth and cannot be broken
// without breaking a copy and paste of them, so each gets a line of its own,
// which the terminal wraps.
func tipText(ctx context.Context) string {
	return ansi.Wordwrap(cmdio.Bold(ctx, "Tip:")+" "+Pitch, tipWidth, "") + "\n" +
		"Install Genie Code CLI with the command for your operating system.\n" +
		"macOS or Linux: " + cmdio.Cyan(ctx, InstallCommandUnix) + "\n" +
		"Windows: " + cmdio.Cyan(ctx, InstallCommandWindows) + "\n" +
		"Then run " + cmdio.Cyan(ctx, Binary) + " in your project folder to get started.\n" +
		"Learn more: " + DocsURL
}

// runKind is what a finished command tells about whether a person ran it.
type runKind int

const (
	// ignoredRun leaves the count alone: the command says nothing either way
	// (help, or a person's command that failed), the tip is off, or the tip
	// must not write its state.
	ignoredRun runKind = iota

	// humanRun adds to the count.
	humanRun

	// otherRun resets the count.
	otherRun
)

// runFacts are the inputs of classify.
type runFacts struct {
	// ignoredCommand: help, shell completion, version, a hidden command, or
	// one that other programs call.
	ignoredCommand bool
	// off: the agent features switch or DATABRICKS_NOT_AN_AGENT, which keeps
	// an eval baseline's machine as it is.
	off bool
	// cannotWrite: Databricks Runtime, whose home does not outlive the
	// cluster, or root in another user's home.
	cannotWrite bool
	// failed: a typo or an expired login says nothing about who ran the
	// command, so it neither adds to nor resets the count.
	failed bool
	agent  bool
	ci     bool
	// notTerminal: stdin, stdout or stderr is not a terminal, the check the AI
	// tools question at login uses to tell that a person is watching.
	notTerminal bool
	jsonOutput  bool
}

// classify decides from f how the run counts.
func classify(f runFacts) runKind {
	switch {
	case f.ignoredCommand, f.off, f.cannotWrite:
		return ignoredRun
	case f.agent, f.ci, f.notTerminal, f.jsonOutput:
		return otherRun
	case f.failed:
		return ignoredRun
	}
	return humanRun
}

// step returns the state after a run of kind at now, and whether the run shows
// the tip. installed is called only when the tip is otherwise due.
func step(s TipState, kind runKind, now time.Time, installed func() bool) (TipState, bool) {
	switch kind {
	case ignoredRun:
	case otherRun:
		s.HumanRuns = 0
	case humanRun:
		s.HumanRuns = min(s.HumanRuns+1, humanRunsForTip)
		if s.HumanRuns == humanRunsForTip && !shownRecently(s, now) && !installed() {
			return TipState{LastShown: now.UTC()}, true
		}
	}
	return s, false
}

// shownRecently reports whether the tip was shown within tipInterval of now. A
// LastShown after now (the clock was set back) does not count, or the tip
// would stay away until the clock caught up.
func shownRecently(s TipState, now time.Time) bool {
	since := now.Sub(s.LastShown)
	return since >= 0 && since < tipInterval
}

func gatherFacts(ctx context.Context, cmd *cobra.Command, runErr error, in TipInputs) runFacts {
	return runFacts{
		ignoredCommand: in.CalledByTool || ignoredCommand(cmd),
		off:            Disabled(ctx) || agent.NotAnAgent(ctx),
		// Without the detection (a command run without root.Execute) the CLI
		// does not run on Databricks Runtime.
		cannotWrite: in.RootInUserHome || (dbr.HasDetection(ctx) && dbr.RunsOnRuntime(ctx)),
		failed:      runErr != nil,
		agent:       useragent.AgentProvider() != "",
		ci:          in.CI,
		// Cobra handles --help and flag errors before the root pre-run sets
		// cmdio up.
		notTerminal: !cmdio.HasIO(ctx) || !cmdio.IsPagerSupported(ctx),
		jsonOutput:  jsonOutput(cmd),
	}
}

// ignoredCommand reports whether cmd's output is help, shell completion or the
// version, or cmd is hidden. A command group, the root included (its --version
// flag), prints its help when it runs.
func ignoredCommand(cmd *cobra.Command) bool {
	if versioncheck.IsExemptCommand(cmd) || cmd.HasSubCommands() {
		return true
	}
	if f := cmd.Flags().Lookup("help"); f != nil && f.Changed {
		return true
	}
	for c := cmd; c != nil; c = c.Parent() {
		if c.Hidden {
			return true
		}
	}
	return false
}

// jsonOutput reports whether cmd ran with --output json, also when it was set
// through DATABRICKS_OUTPUT_FORMAT.
func jsonOutput(cmd *cobra.Command) bool {
	f := cmd.Flag("output")
	return f != nil && f.Value.String() == string(flags.OutputJSON)
}
