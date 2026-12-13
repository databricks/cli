package testserver

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strconv"

	"github.com/databricks/databricks-sdk-go/service/iam"
)

// The workspace's SCIM service principals: create, get and a list that takes the filters the
// CLI sends, such as displayName eq 'name'.

// scimEqFilter is the one SCIM filter form the list understands: an attribute equal to a quoted
// value.
var scimEqFilter = regexp.MustCompile(`^\s*(\w+)\s+eq\s+(?:'([^']*)'|"([^"]*)")\s*$`)

func addServicePrincipalHandlers(server *Server) {
	server.Handle("POST", "/api/2.0/preview/scim/v2/ServicePrincipals", func(req Request) any {
		return req.Workspace.ServicePrincipalsCreate(req)
	})
	server.Handle("GET", "/api/2.0/preview/scim/v2/ServicePrincipals", func(req Request) any {
		return req.Workspace.ServicePrincipalsList(req)
	})
	server.Handle("GET", "/api/2.0/preview/scim/v2/ServicePrincipals/{id}", func(req Request) any {
		return req.Workspace.ServicePrincipalsGet(req.Vars["id"])
	})
}

func (s *FakeWorkspace) ServicePrincipalsCreate(req Request) Response {
	var sp iam.ServicePrincipal
	if err := json.Unmarshal(req.Body, &sp); err != nil {
		return Response{StatusCode: http.StatusBadRequest, Body: fmt.Sprintf("request parsing error: %s", err)}
	}

	defer s.LockUnlock()()

	sp.Id = strconv.FormatInt(nextID(), 10)
	if sp.ApplicationId == "" {
		sp.ApplicationId = nextUUID()
	}
	if sp.DisplayName == "" {
		sp.DisplayName = sp.ApplicationId
	}
	if s.ServicePrincipals == nil {
		s.ServicePrincipals = map[string]iam.ServicePrincipal{}
	}
	s.ServicePrincipals[sp.Id] = sp
	return Response{Body: sp}
}

func (s *FakeWorkspace) ServicePrincipalsGet(id string) Response {
	defer s.LockUnlock()()

	sp, ok := s.ServicePrincipals[id]
	if !ok {
		return Response{StatusCode: http.StatusNotFound, Body: map[string]string{"detail": fmt.Sprintf("Service principal %s not found", id)}}
	}
	return Response{Body: sp}
}

// ServicePrincipalsList answers a page of the list, in the order of the IDs. SCIM pages start
// at index 1.
func (s *FakeWorkspace) ServicePrincipalsList(req Request) Response {
	query := req.URL.Query()
	match := func(iam.ServicePrincipal) bool { return true }
	if filter := query.Get("filter"); filter != "" {
		m := scimEqFilter.FindStringSubmatch(filter)
		if m == nil {
			return Response{StatusCode: http.StatusBadRequest, Body: map[string]string{"detail": "the test server does not support the filter " + filter}}
		}
		attr, value := m[1], m[2]+m[3]
		switch attr {
		case "displayName":
			match = func(sp iam.ServicePrincipal) bool { return sp.DisplayName == value }
		case "applicationId":
			match = func(sp iam.ServicePrincipal) bool { return sp.ApplicationId == value }
		default:
			return Response{StatusCode: http.StatusBadRequest, Body: map[string]string{"detail": "the test server does not support filtering by " + attr}}
		}
	}

	start := int64(1)
	if v, err := strconv.ParseInt(query.Get("startIndex"), 10, 64); err == nil && v > 0 {
		start = v
	}
	count := int64(10000)
	if v, err := strconv.ParseInt(query.Get("count"), 10, 64); err == nil && v > 0 {
		count = v
	}

	defer s.LockUnlock()()

	var matches []iam.ServicePrincipal
	for _, id := range slices.Sorted(maps.Keys(s.ServicePrincipals)) {
		if sp := s.ServicePrincipals[id]; match(sp) {
			matches = append(matches, sp)
		}
	}
	var page []iam.ServicePrincipal
	if start <= int64(len(matches)) {
		page = matches[start-1 : min(int64(len(matches)), start-1+count)]
	}
	return Response{Body: iam.ListServicePrincipalResponse{
		Resources:    page,
		StartIndex:   start,
		ItemsPerPage: int64(len(page)),
		TotalResults: int64(len(matches)),
	}}
}
