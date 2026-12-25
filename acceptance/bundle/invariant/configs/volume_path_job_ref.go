package configs

import "github.com/databricks/cli/acceptance/bundle/invariant"

func init() {
	invariant.RegisterConfigHooks("volume_path_job_ref.yml.tmpl", mainDefaultHooks)
}
