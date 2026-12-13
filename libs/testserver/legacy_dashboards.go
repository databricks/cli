package testserver

import (
	"maps"
	"net/http"
	"slices"
	"strconv"

	"github.com/databricks/databricks-sdk-go/service/sql"
)

// The workspace's legacy SQL dashboards (/api/2.0/preview/sql/dashboards), which a dashboard
// lookup lists: get and a paged list. The API makes no new ones, so only Assume adds them. The
// AI/BI dashboards are a separate API.

// LegacyDashboard is what the workspace keeps of a legacy dashboard. sql.Dashboard also holds
// widgets, whose fields of interface type the saved world cannot hold.
type LegacyDashboard struct {
	Id   string `json:"id"`
	Name string `json:"name"`
}

func (d LegacyDashboard) toSdk() sql.Dashboard {
	return sql.Dashboard{Id: d.Id, Name: d.Name}
}

func addLegacyDashboardHandlers(server *Server) {
	server.Handle("GET", "/api/2.0/preview/sql/dashboards", func(req Request) any {
		return req.Workspace.LegacyDashboardsList(req)
	})
	server.Handle("GET", "/api/2.0/preview/sql/dashboards/{id}", func(req Request) any {
		return req.Workspace.LegacyDashboardsGet(req.Vars["id"])
	})
}

// addLegacyDashboard adds a legacy dashboard called name and returns its ID.
func (s *FakeWorkspace) addLegacyDashboard(name string) string {
	defer s.LockUnlock()()

	dashboard := LegacyDashboard{Id: nextUUID(), Name: name}
	if s.LegacyDashboards == nil {
		s.LegacyDashboards = map[string]LegacyDashboard{}
	}
	s.LegacyDashboards[dashboard.Id] = dashboard
	return dashboard.Id
}

func (s *FakeWorkspace) LegacyDashboardsGet(id string) Response {
	defer s.LockUnlock()()

	dashboard, ok := s.LegacyDashboards[id]
	if !ok {
		return Response{StatusCode: http.StatusNotFound, Body: map[string]string{"message": "Dashboard not found"}}
	}
	return Response{Body: dashboard.toSdk()}
}

// LegacyDashboardsList answers a page of the list, in the order of the IDs. Pages start at 1;
// one past the end is empty. It does not search or order, and says so.
func (s *FakeWorkspace) LegacyDashboardsList(req Request) Response {
	query := req.URL.Query()
	if bad := unsupportedParam(query, "dashboards", "q", "order"); bad != nil {
		return *bad
	}
	page := 1
	if v, err := strconv.Atoi(query.Get("page")); err == nil && v > 0 {
		page = v
	}
	size := 25
	if v, err := strconv.Atoi(query.Get("page_size")); err == nil && v > 0 {
		size = v
	}

	defer s.LockUnlock()()

	ids := slices.Sorted(maps.Keys(s.LegacyDashboards))
	start := min((page-1)*size, len(ids))
	resp := sql.ListResponse{Count: len(ids), Page: page, PageSize: size}
	for _, id := range ids[start:min(start+size, len(ids))] {
		resp.Results = append(resp.Results, s.LegacyDashboards[id].toSdk())
	}
	return Response{Body: resp}
}
