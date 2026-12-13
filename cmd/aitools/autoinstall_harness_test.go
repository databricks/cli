package aitools

import (
	"context"
	"os"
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

// Test-only seams of the auto-updater that the cmd/aitools end-to-end tests
// build. Production wires autoupdater.New(aitools.NewOnboarding(),
// autoupdater.Options{}) in main.go; the seams of the question and of the
// install after a "yes" are in login.go.
var (
	installTimeout     = 60 * time.Second
	installNoticeDelay = 2 * time.Second
	now                = time.Now
)

func testAutoUpdater() *autoupdater.Updater {
	return autoupdater.New(NewOnboarding(), autoupdater.Options{
		Now:                now,
		GateOn:             gateOn,
		RootInUserHome:     rootInUserHome,
		NewID:              newID,
		GateTimeout:        gateTimeout,
		InstallTimeout:     installTimeout,
		InstallNoticeDelay: installNoticeDelay,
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

// askAtLogin runs the question of AskAtLogin without the install after a
// "yes".
func askAtLogin(ctx context.Context, profile string) loginAnswer {
	tools, ok := loginOffer(ctx)
	if !ok {
		return loginAnswer{}
	}
	return askConsent(ctx, tools.newAgents(), profile)
}

func AutoInstallsFor(cmd *cobra.Command, agentName string) bool {
	return testAutoUpdater().InstallsFor(cmd.Context(), skipsAutoInstall(cmd), agentName)
}

func autoUpdateAfterCommand(ctx context.Context, cmd *cobra.Command) os.Signal {
	if skipsAutoInstall(cmd) {
		return nil
	}
	sigCtx, stop := notifyInterrupt(ctx, process.InterruptSignals()...)
	_ = testAutoUpdater().Run(sigCtx)
	return stop()
}

func installStateDigest(s *installer.InstallState) (string, error) {
	return installer.InstallStateDigest(s)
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
	g, err := planGlobalTools(ctx, prior, plugins)
	if err != nil {
		return toolsPlan{}, err
	}
	tools := toolsPlan{globalDir: g.globalDir, existing: g.existing, skip: g.skip, skipWhy: g.skipWhy}
	if g.run != nil {
		tools.plan = g.run.plan
		tools.pluginAgents = g.run.pluginAgents
	}
	return tools, nil
}
