package testserver

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"

	"github.com/databricks/databricks-sdk-go/service/iam"
)

func (s *FakeWorkspace) AccountGroupsCreate(req Request) Response {
	defer s.LockUnlock()()

	var group iam.AccountGroup
	if err := json.Unmarshal(req.Body, &group); err != nil {
		return invalidParameterValue(err.Error())
	}
	group.Id = strconv.FormatInt(nextID(), 10)
	s.AccountGroups[group.Id] = group
	return Response{Body: group}
}

// AccountGroupsList pages the groups in the order of their IDs, which is the order they
// were created in. As SCIM says (RFC 7644, section 3.4.2.4), startIndex is the 1-based
// position of a page's first group, where a value below 1 means 1, and count is the
// page's size, where a negative value means 0. A page without count holds every group
// from startIndex on.
func (s *FakeWorkspace) AccountGroupsList(req Request) Response {
	defer s.LockUnlock()()

	ids := slices.Sorted(maps.Keys(s.AccountGroups))
	query := req.URL.Query()
	startIndex, invalid := scimQueryInt(query.Get("startIndex"), "startIndex", 1)
	if invalid != nil {
		return *invalid
	}
	count, invalid := scimQueryInt(query.Get("count"), "count", len(ids))
	if invalid != nil {
		return *invalid
	}
	startIndex = max(startIndex, 1)
	count = max(count, 0)

	start := min(startIndex-1, len(ids))
	end := start + min(count, len(ids)-start)
	resp := iam.ListAccountGroupsResponse{
		StartIndex:   int64(startIndex),
		ItemsPerPage: int64(end - start),
		TotalResults: int64(len(ids)),
	}
	for _, id := range ids[start:end] {
		resp.Resources = append(resp.Resources, s.AccountGroups[id])
	}
	return Response{Body: resp}
}

// scimQueryInt parses the integer of a SCIM list parameter, which is def when the query
// leaves it out.
func scimQueryInt(value, name string, def int) (int, *Response) {
	if value == "" {
		return def, nil
	}
	n, err := strconv.Atoi(value)
	if err != nil {
		resp := invalidParameterValue(fmt.Sprintf("Invalid %s: %q", name, value))
		return 0, &resp
	}
	return n, nil
}

func invalidParameterValue(message string) Response {
	return Response{
		StatusCode: http.StatusBadRequest,
		Body: map[string]string{
			"error_code": "INVALID_PARAMETER_VALUE",
			"message":    message,
		},
	}
}
