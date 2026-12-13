package aitools

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"runtime"
	"time"

	"github.com/databricks/cli/libs/agent"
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
	tools, ok := loginOffer(ctx)
	if !ok {
		return nil
	}
	a := askConsent(ctx, tools.newAgents(), profile)
	if a.Signal != nil {
		return a.Signal
	}
	if !a.Stored || a.Answer != consent.Given {
		return nil
	}
	return installAfterYes(ctx)
}

// loginOffer returns the first install the question offers, and whether the
// question applies: in a terminal, to a user who never answered, on a machine
// where a first install would give a new agent its tools, with the remote gate
// on and the machine out of the holdout.
func loginOffer(ctx context.Context) (globalTools, bool) {
	if skills.AgentFeaturesDisabled(ctx) || !cmdio.IsPagerSupported(ctx) || useragent.AgentProvider() != "" {
		return globalTools{}, false
	}
	if agent.NotAnAgent(ctx) {
		return globalTools{}, false
	}
	env := installer.ReadEnvironment(ctx, rootInUserHome)
	if env.Ineligible() != "" || env.CI || env.OptedOut {
		return globalTools{}, false
	}
	state, err := consent.Load(ctx)
	if err != nil {
		log.Debugf(ctx, "auto-install: not asking: %v", err)
		return globalTools{}, false
	}
	if state.Consent() != consent.Unknown || state.ConsentAsked {
		return globalTools{}, false
	}
	tools, err := planGlobalTools(quietContext(ctx), state, true)
	if err != nil {
		log.Debugf(ctx, "auto-install: not asking: %v", err)
		return globalTools{}, false
	}
	if len(tools.newAgents()) == 0 {
		log.Debugf(ctx, "auto-install: not asking: a first install would give no coding agent the tools")
		return globalTools{}, false
	}
	if state.ID != "" && installer.InHoldout(state.ID) {
		log.Debugf(ctx, "auto-install: not asking: the machine is in the holdout")
		return globalTools{}, false
	}
	gateCtx, cancel := context.WithTimeout(ctx, gateTimeout)
	on, err := gateOn(gateCtx, env.Version)
	cancel()
	if err != nil {
		log.Debugf(ctx, "auto-install: not asking: could not resolve the gate: %v", err)
		return globalTools{}, false
	}
	if !on {
		log.Debugf(ctx, "auto-install: not asking: gate_off")
		return globalTools{}, false
	}
	if state.ID == "" {
		id, err := consent.EnsureID(ctx, newID())
		if err != nil {
			log.Debugf(ctx, "auto-install: not asking: could not save the state: %v", err)
			return globalTools{}, false
		}
		if installer.InHoldout(id) {
			log.Debugf(ctx, "auto-install: not asking: the machine is in the holdout")
			return globalTools{}, false
		}
	}
	return tools, true
}

// installAfterYes installs Databricks AI tools for the user who just said
// yes, behind a spinner, and prints what each agent got. Ctrl+C stops it; the
// returned signal ends the CLI once root uploaded the telemetry.
func installAfterYes(ctx context.Context) os.Signal {
	cmdio.LogString(ctx, "")
	sigCtx, stop := notifyInterrupt(ctx, process.InterruptSignals()...)
	installed := installForLogin(sigCtx, ctx)
	sig := stop()
	if sig == nil && !installed {
		cmdio.LogString(ctx, notInstalledAfterYes)
	}
	return sig
}

// installForLogin makes the first install of the global tools under the run
// lock and reports whether an agent got its tools. It records the install as
// in progress until every planned agent got its tools, so the auto-updater
// finishes an install that stopped partway. sigCtx is canceled by Ctrl+C; the
// spinner and the per-agent table print on ctx.
func installForLogin(sigCtx, ctx context.Context) bool {
	unlock, ok := consent.TryLock(sigCtx)
	if !ok {
		log.Debugf(ctx, "auto-install: not installed: another CLI process is installing")
		return false
	}
	defer unlock()
	prior, err := consent.Load(sigCtx)
	if err != nil {
		log.Debugf(ctx, "auto-install: not installed: %v", err)
		return false
	}
	if prior.Consent() == consent.OptedOut {
		log.Debugf(ctx, "auto-install: not installed: the user opted out while the question waited")
		return false
	}
	qctx := quietContext(sigCtx)
	tools, err := planGlobalTools(qctx, prior, true)
	if err != nil {
		log.Debugf(ctx, "auto-install: not installed: %v", err)
		return false
	}
	if !tools.fresh() {
		log.Debugf(ctx, "auto-install: nothing to install: %s", tools.skipWhy)
		return false
	}
	if err := installer.MarkInstalling(sigCtx, tools.run.PluginAgents()); err != nil {
		log.Debugf(ctx, "auto-install: not installed: could not save the state: %v", err)
		return false
	}

	sp := cmdio.NewSpinner(ctx)
	stopClose := context.AfterFunc(sigCtx, sp.Close)
	sp.Update("Installing Databricks AI tools for " + joinWithAnd(tools.newAgents()) + "...")
	saveDigest := func() { installer.SaveInstallStateDigest(sigCtx, tools.globalDir) }
	_, unfinished, err := tools.run.Install(qctx, saveDigest)
	sp.Close()
	stopClose()
	if sigCtx.Err() != nil && err == nil {
		err = installer.WithErrorCategory(errInterrupted, protos.AitoolsErrorCategoryCommandInterrupted)
	}

	_, refused := errors.AsType[*installer.RefusedError](err)
	switch {
	case refused && !prior.Installing && !installer.InstallStateSaved(tools.globalDir):
		// Refused before it saved anything: nothing is left to finish.
		clearInstalling(ctx, sigCtx)
	case err != nil || unfinished:
		saveDigest()
	default:
		clearInstalling(ctx, sigCtx)
	}
	if sigCtx.Err() != nil {
		return false
	}
	_, anyInstalled := tools.run.ReportAfterYes(ctx, err)
	return anyInstalled
}

func clearInstalling(ctx, sigCtx context.Context) {
	if err := installer.ClearInstalling(context.WithoutCancel(sigCtx)); err != nil {
		log.Debugf(ctx, "auto-install: could not save the state: %v", err)
	}
}

// globalTools is what a first install of the global tools would do.
type globalTools struct {
	globalDir string
	// existing is the installation a first install leaves alone.
	existing *installer.InstallState
	// run is the planned first install; nil when there is nothing to install.
	run     *firstInstallRun
	skip    protos.AitoolsAutoInstallOutcome
	skipWhy string
}

func (t globalTools) fresh() bool {
	return t.skip == "" && t.existing == nil && t.run != nil
}

// newAgents names the agents a fresh first install gives their tools.
func (t globalTools) newAgents() []string {
	if !t.fresh() {
		return nil
	}
	var names []string
	for _, a := range t.run.Agents() {
		names = append(names, a.DisplayName)
	}
	return names
}

// planGlobalTools plans a first install of the global tools, with plugins
// where the agent CLI can be stopped when plugins is set.
func planGlobalTools(ctx context.Context, prior consent.State, plugins bool) (globalTools, error) {
	global, err := installer.FindGlobalTools(ctx, prior)
	if err != nil {
		return globalTools{}, err
	}
	if global.Installed != nil {
		return globalTools{globalDir: global.Dir, existing: global.Installed}, nil
	}
	if global.Untracked {
		return globalTools{skip: protos.AitoolsAutoInstallOutcomeKept, skipWhy: "skills without install state are on disk"}, nil
	}
	plan, err := onboarding{}.PlanFirstInstall(ctx, global.Dir, prior, global.Unfinished, plugins && agentCLIsStoppable)
	if err != nil {
		return globalTools{}, err
	}
	if plan.Run == nil {
		return globalTools{skip: plan.Skip, skipWhy: plan.SkipWhy}, nil
	}
	return globalTools{globalDir: global.Dir, run: plan.Run.(*firstInstallRun)}, nil
}

// quietContext discards what the installer prints and logs its warnings at
// debug level, so the install after a "yes" shows only its spinner and table.
func quietContext(ctx context.Context) context.Context {
	ctx = cmdio.InContext(ctx, cmdio.NewIO(ctx, flags.OutputText, nil, io.Discard, io.Discard, "", ""))
	return log.NewContext(ctx, slog.New(handler.DebugOnlyHandler{Handler: log.GetLogger(ctx).Handler()}))
}
