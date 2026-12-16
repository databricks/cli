package iamutil

import (
	"strings"
	"sync"

	"github.com/databricks/databricks-sdk-go"
)

// scimFallbackMemo remembers, per workspace, that identity/me or its parent-groups endpoint
// failed and the current-user read fell back to SCIM /Me. Callers outside bundles read the
// current user once per command, so without it each lookup would pay the failing read and then
// the SCIM fallback. It lives for the process only and is never persisted: a workspace that
// serves identity/me again is read through it on the next command.
var scimFallbackMemo sync.Map

// identityAPI names an identity endpoint in scimFallbackMemo.
type identityAPI string

const (
	apiIdentityMe   identityAPI = "identity-me"
	apiParentGroups identityAPI = "parent-groups"
)

// scimFallbackKey keys the memo by the workspace and by the profile that authenticates to it:
// the host and workspace ID that pick the workspace, and the profile name and auth type. A
// profile is one principal, so another profile on the same host (auth profiles checks them all
// in one process) is read through identity/me again. No token is part of the key.
func scimFallbackKey(w *databricks.WorkspaceClient, api identityAPI) string {
	return strings.Join([]string{w.Config.Host, w.Config.WorkspaceID, w.Config.Profile, w.Config.AuthType, string(api)}, "\x00")
}

// rememberSCIMFallback records that api failed in w's workspace and the read fell back to SCIM.
func rememberSCIMFallback(w *databricks.WorkspaceClient, api identityAPI) {
	scimFallbackMemo.Store(scimFallbackKey(w, api), struct{}{})
}

// isSCIMFallbackRemembered reports whether api was seen failing in w's workspace.
func isSCIMFallbackRemembered(w *databricks.WorkspaceClient, api identityAPI) bool {
	_, ok := scimFallbackMemo.Load(scimFallbackKey(w, api))
	return ok
}

// ForgetSCIMFallback empties the memo of fallen-back reads and the process-wide failure flag.
// Tests that stub identity/me call it (through iamutil/iamutiltest) so that one test's answers
// do not reach another test whose server has the same address.
func ForgetSCIMFallback() {
	scimFallbackMemo.Range(func(k, _ any) bool {
		scimFallbackMemo.Delete(k)
		return true
	})
	identityMeFailed.Store(false)
}
