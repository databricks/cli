package testserver

import (
	"fmt"
	"maps"
	"net/http"
	"slices"

	"github.com/databricks/databricks-sdk-go/service/iam"
)

// CheckPolicy answers whether the caller may act on a resource. The primary identity is
// treated as an admin, which is permitted everything, and an as-test-sp guest nothing.
func (s *FakeWorkspace) CheckPolicy(req Request) Response {
	query := req.URL.Query()
	for _, name := range []string{"permission", "resource"} {
		if query.Get(name) == "" {
			return Response{
				StatusCode: http.StatusBadRequest,
				Body: map[string]string{
					"error_code": "INVALID_PARAMETER_VALUE",
					"message":    "Missing required field: " + name,
				},
			}
		}
	}
	return Response{
		Body: iam.CheckPolicyResponse{
			ConsistencyToken: iam.ConsistencyToken{Value: query.Get("consistency_token.value")},
			IsPermitted:      !isGuestToken(req.Token),
			ForceSendFields:  []string{"IsPermitted"},
		},
	}
}

func restrictedSharingGroupNotFound(id string) Response {
	return Response{
		StatusCode: http.StatusNotFound,
		Body: map[string]string{
			"error_code": "RESOURCE_DOES_NOT_EXIST",
			"message":    fmt.Sprintf("Restricted sharing group %s does not exist.", id),
		},
	}
}

// RestrictedSharingGroupCreate restricts the group that the request's
// restricted_sharing_group_id names, which must be a group of the workspace's SCIM API,
// since the test server has no account. The request body has no fields that the client sets.
func (s *FakeWorkspace) RestrictedSharingGroupCreate(req Request) Response {
	defer s.LockUnlock()()

	id := req.URL.Query().Get("restricted_sharing_group_id")
	group, ok := s.scimResources("Groups")[id]
	if !ok {
		return Response{
			StatusCode: http.StatusNotFound,
			Body: map[string]string{
				"error_code": "RESOURCE_DOES_NOT_EXIST",
				"message":    fmt.Sprintf("Group %s does not exist.", id),
			},
		}
	}
	if s.RestrictedSharingGroups[id] {
		return Response{
			StatusCode: http.StatusConflict,
			Body: map[string]string{
				"error_code": "RESOURCE_ALREADY_EXISTS",
				"message":    fmt.Sprintf("Restricted sharing group %s already exists.", id),
			},
		}
	}

	s.RestrictedSharingGroups[id] = true
	return Response{Body: restrictedSharingGroup(id, group)}
}

// restrictedSharingGroup is the restricted sharing group of a group, with the group's
// current display name.
func restrictedSharingGroup(id string, group scimResource) iam.RestrictedSharingGroup {
	displayName, _ := group["displayName"].(string)
	return iam.RestrictedSharingGroup{
		GroupDisplayName:         displayName,
		Name:                     "restricted-sharing-groups/" + id,
		RestrictedSharingGroupId: id,
	}
}

// restrictedGroup returns the group of a restricted sharing group, which exists while the
// group is restricted and not deleted. Call with s.mu held.
func (s *FakeWorkspace) restrictedGroup(id string) (scimResource, bool) {
	group, ok := s.scimResources("Groups")[id]
	return group, ok && s.RestrictedSharingGroups[id]
}

func (s *FakeWorkspace) RestrictedSharingGroupGet(req Request) Response {
	defer s.LockUnlock()()

	id := req.Vars["id"]
	group, ok := s.restrictedGroup(id)
	if !ok {
		return restrictedSharingGroupNotFound(id)
	}
	return Response{Body: restrictedSharingGroup(id, group)}
}

// RestrictedSharingGroupList pages through the restricted sharing groups in the order of
// their IDs. Like the API, it leaves out those whose group was deleted.
func (s *FakeWorkspace) RestrictedSharingGroupList(req Request) Response {
	defer s.LockUnlock()()

	var restricted []iam.RestrictedSharingGroup
	for _, id := range slices.Sorted(maps.Keys(s.RestrictedSharingGroups)) {
		if group, ok := s.restrictedGroup(id); ok {
			restricted = append(restricted, restrictedSharingGroup(id, group))
		}
	}

	page, nextPageToken, invalid := pageByOffset(req, restricted, "page_size")
	if invalid != nil {
		return *invalid
	}
	return Response{
		Body: iam.ListRestrictedSharingGroupsResponse{
			RestrictedSharingGroups: page,
			NextPageToken:           nextPageToken,
		},
	}
}

func (s *FakeWorkspace) RestrictedSharingGroupDelete(req Request) Response {
	defer s.LockUnlock()()

	id := req.Vars["id"]
	if _, ok := s.restrictedGroup(id); !ok {
		return restrictedSharingGroupNotFound(id)
	}
	delete(s.RestrictedSharingGroups, id)
	return Response{}
}
