package aitools

import (
	"context"
	"os"
	"runtime"
	"time"

	"github.com/databricks/cli/libs/aitools/agents"
	"github.com/databricks/cli/libs/aitools/installer"
	"github.com/databricks/cli/libs/aitools/installer/autoupdater"
	"github.com/databricks/cli/libs/aitools/installer/consent"
	"github.com/databricks/cli/libs/process"
	"github.com/databricks/cli/libs/telemetry/protos"
	"github.com/databricks/cli/libs/versioncheck"
	"github.com/spf13/cobra"
)

const notInstalledAfterYes = "  Databricks AI tools were not installed. To install them, run: databricks aitools install"

// Test-only seams shared by the cmd/aitools end-to-end auto-update tests.
// Production wires autoupdater.New(aitools.NewOnboarding(), autoupdater.Options{})
// directly in main.go with no package globals.
var (
	gateTimeout        = time.Second
	installTimeout     = 60 * time.Second
	installNoticeDelay = 2 * time.Second
	gateOn             = autoupdater.GateOn
	now                = time.Now
	rootInUserHome     = autoupdater.RootInUserHome
	newID              = autoupdater.NewID
	agentCLIsStoppable = runtime.GOOS != "windows"
)

func testAutoUpdater() *autoupdater.Updater {
	stoppable := agentCLIsStoppable
	return autoupdater.New(NewOnboarding(), autoupdater.Options{
		Now:                now,
		GateOn:             gateOn,
		RootInUserHome:     rootInUserHome,
		NewID:              newID,
		GateTimeout:        gateTimeout,
		InstallTimeout:     installTimeout,
		InstallNoticeDelay: installNoticeDelay,
		AgentCLIsStoppable: &stoppable,
		UpdateSkills:       updateSkillsFn,
		PluginProbe: installer.PluginProbe{
			PluginInstalled:     pluginAlreadyInstalledFn,
			HasManagedRawSkills: hasManagedRawSkillsForAgentFn,
		},
	})
}

func skipsAutoInstall(c *cobra.Command) bool {
	if versioncheck.IsExemptCommand(c) || agents.IsCredentialHelperCommand(c) {
		return true
	}
	for cur := c; cur != nil; cur = cur.Parent() {
		if cur.Name() == "aitools" {
			return true
		}
	}
	return false
}

func AskAtLogin(cmd *cobra.Command, profile string) {
	if ctx, a := testAutoUpdater().AskAtLogin(cmd.Context(), skipsAutoInstall(cmd), profile); a.Asked {
		cmd.SetContext(ctx)
	}
}

func askAtLogin(ctx context.Context, skippedCommand bool, profile string) autoupdater.LoginAnswer {
	_, a := testAutoUpdater().AskAtLogin(ctx, skippedCommand, profile)
	return a
}

func AutoInstallsFor(cmd *cobra.Command, agentName string) bool {
	return testAutoUpdater().InstallsFor(cmd.Context(), skipsAutoInstall(cmd), agentName)
}

func autoUpdateAfterCommand(ctx context.Context, cmd *cobra.Command) os.Signal {
	if skipsAutoInstall(cmd) {
		return nil
	}
	if sig := autoupdater.LoginInterrupt(ctx); sig != nil {
		return sig
	}
	sigCtx, stop := notifyInterrupt(ctx, process.InterruptSignals()...)
	_ = testAutoUpdater().Run(sigCtx)
	return stop()
}

func installStateDigest(s *installer.InstallState) (string, error) {
	return autoupdater.InstallStateDigest(s)
}

type toolsPlan struct {
	globalDir    string
	existing     *installer.InstallState
	plan         []agentPlanItem
	pluginAgents []string
	skip         protos.AitoolsAutoInstallOutcome
	skipWhy      string
}

func (t toolsPlan) fresh() bool {
	return t.skip == "" && t.existing == nil && len(t.plan) > 0
}

func (t toolsPlan) newAgents() []string {
	if !t.fresh() {
		return nil
	}
	f := &firstInstallRun{plan: t.plan}
	var names []string
	for _, a := range f.Agents() {
		names = append(names, a.DisplayName)
	}
	return names
}

type installResult struct {
	outcome    protos.AitoolsAutoInstallOutcome
	agents     []string
	unfinished bool
}

func (t toolsPlan) install(ctx context.Context) (installResult, error) {
	if t.skip != "" {
		return installResult{outcome: t.skip}, nil
	}
	f := &firstInstallRun{
		globalDir:    t.globalDir,
		plan:         t.plan,
		pluginAgents: t.pluginAgents,
	}
	names, unfinished, err := f.Install(ctx, func() {})
	return installResult{
		outcome:    protos.AitoolsAutoInstallOutcomeInstalled,
		agents:     names,
		unfinished: unfinished,
	}, err
}

func planTools(ctx context.Context, prior consent.State, plugins bool) (toolsPlan, error) {
	globalDir, err := installer.GlobalSkillsDir(ctx)
	if err != nil {
		return toolsPlan{}, err
	}
	existing, err := installer.LoadState(globalDir)
	if err != nil {
		return toolsPlan{}, err
	}
	unfinished := prior.Installing
	if unfinished && existing != nil {
		digest, err := autoupdater.InstallStateDigest(existing)
		if err != nil {
			return toolsPlan{}, err
		}
		unfinished = digest == prior.InstallStateDigest
	}
	if !agentCLIsStoppable {
		plugins = false
	}
	if existing != nil && !unfinished {
		return toolsPlan{globalDir: globalDir, existing: existing}, nil
	}
	if !unfinished && installer.HasUntrackedSkills(ctx, installer.ScopeGlobal) {
		return toolsPlan{skip: protos.AitoolsAutoInstallOutcomeKept, skipWhy: "skills without install state are on disk"}, nil
	}
	planned, err := NewOnboarding().PlanFirstInstall(ctx, globalDir, prior, unfinished, plugins)
	if err != nil {
		return toolsPlan{}, err
	}
	if planned.Run == nil {
		return toolsPlan{skip: planned.Skip, skipWhy: planned.SkipWhy}, nil
	}
	run := planned.Run.(*firstInstallRun)
	return toolsPlan{
		globalDir:    globalDir,
		plan:         run.plan,
		pluginAgents: run.pluginAgents,
	}, nil
}
