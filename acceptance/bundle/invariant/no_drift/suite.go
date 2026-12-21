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
	defer v.SetupWithCleanup()()

	deployArgs := []string{"bundle", "deploy"}
	if v.ReadPlan() {
		planPath := invariant.WritePlanFile(v, "plan.json")
		deployArgs = append(deployArgs, "--plan", planPath)
	}
	v.MustCLI(deployArgs...)
	invariant.VerifyNoDrift(v)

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
