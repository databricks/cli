// Package continue293 checks that a deploy over the state of CLI v0.293.0 leaves nothing to plan.
package continue293

import (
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

	// Seed deploy with v0.293.0 CLI binary, to produce its state.
	// v0.293.0 defaults to the terraform engine; the current CLI has only the direct one, the
	// default, so only this deploy is told which engine to use.
	seedOut, err := v.ExecCLI(cli293, []string{"GOMAXPROCS=2", "DATABRICKS_BUNDLE_ENGINE=direct"}, "bundle", "deploy")
	invariant.AssertNoPanicOrInternalError(v.T(), seedOut, err)
	require.NoErrorf(v.T(), err, "cli 0.293.0 bundle deploy failed:\n%s", seedOut)

	// Deploy with the CLI under test on top of v0.293.0 state.
	v.MustCLI("bundle", "deploy")
	invariant.VerifyNoDrift(v)

	// The text summary as well as the JSON plan VerifyNoDrift checks: it is what a user sees.
	planText := v.MustCLI("bundle", "plan")
	assert.Contains(v.T(), planText, "Plan: 0 to add, 0 to change, 0 to delete")
}
