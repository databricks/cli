package testserver

import (
	"cmp"
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"strconv"

	"github.com/databricks/databricks-sdk-go/service/agentkit"
)

func addAgentKitHandlers(server *Server) {
	const memoryStoresPath = "/api/2.0/agents/memory-stores"
	const memory = memoryStoresPath + "/{memoryStore}"
	const entry = memory + "/entries/{entry}"

	server.Handle("POST", memoryStoresPath, createMemoryStore)
	server.Handle("GET", memoryStoresPath, listMemoryStores)
	server.Handle("GET", memory,
		withMemoryStore((*agentMemoryStore).get))
	server.Handle("DELETE", memory,
		withMemoryStore((*agentMemoryStore).delete))
	server.Handle("POST", memory+"/entries",
		withMemoryStore((*agentMemoryStore).createEntry))
	server.Handle("GET", memory+"/entries",
		withMemoryStore((*agentMemoryStore).listEntries))
	server.Handle("GET", entry,
		withMemoryStore((*agentMemoryStore).getEntry))
	server.Handle("DELETE", entry,
		withMemoryStore((*agentMemoryStore).deleteEntry))
	server.Handle("POST", memory+"/entries:search",
		withMemoryStore((*agentMemoryStore).search))

	const sessionStoresPath = "/api/2.0/agents/session-stores"
	const store = sessionStoresPath + "/{sessionStore}"
	const session = store + "/sessions/{session}"

	server.Handle("POST", sessionStoresPath, createSessionStore)
	server.Handle("GET", sessionStoresPath, listSessionStores)
	server.Handle("GET", store,
		withSessionStore((*agentSessionStore).get))
	server.Handle("DELETE", store,
		withSessionStore((*agentSessionStore).delete))
	server.Handle("POST", store+"/sessions",
		withSessionStore((*agentSessionStore).createSession))
	server.Handle("GET", store+"/sessions",
		withSessionStore((*agentSessionStore).listSessions))
	server.Handle("POST", store+"/sessions:fork",
		withSessionStore((*agentSessionStore).fork))
	server.Handle("GET", session,
		withSession((*agentSession).get))
	server.Handle("DELETE", session,
		withSessionStore((*agentSessionStore).deleteSession))
	server.Handle("POST", session+"/items:append",
		withSession((*agentSession).appendItems))
	server.Handle("GET", session+"/items",
		withSession((*agentSession).listItems))
	server.Handle("POST", session+"/items:pop",
		withSession((*agentSession).popItem))
	server.Handle("POST", session+"/items:clear",
		withSession((*agentSession).clearItems))
	server.Handle("POST", session+"/extractions",
		withSession((*agentSession).extract))

	for _, path := range []string{memory, store} {
		server.Handle("GET", path+"/permissions/self", agentPermissionSelf)
		server.Handle("GET", path+"/permissions", listAgentPermissions)
		server.Handle("POST", path+"/permissions:grant", grantAgentPermission)
		server.Handle("POST", path+"/permissions:revoke", revokeAgentPermission)
	}
}

func agentInvalid(message string) Response {
	return apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE", message)
}

func agentNotFound(name string) Response {
	return apiError(http.StatusNotFound, "NOT_FOUND", name+" does not exist.")
}

func agentConflict(name string) Response {
	return apiError(http.StatusConflict, "ALREADY_EXISTS", name+" already exists.")
}

func agentPage[T any](
	req Request, items []T, defaultSize, maxSize int,
) ([]T, string, *Response) {
	size := defaultSize
	if raw := req.URL.Query().Get("page_size"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > maxSize {
			resp := agentInvalid("Invalid page_size.")
			return nil, "", &resp
		}
		size = n
	}
	return pageAtOffset(req, items, size)
}

// Both store types have the same grant and principal fields. The owner's implicit
// WRITE access is independent of the explicit grants returned by list.
type agentPermissions struct {
	owner  agentkit.StorePrincipal
	grants map[agentkit.StorePrincipal]agentkit.PermissionLevel
}

func agentCaller(req Request) agentkit.StorePrincipal {
	user := userForToken(req.Token)
	kind := agentkit.PrincipalTypeUser
	if user.UserName == TestUserSP.UserName {
		kind = agentkit.PrincipalTypeServicePrincipal
	}
	return agentkit.StorePrincipal{Name: user.UserName, PrincipalType: kind}
}

func newAgentPermissions(req Request) agentPermissions {
	return agentPermissions{
		owner:  agentCaller(req),
		grants: make(map[agentkit.StorePrincipal]agentkit.PermissionLevel),
	}
}

func storePermissions(req Request, manage bool) (*agentPermissions, *Response) {
	var permissions *agentPermissions
	if id, ok := req.Vars["memoryStore"]; ok {
		name := "memory-stores/" + id
		store := req.Workspace.memoryStores[name]
		if store == nil {
			resp := agentNotFound(name)
			return nil, &resp
		}
		permissions = &store.permissions
	} else {
		name := "session-stores/" + req.Vars["sessionStore"]
		store := req.Workspace.sessionStores[name]
		if store == nil {
			resp := agentNotFound(name)
			return nil, &resp
		}
		permissions = &store.permissions
	}
	if manage && permissions.owner != agentCaller(req) && isGuestToken(req.Token) {
		resp := apiError(http.StatusForbidden, "PERMISSION_DENIED",
			"Only the owner or a workspace admin can manage store permissions.")
		return nil, &resp
	}
	return permissions, nil
}

func agentPermissionSelf(req Request) any {
	defer req.Workspace.LockUnlock()()
	permissions, err := storePermissions(req, false)
	if err != nil {
		return *err
	}
	caller := agentCaller(req)
	level := permissions.grants[caller]
	if permissions.owner == caller || !isGuestToken(req.Token) {
		level = agentkit.PermissionLevelWrite
	} else if level == "" {
		level = "PERMISSION_LEVEL_UNSPECIFIED"
	}
	if _, ok := req.Vars["memoryStore"]; ok {
		return agentkit.MemoryStorePermission{Principal: &caller, Permission: level}
	}
	return agentkit.SessionStorePermission{Principal: &caller, Permission: level}
}

func listAgentPermissions(req Request) any {
	defer req.Workspace.LockUnlock()()
	permissions, err := storePermissions(req, true)
	if err != nil {
		return *err
	}
	principals := slices.SortedFunc(maps.Keys(permissions.grants),
		func(a, b agentkit.StorePrincipal) int {
			return cmp.Or(cmp.Compare(a.Name, b.Name),
				cmp.Compare(a.PrincipalType, b.PrincipalType))
		})
	page, token, invalid := agentPage(req, principals, 100, 1000)
	if invalid != nil {
		return *invalid
	}
	if _, ok := req.Vars["memoryStore"]; ok {
		result := agentkit.ListMemoryStorePermissionsResponse{NextPageToken: token}
		for _, p := range page {
			result.MemoryStorePermissions = append(result.MemoryStorePermissions,
				agentkit.MemoryStorePermission{
					Principal: &p, Permission: permissions.grants[p],
				})
		}
		return result
	}
	result := agentkit.ListSessionStorePermissionsResponse{NextPageToken: token}
	for _, p := range page {
		result.SessionStorePermissions = append(result.SessionStorePermissions,
			agentkit.SessionStorePermission{
				Principal: &p, Permission: permissions.grants[p],
			})
	}
	return result
}

func validAgentPrincipal(p agentkit.StorePrincipal) bool {
	return p.Name != "" && (p.PrincipalType == agentkit.PrincipalTypeUser ||
		p.PrincipalType == agentkit.PrincipalTypeServicePrincipal)
}

func grantAgentPermission(req Request) any {
	var grant agentkit.GrantMemoryStorePermissionRequest
	if err := json.Unmarshal(req.Body, &grant); err != nil {
		return agentInvalid(err.Error())
	}
	if !validAgentPrincipal(grant.Principal) {
		return agentInvalid("A principal name and type are required.")
	}
	if grant.Permission != agentkit.PermissionLevelRead &&
		grant.Permission != agentkit.PermissionLevelWrite {
		return agentInvalid("Permission must be READ or WRITE.")
	}

	defer req.Workspace.LockUnlock()()
	permissions, err := storePermissions(req, true)
	if err != nil {
		return *err
	}
	// Memory store grants are additive. The fake assumes the same for session stores.
	if permissions.grants[grant.Principal] != agentkit.PermissionLevelWrite {
		permissions.grants[grant.Principal] = grant.Permission
	}
	return struct{}{}
}

func revokeAgentPermission(req Request) any {
	var revoke agentkit.RevokeMemoryStorePermissionRequest
	if err := json.Unmarshal(req.Body, &revoke); err != nil {
		return agentInvalid(err.Error())
	}
	if !validAgentPrincipal(revoke.Principal) {
		return agentInvalid("A principal name and type are required.")
	}

	defer req.Workspace.LockUnlock()()
	permissions, err := storePermissions(req, true)
	if err != nil {
		return *err
	}
	delete(permissions.grants, revoke.Principal)
	return struct{}{}
}
