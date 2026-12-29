package aitools

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/databricks/cli/libs/aitools/installer"
	"github.com/databricks/cli/libs/aitools/installer/consent"
	"github.com/databricks/cli/libs/telemetry/protos"
	"github.com/spf13/cobra"
)

// Test-only seams of the auto-updater that the cmd/aitools end-to-end tests
// build. Production runs the zero installer.AutoUpdater in main.go; the seams
// of the question and of the install after a "yes" are in login.go and
// autoinstall_ask.go.
var (
	installTimeout     = 60 * time.Second
	installNoticeDelay = 2 * time.Second
	now                = time.Now
)

func testAutoUpdater() installer.AutoUpdater {
	return installer.AutoUpdater{
		Now:                now,
		GateOn:             gateOn,
		RootInUserHome:     rootInUserHome,
		NewID:              newID,
		NotifyInterrupt:    notifyInterrupt,
		GateTimeout:        gateTimeout,
		InstallTimeout:     installTimeout,
		InstallNoticeDelay: installNoticeDelay,
		Deps:               installDeps(),
	}
}

func skipsAutoInstall(c *cobra.Command) bool {
	return IsAutoUpdateExempt(c)
}

// askAtLogin runs the question of AskAtLogin without the install after a
// "yes".
func askAtLogin(ctx context.Context, profile string) loginAnswer {
	offer, ok := loginOffer(ctx)
	if !ok {
		return loginAnswer{}
	}
	return askConsent(ctx, displayNames(offer.NewAgents()), profile)
}

// autoUpdateAfterCommand is the root.AfterCommand hook of main.go, with the
// seams of the tests.
func autoUpdateAfterCommand(ctx context.Context, cmd *cobra.Command) os.Signal {
	if skipsAutoInstall(cmd) {
		return nil
	}
	return testAutoUpdater().Run(ctx)
}

// toolsPlan is installer.PlanGlobal as the tests read it.
type toolsPlan struct {
	globalDir string
	existing  *installer.InstallState
	plan      []installer.AgentPlanItem
	// pluginAgents are the agents that the first install records as left to
	// their plugin.
	pluginAgents []string
	skip         protos.AitoolsAutoInstallOutcome
	skipWhy      string
	global       installer.GlobalPlan
}

func (t toolsPlan) fresh() bool {
	return t.skip == "" && t.existing == nil && len(t.plan) > 0
}

func (t toolsPlan) newAgents() []string {
	if !t.fresh() {
		return nil
	}
	return displayNames(installer.GlobalPlan{Plan: t.plan}.NewAgents())
}

type installResult struct {
	outcome    protos.AitoolsAutoInstallOutcome
	agents     []string
	unfinished bool
}

// install makes the first install of t as the login does after a "yes".
func (t toolsPlan) install(ctx context.Context) (installResult, error) {
	if t.skip != "" {
		return installResult{outcome: t.skip}, nil
	}
	run := t.global.FirstInstaller(installer.CallerAuthLogin, installDeps())
	res, err := run.Run(ctx)
	var names []string
	for _, o := range res.Outcomes {
		if o.Status == installer.OutcomeInstalled {
			names = append(names, o.Agent.DisplayName)
		}
	}
	if _, refused := errors.AsType[*installer.RefusedError](err); refused && len(names) > 0 {
		err = nil
	}
	return installResult{outcome: protos.AitoolsAutoInstallOutcomeInstalled, agents: names, unfinished: res.Unfinished}, err
}

func planTools(ctx context.Context, prior consent.State, plugins bool) (toolsPlan, error) {
	g, err := installer.PlanGlobal(ctx, installDeps(), prior, plugins && agentCLIsStoppable)
	if err != nil {
		return toolsPlan{}, err
	}
	return toolsPlan{globalDir: g.Dir, existing: g.Installed, plan: g.Plan, pluginAgents: g.PluginAgents, skip: g.Skip, skipWhy: g.SkipWhy, global: g}, nil
}
