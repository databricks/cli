package testserver

import (
	"net/url"
	"slices"
	"testing"

	"github.com/databricks/databricks-sdk-go/service/pipelines"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func createTestPipeline(t *testing.T, workspace *FakeWorkspace, name string) string {
	createReq := Request{
		Body: []byte(`{
			"name": "` + name + `",
			"storage": "dbfs:/pipelines/test-pipeline"
		}`),
	}

	createResponse := workspace.PipelineCreate(createReq)
	// StatusCode 0 gets converted to 200 by normalizeResponse in the server
	require.Equal(t, 0, createResponse.StatusCode)

	createPipelineResponse, ok := createResponse.Body.(pipelines.CreatePipelineResponse)
	require.True(t, ok)
	return createPipelineResponse.PipelineId
}

func TestPipelineCreate_RejectsDottedTargetSchemaName(t *testing.T) {
	workspace := NewFakeWorkspace("http://test", "dbapi123")

	response := workspace.PipelineCreate(Request{
		Body: []byte(`{"name": "p", "catalog": "main", "target": "main.test_schema"}`),
	})
	assert.Equal(t, 400, response.StatusCode)

	body, ok := response.Body.(map[string]string)
	require.True(t, ok)
	assert.Equal(t, "INVALID_PARAMETER_VALUE", body["error_code"])
	assert.Contains(t, body["message"], `target_schema_name "main.test_schema"`)
}

func TestPipelineCreate_AllowsSingleSegmentTargetSchemaName(t *testing.T) {
	workspace := NewFakeWorkspace("http://test", "dbapi123")

	response := workspace.PipelineCreate(Request{
		Body: []byte(`{"name": "p", "catalog": "main", "target": "test_schema"}`),
	})
	assert.Equal(t, 0, response.StatusCode)
}

func TestPipelineStartUpdate_HandlesNonExistentPipeline(t *testing.T) {
	workspace := NewFakeWorkspace("http://test", "dbapi123")

	response := workspace.PipelineStartUpdate(Request{Body: []byte(`{}`)}, "non-existent-pipeline")
	assert.Equal(t, 404, response.StatusCode)
	assert.Contains(t, response.Body.(map[string]string)["message"], "The specified pipeline non-existent-pipeline was not found")
}

func TestPipelineGetUpdate_HandlesNonExistent(t *testing.T) {
	workspace := NewFakeWorkspace("http://test", "dbapi123")

	response := workspace.PipelineGetUpdate("non-existent-pipeline", "some-update-id")
	assert.Equal(t, 404, response.StatusCode)

	pipelineId := createTestPipeline(t, workspace, "Test Pipeline")

	response = workspace.PipelineGetUpdate(pipelineId, "non-existent-update")
	assert.Equal(t, 404, response.StatusCode)
	assert.Contains(t, response.Body.(map[string]string)["message"], "The specified update non-existent-update was not found")

	other := workspace.PipelineCreate(Request{Body: []byte(`{"name": "other"}`)})
	require.Zero(t, other.StatusCode)
	otherPipelineId := other.Body.(pipelines.CreatePipelineResponse).PipelineId
	started := workspace.PipelineStartUpdate(Request{Body: []byte(`{}`)}, pipelineId)
	require.Zero(t, started.StatusCode)
	updateId := started.Body.(pipelines.StartUpdateResponse).UpdateId

	response = workspace.PipelineGetUpdate(otherPipelineId, updateId)
	require.Equal(t, 404, response.StatusCode)
	assert.Equal(t, "The specified update "+updateId+" was not found.", response.Body.(map[string]string)["message"])
}

func TestPipelineStop_AfterUpdate(t *testing.T) {
	workspace := NewFakeWorkspace("http://test", "dbapi123")

	pipelineId := createTestPipeline(t, workspace, "Test Pipeline")

	startResponse := workspace.PipelineStartUpdate(Request{Body: []byte(`{}`)}, pipelineId)
	assert.Equal(t, 0, startResponse.StatusCode)

	stopResponse := workspace.PipelineStop(pipelineId)
	assert.Equal(t, 0, stopResponse.StatusCode)

	stopBody, ok := stopResponse.Body.(pipelines.GetPipelineResponse)
	require.True(t, ok)
	assert.Equal(t, pipelineId, stopBody.PipelineId)
	assert.Equal(t, pipelines.PipelineStateIdle, stopBody.State)
}

func TestPipelineGetUpdatePreservesRefreshSelections(t *testing.T) {
	workspace := NewFakeWorkspace("http://workspace.test", "dbapi123")
	pipelineId := createTestPipeline(t, workspace, "Test Pipeline")
	tests := []struct {
		name string
		body string
		want pipelines.UpdateInfo
	}{
		{
			name: "file selections",
			body: `{"refresh_selection_by_path":["/Workspace/src/orders.py","/Workspace/src/returns.py"],"full_refresh_selection_by_path":["/Workspace/src/customers.sql"]}`,
			want: pipelines.UpdateInfo{
				RefreshSelectionByPath:     []string{"/Workspace/src/orders.py", "/Workspace/src/returns.py"},
				FullRefreshSelectionByPath: []string{"/Workspace/src/customers.sql"},
			},
		},
		{
			name: "table selections",
			body: `{"refresh_selection":["orders"],"full_refresh_selection":["customers"]}`,
			want: pipelines.UpdateInfo{
				RefreshSelection:     []string{"orders"},
				FullRefreshSelection: []string{"customers"},
			},
		},
	}
	for i := range tests {
		response := workspace.PipelineStartUpdate(Request{Body: []byte(tests[i].body)}, pipelineId)
		require.Zero(t, response.StatusCode)
		tests[i].want.PipelineId = pipelineId
		tests[i].want.UpdateId = response.Body.(pipelines.StartUpdateResponse).UpdateId
		tests[i].want.State = pipelines.UpdateInfoStateCompleted
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			response := workspace.PipelineGetUpdate(pipelineId, tt.want.UpdateId)
			require.Zero(t, response.StatusCode)
			assert.Equal(t, &tt.want, response.Body.(pipelines.GetUpdateResponse).Update)
		})
	}
}

func listPipelineEvents(workspace *FakeWorkspace, pipelineId string, query url.Values) Response {
	return workspace.PipelineEvents(Request{URL: &url.URL{RawQuery: query.Encode()}}, pipelineId)
}

func TestPipelineEventsLogsEachUpdate(t *testing.T) {
	workspace := NewFakeWorkspace("http://workspace.test", "dbapi123")
	pipelineId := createTestPipeline(t, workspace, "Test Pipeline")

	response := listPipelineEvents(workspace, pipelineId, nil)
	require.Zero(t, response.StatusCode)
	assert.Equal(t, []pipelines.PipelineEvent{}, response.Body.(map[string]any)["events"])

	var updateIds []string
	for _, body := range []string{`{}`, `{"cause": "USER_ACTION"}`} {
		response := workspace.PipelineStartUpdate(Request{Body: []byte(body)}, pipelineId)
		require.Zero(t, response.StatusCode)
		updateIds = append(updateIds, response.Body.(pipelines.StartUpdateResponse).UpdateId)
	}

	response = listPipelineEvents(workspace, pipelineId, nil)
	require.Zero(t, response.StatusCode)
	events := response.Body.(map[string]any)["events"].([]pipelines.PipelineEvent)
	require.Len(t, events, 2)
	assert.Equal(t, "create_update", events[0].EventType)
	assert.Equal(t, &pipelines.Origin{PipelineId: pipelineId, UpdateId: updateIds[1]}, events[0].Origin)
	assert.Equal(t, "Update "+updateIds[1]+" started by USER_ACTION.", events[0].Message)
	assert.Equal(t, "Update "+updateIds[0]+" started by API_CALL.", events[1].Message)
	assert.NotEqual(t, events[0].Id, events[1].Id)
}

func TestPipelineEventsQuery(t *testing.T) {
	workspace := NewFakeWorkspace("http://workspace.test", "dbapi123")
	pipelineId := createTestPipeline(t, workspace, "Test Pipeline")
	var updateIds []string
	for range 2 {
		response := workspace.PipelineStartUpdate(Request{Body: []byte(`{}`)}, pipelineId)
		require.Zero(t, response.StatusCode)
		updateIds = append(updateIds, response.Body.(pipelines.StartUpdateResponse).UpdateId)
	}
	firstTimestamp := workspace.PipelineEventLog[pipelineId][0].Timestamp
	const infoAscToken = "filter=level%3D%27INFO%27&offset=1&order_by=timestamp+asc"

	tests := []struct {
		name          string
		query         url.Values
		wantUpdateIds []string
		wantNextToken string
		wantStatus    int
		wantMessage   string
	}{
		{
			name:          "no query lists the most recent first",
			wantUpdateIds: []string{updateIds[1], updateIds[0]},
		},
		{
			name:  "a level that no event has",
			query: url.Values{"filter": {"level='ERROR'"}},
		},
		{
			name:          "terms joined by AND, with = and in",
			query:         url.Values{"filter": {"update_id = '" + updateIds[0] + "' AND level in ('INFO', 'WARN')"}},
			wantUpdateIds: []string{updateIds[0]},
		},
		{
			name:          "a timestamp after the first event",
			query:         url.Values{"filter": {"timestamp > '" + firstTimestamp + "'"}},
			wantUpdateIds: []string{updateIds[1]},
		},
		{
			name:          "order_by timestamp asc lists the oldest first",
			query:         url.Values{"order_by": {"timestamp asc"}},
			wantUpdateIds: []string{updateIds[0], updateIds[1]},
		},
		{
			name:          "max_results pages the events",
			query:         url.Values{"max_results": {"1"}},
			wantUpdateIds: []string{updateIds[1]},
			wantNextToken: "offset=1",
		},
		{
			name:          "the next page",
			query:         url.Values{"max_results": {"1"}, "page_token": {"offset=1"}},
			wantUpdateIds: []string{updateIds[0]},
		},
		{
			name: "the next page's token carries the filter and order_by",
			query: url.Values{
				"filter":      {"level='INFO'"},
				"order_by":    {"timestamp asc"},
				"max_results": {"1"},
			},
			wantUpdateIds: []string{updateIds[0]},
			wantNextToken: infoAscToken,
		},
		{
			name: "the next page repeats the filter and order_by",
			query: url.Values{
				"page_token": {infoAscToken},
				"filter":     {"level='INFO'"},
				"order_by":   {"timestamp asc"},
			},
			wantUpdateIds: []string{updateIds[1]},
		},
		{
			name: "the next page changes the filter",
			query: url.Values{
				"page_token": {infoAscToken},
				"filter":     {"level='ERROR'"},
			},
			wantStatus: 400,
			wantMessage: "When providing a page token and a filter, " +
				"the filter must match the filter represented by the page token.",
		},
		{
			name: "the next page changes order_by",
			query: url.Values{
				"page_token": {infoAscToken},
				"order_by":   {"timestamp desc"},
			},
			wantStatus: 400,
			wantMessage: "page_token is mutually exclusive with all fields " +
				"in this request except max_results",
		},
		{
			name: "a page reads its order_by from the token",
			query: url.Values{
				"page_token": {url.Values{"offset": {"1"}, "order_by": {"timestamp asc"}}.Encode()},
			},
			wantUpdateIds: []string{updateIds[1]},
		},
		{
			name: "a page reads its filter from the token",
			query: url.Values{
				"page_token": {url.Values{
					"offset": {"0"},
					"filter": {"update_id = '" + updateIds[0] + "'"},
				}.Encode()},
			},
			wantUpdateIds: []string{updateIds[0]},
		},
		{
			name:       "the next page adds a filter",
			query:      url.Values{"page_token": {"offset=1"}, "filter": {"level='INFO'"}},
			wantStatus: 400,
		},
		{
			name:       "the next page adds order_by",
			query:      url.Values{"page_token": {"offset=1"}, "order_by": {"timestamp asc"}},
			wantStatus: 400,
		},
		{
			name:       "a page_token that the fake didn't return",
			query:      url.Values{"page_token": {"1"}},
			wantStatus: 400,
		},
		{
			name:       "a filter field that the fake doesn't model",
			query:      url.Values{"filter": {"notebook='x'"}},
			wantStatus: 400,
		},
		{
			name:       "a comparison other than = or in for level",
			query:      url.Values{"filter": {"level > 'INFO'"}},
			wantStatus: 400,
		},
		{
			name:       "an order_by that the fake doesn't model",
			query:      url.Values{"order_by": {"level asc"}},
			wantStatus: 400,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			response := listPipelineEvents(workspace, pipelineId, tt.query)
			if tt.wantStatus != 0 {
				require.Equal(t, tt.wantStatus, response.StatusCode)
				if tt.wantMessage != "" {
					body := response.Body.(map[string]string)
					assert.Equal(t, tt.wantMessage, body["message"])
				}
				return
			}
			require.Zero(t, response.StatusCode)
			body := response.Body.(map[string]any)
			var gotUpdateIds []string
			for _, event := range body["events"].([]pipelines.PipelineEvent) {
				gotUpdateIds = append(gotUpdateIds, event.Origin.UpdateId)
			}
			assert.Equal(t, tt.wantUpdateIds, gotUpdateIds)
			nextToken, _ := body["next_page_token"].(string)
			assert.Equal(t, tt.wantNextToken, nextToken)
		})
	}
}

func TestPipelineCreate_RejectsDuplicateName(t *testing.T) {
	workspace := NewFakeWorkspace("http://test", "dbapi123")
	require.Equal(t, 0, workspace.PipelineCreate(Request{Body: []byte(`{"name": "p"}`)}).StatusCode)

	response := workspace.PipelineCreate(Request{Body: []byte(`{"name": "p"}`)})
	assert.Equal(t, 409, response.StatusCode)
	body, ok := response.Body.(map[string]string)
	require.True(t, ok)
	assert.Equal(t, "RESOURCE_CONFLICT", body["error_code"])

	assert.Equal(t, 0, workspace.PipelineCreate(Request{Body: []byte(`{"name": "p", "allow_duplicate_names": true}`)}).StatusCode)
}

func TestPipelineList_FiltersByName(t *testing.T) {
	workspace := NewFakeWorkspace("http://test", "dbapi123")
	for _, name := range []string{"a_b", "aXb", "it's", "other"} {
		require.Equal(t, 0, workspace.PipelineCreate(Request{Body: []byte(`{"name": "` + name + `"}`)}).StatusCode)
	}
	names := func(filter string) []string {
		u, err := url.Parse("/api/2.0/pipelines?filter=" + url.QueryEscape(filter))
		require.NoError(t, err)
		response := workspace.PipelineList(Request{URL: u})
		require.Equal(t, 0, response.StatusCode)
		var out []string
		for _, p := range response.Body.(pipelines.ListPipelinesResponse).Statuses {
			out = append(out, p.Name)
		}
		slices.Sort(out)
		return out
	}
	assert.Equal(t, []string{"aXb", "a_b"}, names("name LIKE 'a_b'"))
	assert.Equal(t, []string{"it's"}, names("name LIKE 'it''s'"))
	assert.Equal(t, []string{"other"}, names("name LIKE 'ot%'"))
}

// pipelineGraphRequest is a request to the graph of an update, as the router passes it.
func pipelineGraphRequest(
	pipelineId, updateId string, query url.Values, body string,
) Request {
	return Request{
		URL:  &url.URL{RawQuery: query.Encode()},
		Vars: map[string]string{"pipeline_id": pipelineId, "update_id": updateId},
		Body: []byte(body),
	}
}

func TestPipelineGraphRecord_HandlesNonExistentPipeline(t *testing.T) {
	workspace := NewFakeWorkspace("http://workspace.test", "dbapi123")

	response := workspace.PipelineGraphRecord(
		pipelineGraphRequest("non-existent-pipeline", "update-1", nil, `{}`))
	assert.Equal(t, 404, response.StatusCode)
	assert.Equal(t, "The specified pipeline non-existent-pipeline was not found.",
		response.Body.(map[string]string)["message"])
}

func TestPipelineListGraphElements(t *testing.T) {
	workspace := NewFakeWorkspace("http://workspace.test", "dbapi123")
	pipelineId := createTestPipeline(t, workspace, "Test Pipeline")
	other := workspace.PipelineCreate(Request{Body: []byte(`{"name": "other"}`)})
	require.Zero(t, other.StatusCode)
	otherPipelineId := other.Body.(pipelines.CreatePipelineResponse).PipelineId
	started := workspace.PipelineStartUpdate(Request{Body: []byte(`{}`)}, pipelineId)
	require.Zero(t, started.StatusCode)
	updateId := started.Body.(pipelines.StartUpdateResponse).UpdateId
	started = workspace.PipelineStartUpdate(Request{Body: []byte(`{}`)}, pipelineId)
	require.Zero(t, started.StatusCode)
	noGraphUpdateId := started.Body.(pipelines.StartUpdateResponse).UpdateId
	graph := `{"graph_elements": [
		{"identifier": "a"},
		{"identifier": "b"},
		{"identifier": "c"}
	]}`
	// A test that stubs the listing of updates records graphs for IDs the fake didn't start.
	for _, id := range []string{updateId, "stubbed-update"} {
		record := pipelineGraphRequest(pipelineId, id, nil, graph)
		require.Zero(t, workspace.PipelineGraphRecord(record).StatusCode)
	}

	tests := []struct {
		name            string
		pipelineId      string
		updateId        string
		query           url.Values
		wantIdentifiers []string
		wantNextToken   string
		wantStatus      int
		wantMessage     string
	}{
		{
			name:            "every element in one page",
			pipelineId:      pipelineId,
			updateId:        updateId,
			wantIdentifiers: []string{"a", "b", "c"},
		},
		{
			name:            "page_size pages the elements",
			pipelineId:      pipelineId,
			updateId:        updateId,
			query:           url.Values{"page_size": {"2"}},
			wantIdentifiers: []string{"a", "b"},
			wantNextToken:   "2",
		},
		{
			name:            "the next page",
			pipelineId:      pipelineId,
			updateId:        updateId,
			query:           url.Values{"page_size": {"2"}, "page_token": {"2"}},
			wantIdentifiers: []string{"c"},
		},
		{
			name:        "a page token that isn't one",
			pipelineId:  pipelineId,
			updateId:    updateId,
			query:       url.Values{"page_token": {"x"}},
			wantStatus:  400,
			wantMessage: "Invalid page_token",
		},
		{
			name:            "a graph recorded for an update the fake didn't start",
			pipelineId:      pipelineId,
			updateId:        "stubbed-update",
			wantIdentifiers: []string{"a", "b", "c"},
		},
		{
			name:       "an update without a recorded graph",
			pipelineId: pipelineId,
			updateId:   noGraphUpdateId,
			wantStatus: 404,
			wantMessage: "GRAPH_NOT_READY: The graph of update " + noGraphUpdateId +
				" is not available.",
		},
		{
			name:        "an update the fake didn't start, without a recorded graph",
			pipelineId:  pipelineId,
			updateId:    "non-existent-update",
			wantStatus:  404,
			wantMessage: "The specified update non-existent-update was not found.",
		},
		{
			name:        "an update of another pipeline",
			pipelineId:  otherPipelineId,
			updateId:    updateId,
			wantStatus:  404,
			wantMessage: "The specified update " + updateId + " was not found.",
		},
		{
			name:        "a pipeline that doesn't exist",
			pipelineId:  "non-existent-pipeline",
			updateId:    updateId,
			wantStatus:  404,
			wantMessage: "The specified pipeline non-existent-pipeline was not found.",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			response := workspace.PipelineListGraphElements(
				pipelineGraphRequest(tt.pipelineId, tt.updateId, tt.query, ""))
			if tt.wantStatus != 0 {
				assert.Equal(t, tt.wantStatus, response.StatusCode)
				assert.Equal(t, tt.wantMessage, response.Body.(map[string]string)["message"])
				return
			}
			require.Zero(t, response.StatusCode)
			body := response.Body.(pipelines.ListGraphElementsResponse)
			var identifiers []string
			for _, element := range body.GraphElements {
				identifiers = append(identifiers, element.Identifier)
			}
			assert.Equal(t, tt.wantIdentifiers, identifiers)
			assert.Equal(t, tt.wantNextToken, body.NextPageToken)
		})
	}
}

func TestPipelineRunAsUserName(t *testing.T) {
	const user = "runner@databricks.com"
	const owner = "owner@databricks.com"
	sp := TestUserSP.UserName
	tests := []struct {
		name   string
		create string
		edit   string
		// acl, when set, is the ACL of a PUT of the pipeline's permissions, or of a PATCH
		// when patch is set.
		acl   string
		patch bool
		want  string
	}{
		{
			name:   "create without run_as",
			create: `{"name": "p"}`,
			want:   TestUser.UserName,
		},
		{
			name:   "create with a user",
			create: `{"name": "p", "run_as": {"user_name": "` + user + `"}}`,
			want:   user,
		},
		{
			name:   "create with a service principal",
			create: `{"name": "p", "run_as": {"service_principal_name": "` + sp + `"}}`,
			want:   sp,
		},
		{
			name:   "create with a group",
			create: `{"name": "p", "run_as": {"group_name": "admins"}}`,
			want:   TestUser.UserName,
		},
		{
			name:   "edit sets a service principal",
			create: `{"name": "p"}`,
			edit:   `{"name": "p", "run_as": {"service_principal_name": "` + sp + `"}}`,
			want:   sp,
		},
		{
			name:   "edit changes a service principal to a user",
			create: `{"name": "p", "run_as": {"service_principal_name": "` + sp + `"}}`,
			edit:   `{"name": "p", "run_as": {"user_name": "` + user + `"}}`,
			want:   user,
		},
		{
			name:   "edit without run_as keeps the earlier one",
			create: `{"name": "p", "run_as": {"user_name": "` + user + `"}}`,
			edit:   `{"name": "p"}`,
			want:   user,
		},
		{
			name:   "a PUT that moves the owner, without run_as",
			create: `{"name": "p"}`,
			acl:    `[{"user_name": "` + owner + `", "permission_level": "IS_OWNER"}]`,
			want:   owner,
		},
		{
			name:   "a PATCH that moves the owner to a service principal, without run_as",
			create: `{"name": "p"}`,
			acl:    `[{"user_name": "` + TestUser.UserName + `", "permission_level": "CAN_MANAGE"}, {"service_principal_name": "` + sp + `", "permission_level": "IS_OWNER"}]`,
			patch:  true,
			want:   sp,
		},
		{
			name:   "a PUT that moves the owner, with run_as",
			create: `{"name": "p", "run_as": {"user_name": "` + user + `"}}`,
			acl:    `[{"user_name": "` + owner + `", "permission_level": "IS_OWNER"}]`,
			want:   user,
		},
		{
			name:   "a PATCH that moves the owner, with run_as",
			create: `{"name": "p", "run_as": {"service_principal_name": "` + sp + `"}}`,
			acl:    `[{"user_name": "` + TestUser.UserName + `", "permission_level": "CAN_MANAGE"}, {"user_name": "` + owner + `", "permission_level": "IS_OWNER"}]`,
			patch:  true,
			want:   sp,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			workspace := NewFakeWorkspace("http://test", "dbapi123")
			created := workspace.PipelineCreate(Request{Body: []byte(tt.create)})
			require.Zero(t, created.StatusCode)
			pipelineId := created.Body.(pipelines.CreatePipelineResponse).PipelineId
			if tt.edit != "" {
				require.Zero(t, workspace.PipelineUpdate(Request{Body: []byte(tt.edit)}, pipelineId).StatusCode)
			}
			if tt.acl != "" {
				req := Request{
					Body: []byte(`{"access_control_list": ` + tt.acl + `}`),
					Vars: map[string]string{"object_type": "pipelines", "object_id": pipelineId},
				}
				set := workspace.SetPermissions
				if tt.patch {
					set = workspace.UpdatePermissions
				}
				require.Zero(t, set(req).(Response).StatusCode)
			}

			got := workspace.PipelineGet(pipelineId).Body.(pipelines.GetPipelineResponse)
			assert.Equal(t, TestUser.UserName, got.CreatorUserName)
			assert.Equal(t, tt.want, got.RunAsUserName)

			u, err := url.Parse("/api/2.0/pipelines")
			require.NoError(t, err)
			listed := workspace.PipelineList(Request{URL: u}).Body.(pipelines.ListPipelinesResponse).Statuses
			require.Len(t, listed, 1)
			assert.Equal(t, tt.want, listed[0].RunAsUserName)
		})
	}
}
