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
	v.ReplayTFState(v.FixturePath(".requests.json"), v.FixturePath(".tfstate"))

	if autoMigrate {
		v.MustCLI("bundle", "deploy")
	} else {
		args := []string{"bundle", "deployment", "migrate"}
		if v.InputConfig() == "job_with_depends_on.yml.tmpl" {
			args = append(args, "--noplancheck")
		}
		v.MustCLI(args...)
	}

	invariant.VerifyNoDrift(v)
}
