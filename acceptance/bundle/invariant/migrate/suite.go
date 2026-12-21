// Package migrate checks that "bundle deployment migrate" of Terraform state leaves nothing to plan.
package migrate

import (
	"path/filepath"

	"github.com/databricks/cli/acceptance/bundle/invariant"
)

func init() {
	invariant.Register("migrate", func(v invariant.Variant) { Run(v, false) })
}

// Run replays the config's recorded Terraform state, then migrates it, with "bundle deployment
// migrate" or, if autoMigrate, by a deploy, and checks that nothing is left to plan.
func Run(v invariant.Variant, autoMigrate bool) {
	v.UnsetEnv("DATABRICKS_BUNDLE_ENGINE")
	defer v.SetupWithCleanup()()

	reqFixture := filepath.Join(invariant.RootDir, "fixtures", v.InputConfig()+".requests.json")
	stateFixture := filepath.Join(invariant.RootDir, "fixtures", v.InputConfig()+".tfstate")
	v.ReplayTFState(reqFixture, stateFixture)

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
