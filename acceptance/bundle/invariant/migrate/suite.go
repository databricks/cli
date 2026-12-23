// Package migrate checks that "bundle deployment migrate" of Terraform state leaves nothing to plan.
package migrate

import (
	"github.com/databricks/cli/acceptance/bundle/invariant"
)

func init() {
	invariant.Register("migrate", Migrate)
}

// Migrate replays the config's recorded Terraform deployment, migrates it with "bundle
// deployment migrate" and checks that nothing is left to plan. auto-migrate runs the same
// steps with a deploy instead (AutoMigrate).
func Migrate(v invariant.Variant) {
	run(v, false)
}

// AutoMigrate is Migrate with "bundle deploy" in place of "bundle deployment migrate": the
// deploy migrates the Terraform state before it deploys.
func AutoMigrate(v invariant.Variant) {
	run(v, true)
}

func run(v invariant.Variant, autoMigrate bool) {
	// Replay a Terraform deployment of the config (recorded once from a real Terraform run),
	// standing in for a Terraform deploy now that the CLI has no Terraform engine.
	v.ReplayTFState(v.FixturePath(".requests.json"), v.FixturePath(".tfstate"))

	if autoMigrate {
		// The deploy migrates the Terraform state to the direct engine before it deploys. The
		// config already deployed with Terraform, so a failure here is a bug, not an invalid
		// config.
		v.MustCLI("bundle", "deploy")
	} else {
		args := []string{"bundle", "deployment", "migrate"}
		// The Terraform provider sorts depends_on by task_key on Read (terraform-provider-databricks
		// PR #3000), and depends_on is an order-sensitive list, so the plan check reports drift
		// when the config lists depends_on in another order than the sorted state. That is a
		// false positive: the dependencies are the same.
		if v.InputConfig() == "job_with_depends_on.yml.tmpl" {
			args = append(args, "--noplancheck")
		}
		v.MustCLI(args...)
	}

	invariant.VerifyNoDrift(v)
}
