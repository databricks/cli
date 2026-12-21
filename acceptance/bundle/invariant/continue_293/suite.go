// Package continue293 checks that a deploy over the state of CLI v0.293.0 leaves nothing to plan.
package continue293

import (
	"os/exec"

	"github.com/databricks/cli/acceptance/bundle/invariant"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func init() {
	invariant.Register("continue_293", run)
}

func run(v invariant.Variant) {
	cli293, err := v.CLI293()
	require.NoError(v.T(), err)

	defer v.SetupWithCleanup()()

	// Seed deploy with v0.293.0 CLI binary.
	envSlice := append(v.Environ(), "GOMAXPROCS=2")
	seedCmd := exec.CommandContext(v.Context(), cli293, "bundle", "deploy")
	seedCmd.Dir = v.TmpDir()
	seedCmd.Env = envSlice
	seedOut, err := seedCmd.CombinedOutput()
	invariant.AssertNoPanicOrInternalError(v.T(), string(seedOut), err)
	require.NoErrorf(v.T(), err, "cli 0.293.0 bundle deploy failed:\n%s", seedOut)

	// Deploy with current in-process CLI on top of v0.293.0 state.
	v.MustCLI("bundle", "deploy")
	invariant.VerifyNoDrift(v)

	planText := v.MustCLI("bundle", "plan")
	assert.Contains(v.T(), planText, "Plan: 0 to add, 0 to change, 0 to delete")
}
