package testserver

import (
	"maps"
	"slices"

	"github.com/databricks/databricks-sdk-go/service/sql"
)

// The workspace's alerts and queries of the SQL API (/api/2.0/sql/alerts and
// /api/2.0/sql/queries), which alert and query lookups list. Only Assume makes them: the
// alerts a bundle deploys are those of /api/2.0/alerts, a separate API.

func addSqlAlertAndQueryHandlers(server *Server) {
	server.Handle("GET", "/api/2.0/sql/alerts", func(req Request) any {
		return req.Workspace.sqlAlertsList(req)
	})
	server.Handle("GET", "/api/2.0/sql/queries", func(req Request) any {
		return req.Workspace.sqlQueriesList(req)
	})
}

func (s *FakeWorkspace) sqlAlertsList(req Request) Response {
	defer s.LockUnlock()()

	ids := slices.Sorted(maps.Keys(s.SqlAlerts))
	start, end, next, bad := tokenPage(req.URL.Query(), len(ids), "page_size", 20)
	if bad != nil {
		return *bad
	}
	resp := sql.ListAlertsResponse{NextPageToken: next}
	for _, id := range ids[start:end] {
		resp.Results = append(resp.Results, s.SqlAlerts[id])
	}
	return Response{Body: resp}
}

func (s *FakeWorkspace) sqlQueriesList(req Request) Response {
	defer s.LockUnlock()()

	ids := slices.Sorted(maps.Keys(s.SqlQueries))
	start, end, next, bad := tokenPage(req.URL.Query(), len(ids), "page_size", 20)
	if bad != nil {
		return *bad
	}
	resp := sql.ListQueryObjectsResponse{NextPageToken: next}
	for _, id := range ids[start:end] {
		resp.Results = append(resp.Results, s.SqlQueries[id])
	}
	return Response{Body: resp}
}

// addSqlAlert adds an alert called name and returns its ID.
func (s *FakeWorkspace) addSqlAlert(name string) string {
	defer s.LockUnlock()()

	alert := sql.ListAlertsResponseAlert{
		Id:             nextUUID(),
		DisplayName:    name,
		OwnerUserName:  s.CurrentUser().UserName,
		LifecycleState: sql.LifecycleStateActive,
		CreateTime:     nextTimestamp(),
		UpdateTime:     nextTimestamp(),
	}
	if s.SqlAlerts == nil {
		s.SqlAlerts = map[string]sql.ListAlertsResponseAlert{}
	}
	s.SqlAlerts[alert.Id] = alert
	return alert.Id
}

// addSqlQuery adds a query called name and returns its ID.
func (s *FakeWorkspace) addSqlQuery(name string) string {
	defer s.LockUnlock()()

	query := sql.ListQueryObjectsResponseQuery{
		Id:             nextUUID(),
		DisplayName:    name,
		OwnerUserName:  s.CurrentUser().UserName,
		LifecycleState: sql.LifecycleStateActive,
		CreateTime:     nextTimestamp(),
		UpdateTime:     nextTimestamp(),
	}
	if s.SqlQueries == nil {
		s.SqlQueries = map[string]sql.ListQueryObjectsResponseQuery{}
	}
	s.SqlQueries[query.Id] = query
	return query.Id
}
