package autoupdater

import (
	"context"

	"github.com/databricks/cli/libs/aitools/agents"
	"github.com/databricks/cli/libs/aitools/installer/consent"
	"github.com/databricks/cli/libs/telemetry/protos"
)

// Onboarding is the seam cmd/aitools implements for the first-install planning
// of a repair, which uses its install engine. A repair never installs a
// plugin: it passes plugins=false.
type Onboarding interface {
	PlanFirstInstall(ctx context.Context, globalDir string, prior consent.State, unfinished, plugins bool) (FirstInstallPlan, error)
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
}
