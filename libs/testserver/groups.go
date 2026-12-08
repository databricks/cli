package testserver

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/databricks/databricks-sdk-go/service/iam"
)

func (s *FakeWorkspace) GroupsList(req Request) Response {
	defer s.LockUnlock()()

	filter := req.URL.Query().Get("filter")
	var displayName string
	if filter != "" {
		quoted, ok := strings.CutPrefix(filter, "displayName eq ")
		if !ok || json.Unmarshal([]byte(quoted), &displayName) != nil {
			return Response{StatusCode: 400, Body: map[string]string{"detail": "Unsupported group filter", "scimType": "invalidFilter"}}
		}
	}
	groups := make([]iam.Group, 0, len(s.Groups))
	for _, group := range s.Groups {
		if filter == "" || group.DisplayName == displayName {
			groups = append(groups, group)
		}
	}
	slices.SortFunc(groups, func(left, right iam.Group) int { return strings.Compare(left.Id, right.Id) })
	startIndex := 1
	if raw := req.URL.Query().Get("startIndex"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 {
			return Response{StatusCode: 400, Body: map[string]string{"detail": "Invalid startIndex", "scimType": "invalidValue"}}
		}
		startIndex = parsed
	}
	count := len(groups)
	if raw := req.URL.Query().Get("count"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 0 {
			return Response{StatusCode: 400, Body: map[string]string{"detail": "Invalid count", "scimType": "invalidValue"}}
		}
		count = parsed
	}
	start := min(startIndex-1, len(groups))
	end := start + min(count, len(groups)-start)
	return Response{Body: iam.ListGroupsResponse{Resources: groups[start:end], TotalResults: int64(len(groups)), ItemsPerPage: int64(end - start), StartIndex: int64(startIndex)}}
}

func (s *FakeWorkspace) GroupsCreate(req Request) Response {
	defer s.LockUnlock()()

	var request iam.Group
	if err := json.Unmarshal(req.Body, &request); err != nil {
		return Response{
			Body:       fmt.Sprintf("internal error: %s", err),
			StatusCode: 500,
		}
	}

	// Generate an ID for the group
	groupId := strconv.FormatInt(nextID(), 10)

	group := iam.Group{
		Id:          groupId,
		DisplayName: request.DisplayName,
	}

	if s.Groups == nil {
		s.Groups = make(map[string]iam.Group)
	}

	s.Groups[groupId] = group

	return Response{
		Body: group,
	}
}
