// Package migrate checks that "bundle deployment migrate" of Terraform state leaves nothing to plan.
package migrate

import (
	"path/filepath"

	"github.com/databricks/cli/acceptance/bundle/invariant"
	"github.com/databricks/cli/bundle/direct/dstate"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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
		checkLeftoverWALRefused(v, args)
		v.MustCLI(args...)
		assert.False(v.T(), dstate.WALExists(v.Context(), tempMigrationStatePath(v)))
	}

	invariant.VerifyNoDriftAfterReplay(v)
}

// tempMigrationStatePath is where "bundle deployment migrate" writes the converted state before it
// renames it into place, with the slashes the CLI uses for it.
func tempMigrationStatePath(v invariant.Variant) string {
	return filepath.ToSlash(filepath.Join(v.TmpDir(), ".databricks", "bundle", "default", "resources.json.temp-migration"))
}

// checkLeftoverWALRefused checks that a WAL left in the CLI's store by an interrupted migration
// stops the next one with a message naming it, then removes it.
func checkLeftoverWALRefused(v invariant.Variant, args []string) {
	tempStatePath := tempMigrationStatePath(v)
	store := dstate.WALStoreFromContext(v.Context())
	require.NoError(v.T(), store.WriteFile(tempStatePath+".wal", []byte("{}\n")))

	_, stderr, err := v.RunCLI(args...)
	require.Error(v.T(), err)
	assert.Contains(v.T(), stderr, "temporary state file "+tempStatePath+".wal already exists")

	dstate.RemoveWAL(v.Context(), tempStatePath)
}
