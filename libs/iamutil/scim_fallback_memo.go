package iamutil

import (
	"strings"
	"sync"
	"sync/atomic"

	"github.com/databricks/databricks-sdk-go"
)

// scimFallbackMemo keeps the failure reason per workspace and process, so subsequent reads
// skip the failing endpoint but retain its fallback retry policy.
var scimFallbackMemo sync.Map

var identityMeFailed atomic.Bool

// IdentityMeFailedInProcess reports whether identity/me or its parent-groups read failed.
func IdentityMeFailedInProcess() bool {
	return identityMeFailed.Load()
}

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
func rememberSCIMFallback(w *databricks.WorkspaceClient, api identityAPI, reason string) {
	identityMeFailed.Store(true)
	scimFallbackMemo.Store(scimFallbackKey(w, api), reason)
}

func rememberedSCIMFallback(w *databricks.WorkspaceClient, api identityAPI) (string, bool) {
	reason, ok := scimFallbackMemo.Load(scimFallbackKey(w, api))
	if !ok {
		return "", false
	}
	return reason.(string), true
}

// isSCIMFallbackRemembered reports whether api was seen failing in w's workspace.
func isSCIMFallbackRemembered(w *databricks.WorkspaceClient, api identityAPI) bool {
	_, ok := rememberedSCIMFallback(w, api)
	return ok
}

// ForgetSCIMFallback empties the memo of fallen-back reads.
// Tests that stub identity/me call it (through iamutil/iamutiltest) so that one test's answers
// do not reach another test whose server has the same address.
func ForgetSCIMFallback() {
	identityMeFailed.Store(false)
	scimFallbackMemo.Range(func(k, _ any) bool {
		scimFallbackMemo.Delete(k)
		return true
	})
}
