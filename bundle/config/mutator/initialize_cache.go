package mutator

import (
	"context"
	"path/filepath"
	"time"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/libs/cache"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/fakeworkspace"
)

type initializeCache struct{}

// InitializeCache initializes the bundle cache which can be used to cache API responses.
func InitializeCache() bundle.Mutator {
	return &initializeCache{}
}

func (m *initializeCache) Name() string {
	return "InitializeCache"
}

func (m *initializeCache) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	// A fake's answers are cached apart from the real workspace's, so that neither mode
	// reads what the other wrote. No host key starts with "_", so the name is free.
	if mode := fakeworkspace.GetMode(ctx); mode.Enabled {
		dir := filepath.Join(b.BundleRootPath, ".databricks", fakeworkspace.StateDirName, mode.Name, "_cache")
		ctx = env.Set(ctx, "DATABRICKS_CACHE_DIR", dir)
		// Who the fake answers as follows the command's identity and the seed, neither of
		// which the cache's key, made with the fake's dummy token, can tell apart.
		ctx = env.Set(ctx, "DATABRICKS_CACHE_ENABLED", "false")
	}

	// Initialize cache with 30 minute expiry for user information
	b.Cache = cache.NewCache(ctx, "user", 30*time.Minute, &b.Metrics)
	return nil
}
