package direct

import (
	"context"
	"fmt"
	"strconv"

	bundleenv "github.com/databricks/cli/bundle/env"
)

// Parallelism returns how many resources to plan and apply at once: defaultParallelism unless
// DATABRICKS_BUNDLE_ENGINE_PARALLELISM is set to a non-empty value. A malformed value is an error rather than a
// fallback to the default: dagrun treats a non-positive pool as unlimited, so passing 0 through
// would remove the limit the user meant to tighten.
func Parallelism(ctx context.Context) (int, error) {
	v, ok := bundleenv.EngineParallelism(ctx)
	// An exported but empty variable (VAR= in an env file) means unset.
	if !ok || v == "" {
		return defaultParallelism, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 {
		return 0, fmt.Errorf("invalid %s=%q: expected a positive integer", bundleenv.EngineParallelismVariable, v)
	}
	return n, nil
}
