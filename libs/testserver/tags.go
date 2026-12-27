package testserver

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	sdktime "github.com/databricks/databricks-sdk-go/common/types/time"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/databricks/databricks-sdk-go/service/tags"
)

func createTagPolicy(req Request) any {
	var policy tags.TagPolicy
	if err := json.Unmarshal(req.Body, &policy); err != nil {
		return invalidParameter(err.Error())
	}
	if policy.TagKey == "" {
		return invalidParameter("A tag policy requires a tag key.")
	}
	seen := make(map[string]bool)
	for _, value := range policy.Values {
		if value.Name == "" || seen[value.Name] {
			return invalidParameter("Tag values must be nonempty and unique.")
		}
		seen[value.Name] = true
	}

	s := req.Workspace
	defer s.LockUnlock()()

	if _, exists := s.tagPolicies[policy.TagKey]; exists {
		return apiError(http.StatusConflict, "RESOURCE_ALREADY_EXISTS",
			"Tag policy already exists: "+policy.TagKey)
	}
	policy.Id = req.Workspace.nextUUID()
	policy.CreateTime = req.Workspace.nextTimestamp()
	policy.UpdateTime = policy.CreateTime
	s.tagPolicies[policy.TagKey] = policy
	return policy
}

func tagPolicyByKey(req Request) any {
	s := req.Workspace
	defer s.LockUnlock()()

	key := req.Vars["key"]
	policy, ok := s.tagPolicies[key]
	if !ok {
		return apiError(http.StatusNotFound, "NOT_FOUND", "Tag policy not found: "+key)
	}
	if req.Method == http.MethodDelete {
		delete(s.tagPolicies, key)
		return Response{}
	}
	return policy
}

func listTagPolicies(req Request) any {
	s := req.Workspace
	defer s.LockUnlock()()

	policies := listChildren(s.tagPolicies, "")
	page, next, invalid := pageByOffset(req, policies, "page_size")
	if invalid != nil {
		return *invalid
	}
	return tags.ListTagPoliciesResponse{TagPolicies: page, NextPageToken: next}
}

// A governed key with no allowed values can only be assigned without a value.
func (s *FakeWorkspace) validTag(key, value string) bool {
	if key == "" {
		return false
	}
	policy, governed := s.tagPolicies[key]
	if !governed {
		return true
	}
	if len(policy.Values) == 0 {
		return value == ""
	}
	return slices.ContainsFunc(policy.Values, func(v tags.Value) bool {
		return v.Name == value
	})
}

func tagConflict(key string) Response {
	return apiError(http.StatusConflict, "RESOURCE_ALREADY_EXISTS",
		"Tag already assigned: "+key)
}

func tagByKey[T any](req Request, assignments map[string]T, prefix string) any {
	key := req.Vars["key"]
	assignment, ok := assignments[prefix+key]
	if !ok {
		return apiError(http.StatusNotFound, "NOT_FOUND", "Tag not assigned: "+key)
	}
	if req.Method == http.MethodDelete {
		delete(assignments, prefix+key)
		return Response{}
	}
	return assignment
}

// Tag assignments name their UC type in the plural, such as "model-services".
func entityKind(entityType string) string {
	singular := strings.TrimSuffix(entityType, "s")
	return strings.ReplaceAll(strings.ToUpper(singular), "-", "_")
}

func entityTags(req Request) map[string]catalog.EntityTagAssignment {
	key := grantsKey(entityKind(req.Vars["type"]), req.Vars["entity"])
	return valueOrZero(req.Workspace.ucMetadata[key]).tags
}

func createEntityTag(req Request) any {
	var tag catalog.EntityTagAssignment
	if err := json.Unmarshal(req.Body, &tag); err != nil {
		return invalidParameter(err.Error())
	}
	s := req.Workspace
	defer s.LockUnlock()()

	if tag.EntityType == "" || tag.EntityName == "" {
		return invalidParameter("An entity type and name are required.")
	}
	kind := entityKind(tag.EntityType)
	missing := s.checkSecurable(catalog.SecurableType(kind), tag.EntityName)
	if missing != nil {
		return *missing
	}
	if !s.validTag(tag.TagKey, tag.TagValue) {
		return invalidParameter("Invalid tag key or value: " + tag.TagKey)
	}
	assignments := s.metadataForWrite(grantsKey(kind, tag.EntityName)).tags
	if _, exists := assignments[tag.TagKey]; exists {
		return tagConflict(tag.TagKey)
	}
	now := time.UnixMilli(req.nowMilli()).UTC()
	tag.UpdateTime = sdktime.New(now)
	tag.UpdatedBy = s.CurrentUser().UserName
	assignments[tag.TagKey] = tag
	return tag
}

func entityTagByKey(req Request) any {
	s := req.Workspace
	defer s.LockUnlock()()

	return tagByKey(req, entityTags(req), "")
}

func listEntityTags(req Request) any {
	s := req.Workspace
	defer s.LockUnlock()()

	page, next, invalid := pageUC(req, entityTags(req), nil)
	if invalid != nil {
		return *invalid
	}
	return catalog.ListEntityTagAssignmentsResponse{
		TagAssignments: page,
		NextPageToken:  next,
	}
}

func (s *FakeWorkspace) workspaceEntityExists(kind, id string) bool {
	switch kind {
	case "apps":
		_, ok := s.Apps[id]
		return ok
	case "dashboards":
		_, ok := s.Dashboards.ReadStrong(id)
		return ok
	case "geniespaces":
		_, ok := s.GenieSpaces[id]
		return ok
	case "notebooks":
		for _, file := range s.files {
			if file.Info.ObjectType == "NOTEBOOK" &&
				strconv.FormatInt(file.Info.ObjectId, 10) == id {
				return true
			}
		}
	}
	return false
}

func createWorkspaceTag(req Request) any {
	var tag tags.TagAssignment
	if err := json.Unmarshal(req.Body, &tag); err != nil {
		return invalidParameter(err.Error())
	}
	s := req.Workspace
	defer s.LockUnlock()()

	if !s.workspaceEntityExists(tag.EntityType, tag.EntityId) {
		return apiError(http.StatusNotFound, "NOT_FOUND",
			fmt.Sprintf("Workspace entity not found: %s/%s", tag.EntityType, tag.EntityId))
	}
	if !s.validTag(tag.TagKey, tag.TagValue) || strings.ContainsAny(tag.TagKey, ",.:/-=") ||
		tag.TagKey != strings.TrimSpace(tag.TagKey) {
		return invalidParameter("Invalid tag key or value: " + tag.TagKey)
	}
	key := tag.EntityType + "/" + tag.EntityId + "/" + tag.TagKey
	if _, exists := s.workspaceTags[key]; exists {
		return tagConflict(tag.TagKey)
	}
	s.workspaceTags[key] = tag
	return tag
}

func workspaceTagByKey(req Request) any {
	s := req.Workspace
	defer s.LockUnlock()()

	prefix := req.Vars["type"] + "/" + req.Vars["entity"] + "/"
	return tagByKey(req, s.workspaceTags, prefix)
}

func listWorkspaceTags(req Request) any {
	s := req.Workspace
	defer s.LockUnlock()()

	prefix := req.Vars["type"] + "/" + req.Vars["entity"] + "/"
	items := listChildren(s.workspaceTags, prefix)
	page, next, invalid := pageByOffset(req, items, "page_size")
	if invalid != nil {
		return *invalid
	}
	return tags.ListTagAssignmentsResponse{TagAssignments: page, NextPageToken: next}
}
