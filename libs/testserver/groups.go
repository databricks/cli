package testserver

import (
	"maps"
	"slices"
	"strconv"
)

// usersGroupId is the workspace-local users group. Every workspace identity is a member of it,
// so the fake lists it for every caller, as a real workspace does.
const usersGroupId = "1"

// principalOf names the principal a token authenticates. A user, a service principal and a guest
// service principal are separate principals even when they share the workspace and the user ID.
func principalOf(token string) string {
	switch {
	case isGuestToken(token):
		return "guest-service-principal"
	case isServicePrincipalToken(token):
		return "service-principal"
	default:
		return "user"
	}
}

// addMember makes the principal of token a member of group id.
func (s *FakeWorkspace) addMember(token, id string) {
	principal := principalOf(token)
	if s.groupMembers[principal] == nil {
		s.groupMembers[principal] = map[string]bool{}
	}
	s.groupMembers[principal][id] = true
}

// IdentityMeTransitiveParentGroups answers GET /api/2.0/identity/me/transitive-parent-groups
// with the groups the caller's principal belongs to, named as the server names them.
func (s *FakeWorkspace) IdentityMeTransitiveParentGroups(token string) any {
	defer s.LockUnlock()()

	ids := slices.Sorted(maps.Keys(s.groupMembers[principalOf(token)]))
	parents := make([]map[string]any, 0, len(ids)+1)
	parents = append(parents, map[string]any{"group_id": usersGroupId, "group_name": "users"})
	for _, id := range ids {
		if group, ok := s.scimResources("Groups")[id]; ok {
			parents = append(parents, map[string]any{"group_id": id, "group_name": group["displayName"]})
		}
	}
	return map[string]any{"me_transitive_parent_groups": parents}
}

// AddGroups creates a group for each name in member and each name in nonMember in the
// workspace behind token, and makes that identity a member of the groups in member.
func (s *Server) AddGroups(token string, member, nonMember []string) {
	ws := s.getWorkspaceForToken(token)
	defer ws.LockUnlock()()
	for _, name := range slices.Concat(member, nonMember) {
		id := strconv.FormatInt(ws.nextID(), 10)
		ws.scimResources("Groups")[id] = scimResource{"id": id, "displayName": name}
		if slices.Contains(member, name) {
			ws.addMember(token, id)
		}
	}
}
