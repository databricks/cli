package cmdctx

import (
	"context"

	"github.com/databricks/databricks-sdk-go"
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

// SetWorkspaceIDNone records that the workspace client's resolved config
// carried the CLI-only "none" workspace_id sentinel before it was stripped.
func SetWorkspaceIDNone(ctx context.Context) context.Context {
	return context.WithValue(ctx, workspaceIDNoneKey, true)
}

// IsWorkspaceIDNone reports whether SetWorkspaceIDNone was recorded on ctx.
func IsWorkspaceIDNone(ctx context.Context) bool {
	v, _ := ctx.Value(workspaceIDNoneKey).(bool)
	return v
}
