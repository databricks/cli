package configs

import "github.com/databricks/cli/acceptance/bundle/invariant"

func init() {
	invariant.RegisterConfigHooks("volume_path_job_ref.yml.tmpl", invariant.ConfigHooks{Init: volumePathJobRefInit, Cleanup: volumePathJobRefCleanup})
}

// The volume is named after a job id, which carries no marker, so it goes in a schema whose name
// does: on cloud the schema sweep removes a leftover volume with it. The schema must exist before
// the deploy, as create-volume validates it.
func volumePathJobRefInit(v invariant.Variant) {
	v.MustCLI("schemas", "create", "vol_inv_"+v.UniqueName(), "main", "-o", "json")
}

// The cleanup hook runs after the reference, after each subtest's sweep and at the end. Without a
// batch sweep nothing else would notice a failed delete, so a schema a get still finds fails the test.
func volumePathJobRefCleanup(v invariant.Variant) {
	name := "main.vol_inv_" + v.UniqueName()
	stdout, stderr, _ := v.RunCLI("schemas", "delete", name, "--force")
	if _, _, err := v.RunCLI("schemas", "get", name); err == nil {
		v.T().Errorf("schema %s is still there after its delete:\n%s%s", name, stdout, stderr)
	}
}
