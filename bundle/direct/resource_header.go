package direct

import (
	"context"

	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/httptransport"
)

// ResourceHeaderEnv is a debug option, off by default. When it is "1", every request the planner
// and the applier send for a node carries the node's key in httptransport.ResourceKeyHeader, such
// as resources.jobs.foo or resources.jobs.foo.permissions. Tests use it to tell which node a
// request belongs to. When it is off, requests are unchanged.
const ResourceHeaderEnv = "DATABRICKS_BUNDLE_DEBUG_RESOURCE_HEADER"

// nodeContext returns the context for the requests of the node with the given key. In debug mode
// it adds the key, and otherwise it returns ctx unchanged.
func nodeContext(ctx context.Context, key string) context.Context {
	if env.Get(ctx, ResourceHeaderEnv) != "1" {
		return ctx
	}
	return httptransport.WithResourceKey(ctx, key)
}
