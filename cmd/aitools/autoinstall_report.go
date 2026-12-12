package aitools

import (
	"context"
	"fmt"
	"strings"

	"github.com/databricks/cli/libs/aitools/installer"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/log"
)

// autoInstallNoticeCommands is the end of the notice: how to turn auto-install
// off and how to remove what it installed.
const autoInstallNoticeCommands = "Turn off: databricks aitools auto-install disable. Remove: databricks aitools uninstall"

// reportAfterYes prints what each agent the install after a yes at login was
// for got, in the order the question named them, and then the next step.
// outcomes are those of that install; finished is unset when it failed with
// an error that is no agent's own, after which the next step is to finish the
// install even when every agent got its tools. Why an agent got nothing goes
// to the debug log: the reasons can span lines of an agent CLI's output, and
// the `databricks aitools install` of the next step shows them. It reports
// whether some agent got its tools; when none did, the caller says so.
func reportAfterYes(ctx context.Context, tools toolsPlan, outcomes []agentOutcome, finished bool) bool {
	// The install state has the plugin version and the skills installed.
	state, err := installer.LoadState(tools.globalDir)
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
	for _, it := range tools.newItems() {
		r := row{name: it.agent.DisplayName, detail: "not installed"}
		for _, o := range outcomes {
			if o.agent != it.agent || o.delivery != it.delivery {
				continue
			}
			r.ok = o.status == outcomeInstalled
			if r.ok {
				r.detail = installedDetail(state, it)
			} else {
				log.Debugf(ctx, "auto-install: %s: %s: %s", it.agent.Name, o.status, o.message)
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
func installedDetail(state *installer.InstallState, it agentPlanItem) string {
	if it.delivery == deliveryPlugin {
		version := ""
		if state != nil {
			version = state.Plugins[it.agent.Name].Version
		}
		return "databricks plugin " + versionToken(version)
	}
	n := 0
	if state != nil {
		n = len(state.Skills)
	}
	return fmt.Sprintf("%d %s", n, plural(n, "skill"))
}

// printInstallNotice writes the one-line stderr summary for a background
// install or update.
func printInstallNotice(ctx context.Context, result installResult) {
	verb := "Installed"
	if result.updated {
		verb = "Updated"
	}
	cmdio.LogString(ctx, fmt.Sprintf("%s Databricks AI tools for %s. %s", verb, strings.Join(result.agents, ", "), autoInstallNoticeCommands))
}
