package configs

import "github.com/databricks/cli/acceptance/bundle/invariant"

func init() {
	invariant.RegisterConfigHooks("secret.yml.tmpl", invariant.ConfigHooks{Init: secretInit})
}

func secretInit(v invariant.Variant) {
	v.SetEnv("BUNDLE_VAR_secret_value", "secret-value")
}
