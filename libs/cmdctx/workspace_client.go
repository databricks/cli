package cmdctx

import (
	"context"

	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/config"
)

func SetWorkspaceClient(ctx context.Context, w *databricks.WorkspaceClient) context.Context {
	if v := ctx.Value(workspaceClientKey); v != nil {
		panic("cmdctx.SetWorkspaceClient called twice on the same context.")
	}
	return context.WithValue(ctx, workspaceClientKey, w)
}

func WorkspaceClient(ctx context.Context) *databricks.WorkspaceClient {
	v := ctx.Value(workspaceClientKey)
	if v == nil {
		panic("cmdctx.WorkspaceClient called without calling cmdctx.SetWorkspaceClient first.")
	}
	return v.(*databricks.WorkspaceClient)
}

// HasWorkspaceClient reports whether a workspace client was configured on the
// context via SetWorkspaceClient.
func HasWorkspaceClient(ctx context.Context) bool {
	return ctx.Value(workspaceClientKey) != nil
}

// SetWorkspaceIDNone records the original workspace_id attribute from a
// resolved workspace client config whose CLI-only "none" sentinel was stripped.
func SetWorkspaceIDNone(ctx context.Context, attr *config.AttrConfig) context.Context {
	if attr == nil {
		attr = &config.AttrConfig{Value: "none"}
	}
	return context.WithValue(ctx, workspaceIDNoneKey, attr)
}

// WorkspaceIDNoneAttr returns the workspace_id attribute recorded by
// SetWorkspaceIDNone, if any.
func WorkspaceIDNoneAttr(ctx context.Context) (*config.AttrConfig, bool) {
	v, ok := ctx.Value(workspaceIDNoneKey).(*config.AttrConfig)
	return v, ok && v != nil
}

// IsWorkspaceIDNone reports whether SetWorkspaceIDNone was recorded on ctx.
func IsWorkspaceIDNone(ctx context.Context) bool {
	_, ok := WorkspaceIDNoneAttr(ctx)
	return ok
}
