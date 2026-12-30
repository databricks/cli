package configs

import "github.com/databricks/cli/acceptance/bundle/invariant"

func init() {
	invariant.RegisterConfigHooks("vector_search_index.yml.tmpl", invariant.ConfigHooks{Init: vectorSearchIndexInit})
	invariant.RegisterConfigHooks("vector_search_index_schema_rename.yml.tmpl", invariant.ConfigHooks{Init: vectorSearchIndexInit})
}

// Provisioning an index takes 15-30 minutes, which is why this config used to be left out of
// cloud runs. No invariant needs a queryable index (they deploy, plan, delete and delete
// again), so the wait is capped instead of the coverage dropped. It is per config rather
// than Env in test.toml: this index is three orders of magnitude slower than the next slowest
// config (cluster, ~100s), and capping every config would leave nothing exercising a real
// wait after create against a real backend.
func vectorSearchIndexInit(v invariant.Variant) {
	v.SetEnv("DATABRICKS_BUNDLE_RESOURCE_MAX_WAIT", "30")
}
