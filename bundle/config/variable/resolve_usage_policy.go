package variable

import (
	"context"

	"github.com/databricks/cli/libs/usagepolicy"
	"github.com/databricks/databricks-sdk-go"
)

type resolveUsagePolicy struct {
	name string
}

func (l resolveUsagePolicy) Resolve(ctx context.Context, w *databricks.WorkspaceClient) (string, error) {
	return usagepolicy.ResolveIDByName(ctx, w, l.name)
}

func (l resolveUsagePolicy) String() string {
	return "usage-policy: " + l.name
}
