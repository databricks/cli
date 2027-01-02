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

func volumePathJobRefCleanup(v invariant.Variant) {
	_, _, _ = v.RunCLI("schemas", "delete", "main.vol_inv_"+v.UniqueName(), "--force")
}
