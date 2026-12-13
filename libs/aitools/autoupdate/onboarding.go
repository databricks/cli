package autoupdate

import (
	"context"
	"os"

	"github.com/databricks/cli/libs/aitools/agents"
	"github.com/databricks/cli/libs/aitools/autoinstall"
	"github.com/databricks/cli/libs/telemetry/protos"
)

// Onboarding is the narrow seam implemented by cmd/aitools for first-run
// installations and the login consent question (which depend on cmd/aitools
// interactive install/UI code and cmd/root.PendingAuth).
type Onboarding interface {
	PlanFirstInstall(ctx context.Context, globalDir string, prior autoinstall.State, unfinished, plugins bool) (FirstInstallPlan, error)
	AskConsent(ctx context.Context, agentNames []string, profile string) LoginAnswer
}

// FirstInstallPlan is the result of planning a first-time global install.
// Run is nil when there is nothing to install; Skip and SkipWhy explain why.
type FirstInstallPlan struct {
	Run     FirstInstall
	Skip    protos.AitoolsAutoInstallOutcome
	SkipWhy string
}

// FirstInstall executes one planned first-time global install.
type FirstInstall interface {
	Agents() []*agents.Agent
	PluginAgents() []string
	Install(ctx context.Context, saveDigest func()) (installed []string, unfinished bool, err error)
	ReportAfterYes(ctx context.Context, installErr error) (reported, anyInstalled bool)
}

// LoginAnswer is the result of showing the one-time consent question during
// `databricks auth login`.
type LoginAnswer struct {
	Asked    bool
	Answer   autoinstall.Consent
	Previous autoinstall.Consent
	Stored   bool
	Signal   os.Signal
}

func (a LoginAnswer) agreed() bool {
	return a.Stored && a.Answer == autoinstall.ConsentGiven
}
