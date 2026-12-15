package aitools

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"runtime"
	"time"

	"github.com/databricks/cli/libs/agent"
	"github.com/databricks/cli/libs/aitools/agents"
	"github.com/databricks/cli/libs/aitools/installer"
	"github.com/databricks/cli/libs/aitools/installer/consent"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/log/handler"
	"github.com/databricks/cli/libs/process"
	"github.com/databricks/cli/libs/skills"
	"github.com/databricks/databricks-sdk-go/useragent"
	"github.com/spf13/cobra"
)

// Seams of the question and of the install after a "yes"; tests replace them.
var (
	// gateTimeout bounds the gate lookup of the question, one compatibility
	// manifest fetch. Tests raise it.
	gateTimeout = time.Second
	// gateOn is installer.GateOn.
	gateOn = installer.GateOn
	// newID is installer.NewID.
	newID = installer.NewID
	// rootInUserHome is installer.RootInUserHome.
	rootInUserHome = installer.RootInUserHome
	// agentCLIsStoppable reports whether stopping an agent CLI stops its
	// descendants too. On Windows it stops only the CLI (see
	// process.WithProcessGroup): a descendant left running when the timeout of
	// an agent command or a signal stopped the CLI could still be installing
	// after the run released the lock. So auto-install there runs no agent
	// CLI, even after a yes at login: its first install is the one without
	// plugins.
	agentCLIsStoppable = runtime.GOOS != "windows"
)

// notInstalledAfterYes tells the user that waited for the install after a
// "yes" that nothing was installed. It is indented as the card is.
const notInstalledAfterYes = "  Databricks AI tools were not installed. To install them, run: databricks aitools install"

// AskAtLogin is the root.AfterLogin hook of `databricks auth login`. It asks
// the user of the login, after the login saved the profile, whether to install
// Databricks AI tools for the coding agents on this machine and keep them up
// to date, and installs them after a "yes": the plugin for agents whose CLI
// can install it (when agentCLIsStoppable holds), skill files for the others.
// The install after a "yes" stores the consent; an opt-out stored while the
// question waited stays. "No" stores the opt-out. Any other end leaves the
// consent unknown; the question is never asked again either way. It never
// fails the login and never writes to stdout.
//
// It returns the signal that ended the question or the install after a "yes",
// if one did; the root command then ends the CLI by it, without running the
// auto-updater. After a "yes" the auto-updater does nothing either: the login
// made the install.
//
// profile is the profile that the login saved. A login whose question was
// shown uploads its telemetry with it (see startLoginUpload): `auth login`
// resolves no auth of its own, so its events would otherwise be dropped. A
// login that asked nothing sends nothing it did not send before.
func AskAtLogin(cmd *cobra.Command, profile string) (sig os.Signal) {
	ctx := cmd.Context()
	defer func() {
		if r := recover(); r != nil {
			log.Debugf(ctx, "auto-install: panic at the question: %v", r)
			sig = nil
		}
	}()
	offer, ok := loginOffer(ctx)
	if !ok {
		return nil
	}
	a := askConsent(ctx, displayNames(offer.NewAgents()), profile)
	if a.Signal != nil {
		return a.Signal
	}
	if a.Answer != consent.Given {
		return nil
	}
	return installAfterYes(ctx, offer)
}

// loginOffer returns the first install that the question of AskAtLogin
// offers, and whether the question applies: the user can see and answer it
// (stdin, stdout and stderr are terminals), no coding agent runs the CLI, the
// environment allows installing automatically (see
// installer.Environment.Ineligible) and is neither CI nor opted out, the user
// never answered and was never asked, a first install would give tools to at
// least one coding agent, and both gateOn and the holdout (see
// installer.InHoldout) allow asking for this version and machine. If gateOn
// fails, it asks nothing and records nothing.
func loginOffer(ctx context.Context) (installer.GlobalPlan, bool) {
	// Most logins stop here, before anything is read. The agent features
	// switch turns the question off like any other nudge.
	// A login with stdout redirected or piped is not watched at a terminal:
	// nothing is asked, so nothing is recorded either.
	if skills.AgentFeaturesDisabled(ctx) || !cmdio.IsPagerSupported(ctx) || useragent.AgentProvider() != "" {
		return installer.GlobalPlan{}, false
	}
	// A run that does not notice agents (DATABRICKS_NOT_AN_AGENT) installs
	// nothing (see installer.AutoUpdater), so an eval baseline keeps its
	// machine as it is.
	if agent.NotAnAgent(ctx) {
		return installer.GlobalPlan{}, false
	}
	env := installer.ReadEnvironment(ctx, rootInUserHome)
	if env.Ineligible() != "" || env.CI || env.OptedOut {
		return installer.GlobalPlan{}, false
	}
	state, err := consent.Load(ctx)
	if err != nil {
		log.Debugf(ctx, "auto-install: not asking: %v", err)
		return installer.GlobalPlan{}, false
	}
	if state.Consent() != consent.Unknown || state.ConsentAsked {
		return installer.GlobalPlan{}, false
	}
	// The install after a yes is the one with the plugins, where an agent CLI
	// can be stopped (see agentCLIsStoppable). It installs what the question
	// offered.
	offer, err := installer.PlanGlobal(quietContext(ctx), installDeps(), state, agentCLIsStoppable)
	if err != nil {
		log.Debugf(ctx, "auto-install: not asking: %v", err)
		return installer.GlobalPlan{}, false
	}
	if len(offer.NewAgents()) == 0 {
		log.Debugf(ctx, "auto-install: not asking: a first install would give no coding agent the tools")
		return installer.GlobalPlan{}, false
	}
	// A machine in the holdout never auto-installs, so it is not asked. A
	// stored ID decides the holdout without the gate lookup.
	if state.ID != "" && installer.InHoldout(state.ID) {
		log.Debugf(ctx, "auto-install: not asking: the machine is in the holdout")
		return installer.GlobalPlan{}, false
	}
	gateCtx, cancel := context.WithTimeout(ctx, gateTimeout)
	on, err := gateOn(gateCtx, env.Version)
	cancel()
	if err != nil {
		log.Debugf(ctx, "auto-install: not asking: could not resolve the gate: %v", err)
		return installer.GlobalPlan{}, false
	}
	if !on {
		log.Debugf(ctx, "auto-install: not asking: gate_off")
		return installer.GlobalPlan{}, false
	}
	if state.ID == "" {
		// The holdout is the bucket of the machine's ID. It is stored, so that
		// every later login and run use the same bucket.
		id, err := consent.EnsureID(ctx, newID())
		if err != nil {
			log.Debugf(ctx, "auto-install: not asking: could not save the state: %v", err)
			return installer.GlobalPlan{}, false
		}
		if installer.InHoldout(id) {
			log.Debugf(ctx, "auto-install: not asking: the machine is in the holdout")
			return installer.GlobalPlan{}, false
		}
	}
	return offer, true
}

// installAfterYes makes the first install that the question offered, for the
// user who just said yes, as `databricks aitools install --scope=global` does:
// with the plugins and without a time limit, except on Windows (see
// agentCLIsStoppable). A progress line shows while it runs, then one line per
// agent on what it got (see reportAfterYes); an install that installs nothing
// says so. It is no run of auto-install: it counts no attempt, settles no
// version and reports no auto-install event, and a later run finishes it when
// it did not finish.
//
// Ctrl+C, a request to terminate or the terminal closing stops the install,
// and the returned signal ends the CLI once the root command uploaded the
// telemetry.
func installAfterYes(ctx context.Context, offer installer.GlobalPlan) os.Signal {
	// The auto-updater does nothing after the install after a yes, also when
	// it installs nothing: the login made the install. The install records
	// itself too (see installer.Installer.Run), but only once it has the lock
	// of auto-install.
	installer.RecordGlobalInstall(ctx)
	// One lookup of the latest release serves the install.
	ctx = skills.WithLatestReleaseMemo(ctx)
	// Sets what follows the answer apart from the question.
	cmdio.LogString(ctx, "")
	sigCtx, stop := notifyInterrupt(ctx, process.InterruptSignals()...)
	// Stops catching signals even after a panic; stopping again does nothing.
	defer stop()
	installed := installForLogin(sigCtx, ctx, offer)
	sig := stop()
	// The user waits for the answer to take effect, so an install that
	// installs nothing says so, whatever stopped it, unless a signal did.
	if sig == nil && !installed {
		cmdio.LogString(ctx, notInstalledAfterYes)
	}
	return sig
}

// installForLogin makes the first install of offer while holding the
// auto-install lock; when another CLI process holds it, nothing is installed.
// The install records itself in progress while it runs (see
// installer.GlobalPlan.FirstInstaller). It reports whether an agent got its
// tools. sigCtx is canceled by Ctrl+C; the spinner and the per-agent table
// print on ctx.
func installForLogin(sigCtx, ctx context.Context, offer installer.GlobalPlan) bool {
	unlock, ok := consent.TryLock(ctx)
	if !ok {
		// The "yes" is the consent also when nothing is installed.
		installer.StoreConsent(ctx, installer.CallerAuthLogin)
		log.Debugf(ctx, "auto-install: not installed: another CLI process is running auto-install")
		return false
	}
	defer unlock()
	run := offer.FirstInstaller(installer.CallerAuthLogin, installDeps())
	sp := cmdio.NewSpinner(ctx)
	defer sp.Close()
	// The spinner hides the cursor until it is closed. A signal that arrives
	// while an agent CLI runs is raised again once the CLI stops (see
	// process.BackgroundInGroup), which ends this process before the install
	// returns, so the spinner is closed as soon as the signal arrives. Close
	// may be called more than once.
	stopClose := context.AfterFunc(sigCtx, sp.Close)
	defer stopClose()
	sp.Update("Installing Databricks AI tools for " + joinWithAnd(displayNames(offer.NewAgents())) + "...")
	res, err := run.Run(quietContext(sigCtx))
	sp.Close()
	stopClose()
	// Ctrl+C stopped the install, or it installed nothing, also when it could
	// not record itself in progress.
	if sigCtx.Err() != nil || len(res.Outcomes) == 0 {
		log.Debugf(ctx, "auto-install: not installed: %v", err)
		return false
	}
	// A failure that is no agent's own, such as the plugins not being
	// recorded, leaves the install unfinished even when every agent got its
	// tools.
	return reportAfterYes(ctx, offer, res.Outcomes, installer.TopLevelFailure(err) == nil)
}

// reportAfterYes prints what each agent the install after a yes at login was
// for got, in the order the question named them, and then the next step.
// outcomes are those of that install; finished is unset when it failed with
// an error that is no agent's own, after which the next step is to finish the
// install even when every agent got its tools. Why an agent got nothing goes
// to the debug log: the reasons can span lines of an agent CLI's output, and
// the `databricks aitools install` of the next step shows them. It reports
// whether some agent got its tools; when none did, the caller says so.
func reportAfterYes(ctx context.Context, offer installer.GlobalPlan, outcomes []installer.AgentOutcome, finished bool) bool {
	// The install state has the plugin version and the skills installed.
	state, err := installer.LoadState(offer.Dir)
	if err != nil {
		// Without the install state the install cannot be updated or
		// removed, so it is not finished.
		log.Debugf(ctx, "auto-install: could not read the install state: %v", err)
		finished = false
	}
	type row struct {
		name, detail string
		ok           bool
	}
	var rows []row
	width := 0
	installed, failed := false, false
	for _, it := range offer.Plan {
		// The agents that the question named (see installer.GlobalPlan.NewAgents).
		if it.Delivery != installer.DeliverySkills && (it.Delivery != installer.DeliveryPlugin || it.CliMissing) {
			continue
		}
		r := row{name: it.Agent.DisplayName, detail: "not installed"}
		for _, o := range outcomes {
			if o.Agent != it.Agent || o.Delivery != it.Delivery {
				continue
			}
			r.ok = o.Status == installer.OutcomeInstalled
			if r.ok {
				r.detail = installedDetail(state, it)
			} else {
				log.Debugf(ctx, "auto-install: %s: %s: %s", it.Agent.Name, o.Status, o.Message)
			}
		}
		installed = installed || r.ok
		failed = failed || !r.ok
		width = max(width, len(r.name))
		rows = append(rows, r)
	}
	for _, r := range rows {
		mark := cmdio.Green(ctx, "✓")
		if !r.ok {
			mark = cmdio.Red(ctx, "✗")
		}
		cmdio.LogString(ctx, fmt.Sprintf("  %s %-*s  %s", mark, width, r.name, r.detail))
	}
	switch {
	case installed && (failed || !finished):
		cmdio.LogString(ctx, "  To finish the install, run: databricks aitools install")
	case installed:
		cmdio.LogString(ctx, "  Remove anytime: databricks aitools uninstall")
	}
	return installed
}

// installedDetail says what it installed for an agent: the plugin and its
// version, or the number of skills. state is the install state after the
// install, nil when there is none.
func installedDetail(state *installer.InstallState, it installer.AgentPlanItem) string {
	if it.Delivery == installer.DeliveryPlugin {
		version := ""
		if state != nil {
			version = state.Plugins[it.Agent.Name].Version
		}
		return "databricks plugin " + installer.VersionToken(version)
	}
	n := 0
	if state != nil {
		n = len(state.Skills)
	}
	return fmt.Sprintf("%d %s", n, plural(n, "skill"))
}

// displayNames returns the display names of list.
func displayNames(list []*agents.Agent) []string {
	names := make([]string, 0, len(list))
	for _, a := range list {
		names = append(names, a.DisplayName)
	}
	return names
}

// quietContext discards what the installer prints and logs its warnings at
// debug level, so the question and the install after a "yes" show only their
// own lines.
func quietContext(ctx context.Context) context.Context {
	ctx = cmdio.InContext(ctx, cmdio.NewIO(ctx, flags.OutputText, nil, io.Discard, io.Discard, "", ""))
	return log.NewContext(ctx, slog.New(handler.DebugOnlyHandler{Handler: log.GetLogger(ctx).Handler()}))
}
