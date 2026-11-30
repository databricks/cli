package iamutil

import (
	"strings"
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

// notEnabledKey keys the memo by the workspace and by the profile that authenticates to it: the
// host and workspace ID that pick the workspace, and the profile name and auth type. A profile
// is one principal, so another profile on the same host (auth profiles checks them all in one
// process) is read through identity/me again. No token is part of the key.
func notEnabledKey(w *databricks.WorkspaceClient, api notEnabledAPI) string {
	return strings.Join([]string{w.Config.Host, w.Config.WorkspaceID, w.Config.Profile, w.Config.AuthType, string(api)}, "\x00")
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

// ForgetNotEnabled empties the memo of not-enabled answers. Tests that stub identity/me call it
// (through iamutil/iamutiltest) so that one test's answers do not reach another test whose
// server has the same address.
func ForgetNotEnabled() {
	notEnabledMemo.Range(func(k, _ any) bool {
		notEnabledMemo.Delete(k)
		return true
	})
}
