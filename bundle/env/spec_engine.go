package env

import "context"

// specEngineVariable names the environment variable that makes the bundle commands load, select
// the target and initialize the configuration with the spec engine (bundle/spec/engine) instead
// of the load and initialize mutators. Exists while the commands move to that engine;
// deliberately undocumented.
const specEngineVariable = "DATABRICKS_BUNDLE_ENABLE_EXPERIMENTAL_SPEC_ENGINE"

// SpecEngine reports whether the spec engine is turned on: any non-empty value does.
func SpecEngine(ctx context.Context) bool {
	value, _ := get(ctx, []string{specEngineVariable})
	return value != ""
}
