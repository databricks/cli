package aitools

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"maps"
	"os"
	"time"

	"github.com/databricks/cli/libs/aitools/agents"
	"github.com/databricks/cli/libs/aitools/installer"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/log/handler"
	"github.com/databricks/cli/libs/process"
	"github.com/databricks/cli/libs/skills"
	"github.com/databricks/cli/libs/telemetry/protos"
)

// installTimeout bounds the install or update that follows a command the user
// ran for something else, which runs no agent CLI (see
// updateTools). One that runs out of time counts as a failed attempt and is
// retried on a later run, which skips the skills this one recorded. It is the
// same for every caller (a terminal, a script, a coding agent's tool call), so
// that a slow link gets the tools where nobody watches, and it bounds how long
// a stalled source holds a finished command open. The install after a yes at
// login has no such bound: the user asked for it and watches it. A later run
// that finishes that install has the bound. Tests shorten it.
var installTimeout = 60 * time.Second

// installNoticeDelay is how long the install or update after a command runs
// before it says so on stderr: a fast one stays as quiet as the command. Tests
// shorten it.
var installNoticeDelay = 2 * time.Second

// installResult is what one auto-install attempt did.
type installResult struct {
	// outcome is the reported outcome of an attempt that did not fail.
	outcome protos.AitoolsAutoInstallOutcome
	// updated is set when an existing installation was updated.
	updated bool
	// agents names the agents that got new or updated tools.
	agents []string
	// outcomes is what each agent of a first install got.
	outcomes []agentOutcome
	// unfinished is set when a first install was refused the skills after
	// it left something behind: an agent did not get its tools.
	unfinished bool
}

// installAfterLogin carries out tools after a yes at login: an agent CLI runs,
// which takes longer than installTimeout, so the install has no time limit.
// The user watches it, so a progress line shows from the start; what each
// agent got is reported after it (see reportAfterYes). Only this run plans
// plugins (see planTools).
//
// Ctrl+C, a request to terminate or the terminal closing stops the install.
// The attempt is counted, so a later run retries it, and the signal is
// returned for the CLI to end by.
func installAfterLogin(ctx, qctx context.Context, tools toolsPlan) (installResult, os.Signal, error) {
	sigCtx, stop := notifyInterrupt(qctx, process.InterruptSignals()...)
	sp := cmdio.NewSpinner(ctx)
	// The spinner hides the cursor until it is closed. A signal that arrives
	// while an agent CLI runs is raised again once the CLI stops (see
	// process.BackgroundInGroup), which ends this process before the install
	// returns, so the spinner is closed as soon as the signal arrives. Close
	// may be called more than once.
	context.AfterFunc(sigCtx, sp.Close)
	defer sp.Close()
	sp.Update(tools.installingNotice())
	result, err := tools.install(sigCtx)
	sp.Close()
	sig := stop()
	if sig != nil && err == nil {
		// The install reports a plugin install the signal stopped as that
		// agent's failure, and the agents that got their tools before it as
		// installed. The install did not finish all the same, so the version
		// is not settled.
		err = withCategory(errInterrupted, protos.AitoolsErrorCategoryCommandInterrupted)
	}
	return result, sig, err
}

// installAfterCommand carries out tools for a run that follows a command the
// user ran for something else, within installTimeout. Once it has run for
// installNoticeDelay it says on stderr (through ctx) what it does. qctx is the
// quiet context the install runs in.
//
// Ctrl+C, a request to terminate or the terminal closing stops the install:
// the installer records the skills it finished, and the attempt fails with the
// interrupted category, so a later run retries it after the usual wait, and
// the signal is returned for the CLI to end by (see AutoInstall).
func installAfterCommand(ctx, qctx context.Context, tools toolsPlan) (installResult, os.Signal, error) {
	sigCtx, stop := notifyInterrupt(qctx, process.InterruptSignals()...)
	runCtx, cancel := context.WithTimeout(sigCtx, installTimeout)
	defer cancel()
	stopNotice := noticeAfter(ctx, installNoticeDelay, tools.installingNotice())
	result, err := tools.install(runCtx)
	stopNotice()
	if sig := stop(); sig != nil {
		log.Debugf(ctx, "auto-install: stopped by %v", sig)
		return installResult{}, sig, withCategory(errInterrupted, protos.AitoolsErrorCategoryCommandInterrupted)
	}
	return result, nil, err
}

// noticeAfter prints line on stderr once delay has passed, unless the
// returned function is called first. Once that function returns, the line is
// either printed or never will be.
func noticeAfter(ctx context.Context, delay time.Duration, line string) (stop func()) {
	done := make(chan struct{})
	exited := make(chan struct{})
	go func() {
		defer close(exited)
		t := time.NewTimer(delay)
		defer t.Stop()
		select {
		case <-t.C:
			cmdio.LogString(ctx, line)
		case <-done:
		}
	}()
	return func() {
		close(done)
		<-exited
	}
}

// install carries out the plan.
func (t toolsPlan) install(ctx context.Context) (installResult, error) {
	if t.skip != "" {
		log.Debugf(ctx, "auto-install: nothing to do: %s", t.skipWhy)
		return installResult{outcome: t.skip}, nil
	}
	if t.existing != nil {
		return updateTools(ctx, t.globalDir, t.existing)
	}
	// A skill in an agent's own directory, named after a skill the install
	// gives that agent, that is neither a link to nor a copy of the skill in
	// the global directory was put there by the user or another tool, and the
	// install would move it to a temporary directory. The unfinished-install
	// marker does not make it ours: the user may have added it after the
	// install stopped. A run that finishes an install that did not finish
	// keeps the skills it wrote whose files the user modified since, and
	// gives them as they are to an agent that did not get them.
	//
	// The installer saves the install state after each skill, so the digest of
	// that state is saved after each save too: a run killed partway through
	// leaves install state that a later run still finishes as a first install,
	// instead of updating it. An update of a pinned release would find the
	// release up to date and never install the skills not reached.
	opts := installer.InstallOptions{
		Scope:                installer.ScopeGlobal,
		KeepHandPlacedSkills: true,
		KeepModified:         true,
		AfterSave:            func() { saveInstallStateDigest(ctx, t.globalDir) },
	}
	// On Unix a signal caught while an agent CLI runs ends the CLI before
	// executePlan returns (see process.BackgroundInGroup), so the caller never
	// saves the digest of the install state the skills wrote. It is saved
	// before the first agent CLI runs instead. The CLI then also ends before
	// it reports the install and the auto-install outcome: those events of
	// the attempt are lost. The attempt is counted already (see attempt), and
	// the run that finishes the install reports its own outcome.
	beforePlugins := func() { saveInstallStateDigest(ctx, t.globalDir) }
	// The install is always quiet: after a command the user ran for something
	// else it stays out of that command's output, and after a yes at login
	// reportAfterYes prints one line per agent in place of the installer's
	// output.
	outcomes, err := executePlan(ctx, &installer.GitHubManifestSource{}, t.plan, opts, installInvocation{scope: installer.ScopeGlobal}, true, beforePlugins)
	topErr := topLevelFailure(err)
	logInstallEvent(ctx, t.plan, installOpts{Scope: opts.Scope, Trigger: protos.AitoolsInstallTriggerAutoFirstRun}, classifyInstallError(topErr), outcomes)
	if err != nil && topErr == nil {
		// Reported per agent: take the category from the outcomes, as install does.
		err = withCategory(err, firstFailureCategory(outcomes))
	}
	var names []string
	for _, o := range outcomes {
		if o.status == outcomeInstalled {
			names = append(names, o.agent.DisplayName)
		}
	}
	// executePlan installs the skills before the plugins, and the skills
	// refusal does not stop the plugin installs: it is returned after them.
	// So a refusal still reports the agents that got a plugin, and leaves the
	// install unfinished for the skills agents. Without any such agent the
	// caller reports it as kept.
	if _, refused := errors.AsType[*installer.RefusedError](err); refused && len(names) > 0 {
		log.Debugf(ctx, "auto-install: kept the skills: %v", err)
		return installResult{outcome: protos.AitoolsAutoInstallOutcomeInstalled, agents: names, outcomes: outcomes, unfinished: true}, nil
	}
	return installResult{outcome: protos.AitoolsAutoInstallOutcomeInstalled, agents: names, outcomes: outcomes}, err
}

// updateTools updates the global file-based skills installation directly
// through installer.UpdateSkills. It targets only the global directory
// regardless of cwd, keeps user-modified skills, refuses downgrades, and runs
// no agent CLI (no plugin updates or legacy raw-skill migrations) so the run
// fits installTimeout. The login question says so, and points to
// `databricks aitools update` (see consentCard).
func updateTools(ctx context.Context, globalDir string, before *installer.InstallState) (installResult, error) {
	// Auto-install runs outside an aitools command, so it sets up the lookup
	// memo itself.
	ctx = skills.WithLatestReleaseMemo(ctx)
	if before == nil || len(before.Skills) > 0 {
		installed := agents.DetectInstalled(ctx)
		fileAgents, manifestPlugins := excludePluginAgents(ctx, installer.ScopeGlobal, installed, before)
		// The first install of auto-install gives no skill files to an agent
		// that has the plugin, and records no plugin for it (see planTools),
		// so an update leaves such an agent out too, unless the agent already
		// has skill files of ours.
		fileAgents, keptPlugins, err := excludeUnrecordedPluginAgents(ctx, installer.ScopeGlobal, fileAgents, before)
		if err != nil {
			return installResult{}, err
		}
		if before == nil || len(manifestPlugins)+len(keptPlugins) == 0 || len(fileAgents) > 0 {
			opts := installer.UpdateOptions{
				Scope:        installer.ScopeGlobal,
				KeepModified: true,
				NoDowngrade:  true,
			}
			// A refusal of the raw skills changed nothing: the caller reports
			// it as kept.
			if _, err := updateSkillsFn(ctx, &installer.GitHubManifestSource{}, fileAgents, opts); err != nil {
				return installResult{}, err
			}
		}
	}
	after, err := installer.LoadState(globalDir)
	if err != nil {
		return installResult{}, err
	}
	result := installResult{outcome: protos.AitoolsAutoInstallOutcomeUpToDate, updated: true}
	if after != nil {
		result.agents = changedAgents(ctx, before, after)
	}
	if len(result.agents) > 0 {
		result.outcome = protos.AitoolsAutoInstallOutcomeInstalled
	}
	return result, nil
}

// changedAgents names the agents an update changed: those with skills when a
// skill version changed. An agent with a plugin is not named: auto-install
// updates no plugin (see updateTools). The release is not compared: it
// advances even when every outdated skill was kept.
func changedAgents(ctx context.Context, before, after *installer.InstallState) []string {
	if maps.Equal(before.Skills, after.Skills) {
		return nil
	}
	var names []string
	for _, e := range buildAgentEntries(ctx, map[string]*installer.InstallState{installer.ScopeGlobal: after}) {
		if info, ok := e.Installed[installer.ScopeGlobal]; ok && info.Delivery == deliverySkills.String() {
			names = append(names, e.DisplayName)
		}
	}
	return names
}

// quietContext discards what the installer prints and logs its warnings at
// debug level, so auto-install shows only its notice and its failures appear
// only in the debug log.
func quietContext(ctx context.Context) context.Context {
	ctx = cmdio.InContext(ctx, cmdio.NewIO(ctx, flags.OutputText, nil, io.Discard, io.Discard, "", ""))
	return log.NewContext(ctx, slog.New(handler.DebugOnlyHandler{Handler: log.GetLogger(ctx).Handler()}))
}
