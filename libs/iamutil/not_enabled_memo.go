package iamutil

import (
	"sync"

	"github.com/databricks/databricks-sdk-go"
)

// notEnabledMemo remembers, per workspace, that identity/me or its parent-groups endpoint
// answered as not enabled. Callers outside bundles read the current user once per command, so
// without it each lookup would pay the 404 and then the SCIM fallback. It lives for the process
// only and is never persisted: a workspace that enables the API is read through it again on
// the next command.
var notEnabledMemo sync.Map

// notEnabledAPI names an identity endpoint in notEnabledMemo.
type notEnabledAPI string

const (
	apiIdentityMe   notEnabledAPI = "identity-me"
	apiParentGroups notEnabledAPI = "parent-groups"
)

// notEnabledKey keys the memo by host and workspace ID, the two values that pick a workspace.
func notEnabledKey(w *databricks.WorkspaceClient, api notEnabledAPI) string {
	return w.Config.Host + "\x00" + w.Config.WorkspaceID + "\x00" + string(api)
}

// rememberNotEnabled records that api is not enabled in w's workspace.
func rememberNotEnabled(w *databricks.WorkspaceClient, api notEnabledAPI) {
	notEnabledMemo.Store(notEnabledKey(w, api), struct{}{})
}

// isRememberedNotEnabled reports whether api was seen as not enabled in w's workspace.
func isRememberedNotEnabled(w *databricks.WorkspaceClient, api notEnabledAPI) bool {
	_, ok := notEnabledMemo.Load(notEnabledKey(w, api))
	return ok
}
