package aitools

import (
	"context"
	"errors"
	"os"
	"slices"
	"time"

	"github.com/databricks/cli/libs/aitools/agents"
	"github.com/databricks/cli/libs/aitools/installer"
	"github.com/databricks/cli/libs/aitools/installer/consent"
	"github.com/databricks/cli/libs/process"
	"github.com/databricks/cli/libs/telemetry/protos"
	"github.com/databricks/cli/libs/versioncheck"
	"github.com/spf13/cobra"
)

// Test-only seams of the auto-updater that the cmd/aitools end-to-end tests
// build. Production wires installer.NewAutoUpdater(installer.AutoUpdaterOptions{})
// in main.go; the seams of the question and of the install after a "yes" are
// in login.go.
var (
	installTimeout     = 60 * time.Second
	installNoticeDelay = 2 * time.Second
	now                = time.Now
)

func testAutoUpdater() *installer.AutoUpdater {
	deps := installDeps()
	return installer.NewAutoUpdater(installer.AutoUpdaterOptions{
		Now:                now,
		GateOn:             gateOn,
		RootInUserHome:     rootInUserHome,
		NewID:              newID,
		GateTimeout:        gateTimeout,
		InstallTimeout:     installTimeout,
		InstallNoticeDelay: installNoticeDelay,
		Deps:               &deps,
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
	offer, ok := loginOffer(ctx)
	if !ok {
		return loginAnswer{}
	}
	return askConsent(ctx, displayNames(offer.NewAgents()), profile)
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
	run := t.global.FirstInstaller(installDeps())
	run.Occasion = protos.AitoolsConsentOccasionAuthLoginQuestion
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
	tools := toolsPlan{globalDir: g.Dir, existing: g.Installed, plan: g.Plan, skip: g.Skip, skipWhy: g.SkipWhy, global: g}
	if prior.Installing {
		tools.pluginAgents = slices.Clone(prior.PluginAgents)
	}
	for _, it := range g.Plan {
		if it.Delivery == installer.DeliveryPlugin && !slices.Contains(tools.pluginAgents, it.Agent.Name) {
			tools.pluginAgents = append(tools.pluginAgents, it.Agent.Name)
		}
	}
	return tools, nil
}
