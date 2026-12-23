package airio

import (
	"context"
	"fmt"

	"github.com/databricks/cli/libs/env"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/service/iam"
)

// UserWorkspaceDirEnv overrides the per-user workspace directory; mirrors the
// Python CLI's DATABRICKS_INTERNAL_USER_WORKSPACE_DIR escape hatch.
const UserWorkspaceDirEnv = "DATABRICKS_INTERNAL_USER_WORKSPACE_DIR"

// CurrentUserEmail returns the authenticated user's email (works for any domain).
func CurrentUserEmail(ctx context.Context, w *databricks.WorkspaceClient) (string, error) {
	// Only userName is needed; the full response also resolves groups and entitlements.
	me, err := w.CurrentUser.Me(ctx, iam.MeRequest{Attributes: "userName"})
	if err != nil {
		return "", fmt.Errorf("failed to resolve current user: %w", err)
	}
	return me.UserName, nil
}

// UserWorkspaceDir returns the user's workspace home, honoring the env override.
func UserWorkspaceDir(ctx context.Context, w *databricks.WorkspaceClient) (string, error) {
	return UserWorkspaceDirWith(ctx, w, CurrentUserEmail)
}

// UserWorkspaceDirWith is UserWorkspaceDir with the user-name lookup supplied by
// the caller, so a caller can serve it from a cache. The override checks run first
// and never call the lookup.
func UserWorkspaceDirWith(ctx context.Context, w *databricks.WorkspaceClient, currentEmail func(context.Context, *databricks.WorkspaceClient) (string, error)) (string, error) {
	if override := env.Get(ctx, UserWorkspaceDirEnv); override != "" {
		return override, nil
	}
	override, err := ProfileValue(w.Config, "databricks_internal_user_workspace_dir")
	if err != nil {
		return "", fmt.Errorf("failed to read selected profile: %w", err)
	}
	if override != "" {
		return override, nil
	}
	email, err := currentEmail(ctx, w)
	if err != nil {
		return "", err
	}
	return "/Workspace/Users/" + email, nil
}
