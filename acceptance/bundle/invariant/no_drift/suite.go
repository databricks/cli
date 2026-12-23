// Package nodrift checks that a deploy leaves nothing to plan, and that removing the fields tagged
// "# CAN_REMOVE" plans an update that deploys without drift.
package nodrift

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/databricks/cli/acceptance/bundle/invariant"
	"github.com/stretchr/testify/require"
)

func init() {
	invariant.Register("no_drift", run)
}

func run(v invariant.Variant) {
	// Only READPLAN=1 plans first, since only it deploys from the plan; otherwise the deploy plans
	// on its own and a separate plan would be wasted.
	deployArgs := []string{"bundle", "deploy"}
	if v.ReadPlan() {
		planPath := invariant.WritePlanFile(v, "plan.json")
		deployArgs = append(deployArgs, "--plan", planPath)
	}
	v.MustCLI(deployArgs...)
	invariant.VerifyNoDrift(v)

	// Field removal: dropping a non-required field (tagged "# CAN_REMOVE" on each of its lines)
	// must be planned as an update that converges. A field the config stops declaring must be
	// sent as its zero value, not dropped from the request, which either fails or drifts forever.
	// It runs only without READPLAN (the saved-plan path is orthogonal) and only for configs that
	// tag a field. "# CANNOT_REMOVE" marks a field whose removal is broken and is kept on
	// purpose; the marker is matched with its "# " prefix, so neither it nor prose mentioning the
	// marker is stripped.
	configPath := filepath.Join(v.TmpDir(), "databricks.yml")
	rawConfig, err := os.ReadFile(configPath)
	require.NoError(v.T(), err)
	if !v.ReadPlan() && strings.Contains(string(rawConfig), "# CAN_REMOVE") {
		stripped := stripCanRemoveLines(string(rawConfig))
		require.NoError(v.T(), os.WriteFile(configPath, []byte(stripped), 0o600))
		invariant.VerifyUpdate(v)
		v.MustCLI("bundle", "deploy")
		invariant.VerifyNoDrift(v)
	}
}

func stripCanRemoveLines(s string) string {
	var out strings.Builder
	for line := range strings.SplitAfterSeq(s, "\n") {
		if strings.Contains(line, "# CAN_REMOVE") {
			continue
		}
		out.WriteString(line)
	}
	return out.String()
}
