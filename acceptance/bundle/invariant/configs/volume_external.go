package configs

import "github.com/databricks/cli/acceptance/bundle/invariant"

func init() {
	invariant.RegisterConfigHooks("volume_external.yml.tmpl", mainDefaultHooks)
}
