package configs

import "github.com/databricks/cli/acceptance/bundle/invariant"

func init() {
	invariant.RegisterConfigHooks("uc_trailing_slash.yml.tmpl", mainDefaultHooks)
}
