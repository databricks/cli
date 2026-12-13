package aitools

import (
	"context"
	"errors"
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
	"github.com/databricks/cli/libs/telemetry/protos"
	"github.com/databricks/databricks-sdk-go/useragent"
	"github.com/spf13/cobra"
)

// Seams of the question and of the install after a "yes"; tests replace them.
var (
	gateTimeout    = time.Second
	gateOn         = installer.GateOn
	newID          = installer.NewID
	rootInUserHome = installer.RootInUserHome
	// agentCLIsStoppable is whether Ctrl+C can stop an agent CLI that installs
	// a plugin. Where it cannot, the install after a "yes" gives skill files.
	agentCLIsStoppable = runtime.GOOS != "windows"
)

// notInstalledAfterYes tells the user that waited for the install after a
// "yes" that nothing was installed. It is indented as the card is.
const notInstalledAfterYes = "  Databricks AI tools were not installed. To install them, run: databricks aitools install"

// AskAtLogin is the root.AfterLogin hook of `databricks auth login`. Where the
// question applies, it asks the user once per machine whether to install
// Databricks AI tools and keep them up to date, and installs them after a
// "yes": the plugin for agents whose CLI can install it, skill files for the
// others. A login that showed the question uploads its telemetry with profile,
// the profile it saved. It returns the signal that stopped the question or the
// install. It never fails the command and never writes to stdout.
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

// loginOffer returns the first install the question offers, and whether the
// question applies: in a terminal, to a user who never answered, on a machine
// where a first install would give a new agent its tools, with the remote gate
// on and the machine out of the holdout.
func loginOffer(ctx context.Context) (installer.GlobalPlan, bool) {
	if skills.AgentFeaturesDisabled(ctx) || !cmdio.IsPagerSupported(ctx) || useragent.AgentProvider() != "" {
		return installer.GlobalPlan{}, false
	}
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
	offer, err := installer.PlanGlobal(quietContext(ctx), installDeps(), state, agentCLIsStoppable)
	if err != nil {
		log.Debugf(ctx, "auto-install: not asking: %v", err)
		return installer.GlobalPlan{}, false
	}
	if len(offer.NewAgents()) == 0 {
		log.Debugf(ctx, "auto-install: not asking: a first install would give no coding agent the tools")
		return installer.GlobalPlan{}, false
	}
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

// installAfterYes makes the first install that the question offered, for
// the user who just said yes, behind a spinner, and prints what each agent
// got. Ctrl+C stops it; the returned signal ends the CLI once root uploaded
// the telemetry.
func installAfterYes(ctx context.Context, offer installer.GlobalPlan) os.Signal {
	cmdio.LogString(ctx, "")
	sigCtx, stop := notifyInterrupt(ctx, process.InterruptSignals()...)
	installed := installForLogin(sigCtx, ctx, offer)
	sig := stop()
	if sig == nil && !installed {
		cmdio.LogString(ctx, notInstalledAfterYes)
	}
	return sig
}

// installForLogin makes the first install of offer and reports whether an
// agent got its tools. sigCtx is canceled by Ctrl+C; the spinner and the
// per-agent table print on ctx.
func installForLogin(sigCtx, ctx context.Context, offer installer.GlobalPlan) bool {
	run := offer.FirstInstaller(installDeps())
	run.Occasion = protos.AitoolsConsentOccasionAuthLoginQuestion
	sp := cmdio.NewSpinner(ctx)
	stopClose := context.AfterFunc(sigCtx, sp.Close)
	sp.Update("Installing Databricks AI tools for " + joinWithAnd(displayNames(offer.NewAgents())) + "...")
	res, err := run.Run(quietContext(sigCtx))
	sp.Close()
	stopClose()
	if sigCtx.Err() != nil {
		return false
	}
	if errors.Is(err, installer.ErrRunLocked) {
		log.Debugf(ctx, "auto-install: not installed: %v", err)
		return false
	}
	if len(res.Outcomes) == 0 {
		log.Debugf(ctx, "auto-install: not installed: %v", err)
		return false
	}
	return reportAfterYes(ctx, offer, res.Outcomes, installer.TopLevelFailure(err) == nil)
}

// reportAfterYes prints what each agent of offer got, and the step that
// finishes the install when it did not finish. It reports whether an agent
// got its tools.
func reportAfterYes(ctx context.Context, offer installer.GlobalPlan, outcomes []installer.AgentOutcome, finished bool) bool {
	state, err := installer.LoadState(offer.Dir)
	if err != nil {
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

// installedDetail is what the table says an agent got: its plugin version, or
// the number of skills.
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
// debug level, so the install after a "yes" shows only its spinner and table.
func quietContext(ctx context.Context) context.Context {
	ctx = cmdio.InContext(ctx, cmdio.NewIO(ctx, flags.OutputText, nil, io.Discard, io.Discard, "", ""))
	return log.NewContext(ctx, slog.New(handler.DebugOnlyHandler{Handler: log.GetLogger(ctx).Handler()}))
}
