package env

import "context"

// EngineParallelismVariable names the environment variable that sets how many resources the
// deployment engine plans and applies at once.
const EngineParallelismVariable = "DATABRICKS_BUNDLE_ENGINE_PARALLELISM"

// EngineParallelism returns the number of resources the deployment engine plans and applies at once.
func EngineParallelism(ctx context.Context) (string, bool) {
	return get(ctx, []string{EngineParallelismVariable})
}
