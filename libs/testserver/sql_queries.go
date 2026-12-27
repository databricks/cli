package testserver

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"

	"github.com/databricks/databricks-sdk-go/service/sql"
)

// Queries and SQL alerts resolve conflicts within their parent folder.
func sqlDisplayName(
	name string, resolve bool, taken map[string]bool,
) (string, *Response) {
	if !taken[name] {
		return name, nil
	}
	if !resolve {
		resp := apiError(http.StatusConflict, "RESOURCE_ALREADY_EXISTS",
			fmt.Sprintf("Display name %q already exists.", name))
		return "", &resp
	}
	for i := 1; ; i++ {
		candidate := fmt.Sprintf("%s (%d)", name, i)
		if !taken[candidate] {
			return candidate, nil
		}
	}
}

func createQuery(req Request) any {
	var body sql.CreateQueryRequest
	if err := json.Unmarshal(req.Body, &body); err != nil {
		return invalidParameter(err.Error())
	}
	q := body.Query
	if q == nil || q.DisplayName == "" || q.QueryText == "" {
		return invalidParameter("A query requires a display name and query text.")
	}

	s := req.Workspace
	defer s.LockUnlock()()

	if _, ok := s.SqlWarehouses[q.WarehouseId]; q.WarehouseId != "" && !ok {
		return apiError(http.StatusNotFound, "NOT_FOUND", "Warehouse not found.")
	}
	taken := make(map[string]bool)
	for _, other := range s.sqlQueries {
		if other.ParentPath == q.ParentPath &&
			other.LifecycleState == sql.LifecycleStateActive {
			taken[other.DisplayName] = true
		}
	}
	name, conflict := sqlDisplayName(q.DisplayName, body.AutoResolveDisplayName, taken)
	if conflict != nil {
		return *conflict
	}
	now := req.Workspace.nextTimestamp()
	query := sql.Query{
		Id:                   req.Workspace.nextUUID(),
		CreateTime:           now,
		UpdateTime:           now,
		OwnerUserName:        s.CurrentUser().UserName,
		LastModifierUserName: s.CurrentUser().UserName,
		LifecycleState:       sql.LifecycleStateActive,
		DisplayName:          name,
		QueryText:            q.QueryText,
		ParentPath:           q.ParentPath,
		WarehouseId:          q.WarehouseId,
		ApplyAutoLimit:       q.ApplyAutoLimit,
		Catalog:              q.Catalog,
		Description:          q.Description,
		Parameters:           q.Parameters,
		RunAsMode:            q.RunAsMode,
		Schema:               q.Schema,
		Tags:                 q.Tags,
		ForceSendFields:      q.ForceSendFields,
	}
	s.sqlQueries[query.Id] = query
	return query
}

func queryNotFound(id string) Response {
	return apiError(http.StatusNotFound, "NOT_FOUND", "Query not found: "+id)
}

func queryByID(req Request) any {
	s := req.Workspace
	defer s.LockUnlock()()

	id := req.Vars["id"]
	q, ok := s.sqlQueries[id]
	if !ok {
		return queryNotFound(id)
	}
	if req.Method == http.MethodDelete {
		q.LifecycleState = sql.LifecycleStateTrashed
		q.UpdateTime = req.Workspace.nextTimestamp()
		s.sqlQueries[id] = q
		return Response{}
	}
	return q
}

func createVisualization(req Request) any {
	var body sql.CreateVisualizationRequest
	if err := json.Unmarshal(req.Body, &body); err != nil {
		return invalidParameter(err.Error())
	}
	v := body.Visualization
	if v == nil || v.QueryId == "" || v.Type == "" {
		return invalidParameter("A visualization requires a query ID and type.")
	}
	s := req.Workspace
	defer s.LockUnlock()()

	if s.sqlQueries[v.QueryId].LifecycleState != sql.LifecycleStateActive {
		return queryNotFound(v.QueryId)
	}
	now := req.Workspace.nextTimestamp()
	vis := sql.Visualization{
		Id:                  req.Workspace.nextUUID(),
		CreateTime:          now,
		UpdateTime:          now,
		DisplayName:         v.DisplayName,
		QueryId:             v.QueryId,
		Type:                v.Type,
		SerializedOptions:   v.SerializedOptions,
		SerializedQueryPlan: v.SerializedQueryPlan,
	}
	s.queryVisualizations[v.QueryId] = append(s.queryVisualizations[v.QueryId], vis)
	return vis
}

func listVisualizations(req Request) any {
	s := req.Workspace
	defer s.LockUnlock()()

	id := req.Vars["id"]
	if s.sqlQueries[id].LifecycleState != sql.LifecycleStateActive {
		return queryNotFound(id)
	}
	page, next, invalid := pageByOffset(req, s.queryVisualizations[id], "page_size")
	if invalid != nil {
		return *invalid
	}
	return sql.ListVisualizationsForQueryResponse{Results: page, NextPageToken: next}
}

func createSQLAlert(req Request) any {
	var body sql.CreateAlertRequest
	if err := json.Unmarshal(req.Body, &body); err != nil {
		return invalidParameter(err.Error())
	}
	a := body.Alert
	if a == nil || a.DisplayName == "" || a.QueryId == "" || a.Condition == nil {
		return invalidParameter("An alert requires a display name, query ID and condition.")
	}

	s := req.Workspace
	defer s.LockUnlock()()

	if s.sqlQueries[a.QueryId].LifecycleState != sql.LifecycleStateActive {
		return queryNotFound(a.QueryId)
	}
	taken := make(map[string]bool)
	for _, other := range s.sqlAlerts {
		if other.ParentPath == a.ParentPath &&
			other.LifecycleState == sql.LifecycleStateActive {
			taken[other.DisplayName] = true
		}
	}
	name, conflict := sqlDisplayName(a.DisplayName, body.AutoResolveDisplayName, taken)
	if conflict != nil {
		return *conflict
	}
	now := req.Workspace.nextTimestamp()
	// The API defaults notify_on_ok to true. ForceSendFields records an explicit false.
	notifyOnOK := a.NotifyOnOk || !slices.Contains(a.ForceSendFields, "NotifyOnOk")
	alert := sql.Alert{
		Id:                 req.Workspace.nextUUID(),
		DisplayName:        name,
		QueryId:            a.QueryId,
		Condition:          a.Condition,
		ParentPath:         a.ParentPath,
		CustomBody:         a.CustomBody,
		CustomSubject:      a.CustomSubject,
		NotifyOnOk:         notifyOnOK,
		SecondsToRetrigger: a.SecondsToRetrigger,
		ForceSendFields:    a.ForceSendFields,
		LifecycleState:     sql.LifecycleStateActive,
		OwnerUserName:      s.CurrentUser().UserName,
		State:              sql.AlertStateUnknown,
		CreateTime:         now,
		UpdateTime:         now,
	}
	s.sqlAlerts[alert.Id] = alert
	return alert
}

func sqlAlertByID(req Request) any {
	s := req.Workspace
	defer s.LockUnlock()()

	id := req.Vars["id"]
	alert, ok := s.sqlAlerts[id]
	if !ok {
		return apiError(http.StatusNotFound, "NOT_FOUND", "Alert not found: "+id)
	}
	if req.Method == http.MethodDelete {
		alert.LifecycleState = sql.LifecycleStateTrashed
		alert.UpdateTime = req.Workspace.nextTimestamp()
		s.sqlAlerts[id] = alert
		return Response{}
	}
	return alert
}

func listSQLAlerts(req Request) any {
	s := req.Workspace
	defer s.LockUnlock()()

	alerts := listChildren(s.sqlAlerts, "")
	alerts = slices.DeleteFunc(alerts, func(alert sql.Alert) bool {
		return alert.LifecycleState == sql.LifecycleStateTrashed
	})
	page, next, invalid := pageByOffset(req, alerts, "page_size")
	if invalid != nil {
		return *invalid
	}
	// The list item omits the parent path of the single-alert response.
	result := sql.ListAlertsResponse{NextPageToken: next}
	if err := jsonConvert(page, &result.Results); err != nil {
		return apiError(http.StatusInternalServerError, "INTERNAL_ERROR", err.Error())
	}
	return result
}
