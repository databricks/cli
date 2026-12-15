package auth

import (
	"context"
	"strconv"

	"github.com/databricks/cli/libs/databrickscfg/profile"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/config"
)

// StripWorkspaceIDNone clears the CLI-only "none" sentinel, which means no workspace, so the
// classic SDK's generated methods, which send any non-empty WorkspaceID, omit
// X-Databricks-Workspace-Id. It reports whether it cleared the sentinel. It must run after
// NewWorkspaceClient: host metadata resolution there back-fills an empty workspace_id, and
// "none" is what prevents that. Authenticate reads WorkspaceID only through CLICredentials,
// whose ToOAuthArgument already drops "none".
func StripWorkspaceIDNone(cfg *config.Config) bool {
	if cfg.WorkspaceID != profile.WorkspaceIDNone {
		return false
	}
	cfg.WorkspaceID = ""
	return true
}

// WorkspaceIDNoneEnv returns the environment variable that sets workspace_id to the "none"
// sentinel, and its value. A child process's SDK back-fills an unset workspace_id from host
// metadata, so an environment built for it from a config that StripWorkspaceIDNone cleared
// sets this variable again.
func WorkspaceIDNoneEnv() (string, string) {
	name, _ := GetEnvFor("workspace_id")
	return name, profile.WorkspaceIDNone
}

// ResolveWorkspaceID returns the workspace ID as a string, preferring the
// value already configured on the client and falling back to a /Me probe.
//
// The fast path short-circuits the API call when w.Config.WorkspaceID is
// set (via --workspace-id, DATABRICKS_WORKSPACE_ID, workspace_id in
// .databrickscfg, ?o=/?w= on a host URL, or any other config source). The
// CLI-only "none" sentinel is treated as unset so it never leaks as a
// routing identifier.
//
// The fallback path delegates to w.CurrentWorkspaceID, which reads the
// X-Databricks-Org-Id response header on /api/2.0/preview/scim/v2/Me and
// parses it as int64. The numeric constraint is enforced by the SDK on
// that path; the helper just stringifies the result.
//
// Compared to calling w.CurrentWorkspaceID directly, the string return
// type lets callers pass the value to URL builders, env vars, and other
// string-typed sinks without a manual strconv.FormatInt step.
func ResolveWorkspaceID(ctx context.Context, w *databricks.WorkspaceClient) (string, error) {
	if id := w.Config.WorkspaceID; id != "" && id != profile.WorkspaceIDNone {
		return id, nil
	}
	id, err := w.CurrentWorkspaceID(ctx)
	if err != nil {
		return "", err
	}
	return strconv.FormatInt(id, 10), nil
}
