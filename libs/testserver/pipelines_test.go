package testserver

import (
	"net/url"
	"slices"
	"testing"

	"github.com/databricks/databricks-sdk-go/service/pipelines"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func createTestPipeline(t *testing.T, workspace *FakeWorkspace) string {
	createReq := Request{
		Body: []byte(`{
			"name": "Test Pipeline",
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

	pipelineId := createTestPipeline(t, workspace)

	response = workspace.PipelineGetUpdate(pipelineId, "non-existent-update")
	assert.Equal(t, 404, response.StatusCode)
	assert.Contains(t, response.Body.(map[string]string)["message"], "The specified update non-existent-update was not found")
}

func TestPipelineStop_AfterUpdate(t *testing.T) {
	workspace := NewFakeWorkspace("http://test", "dbapi123")

	pipelineId := createTestPipeline(t, workspace)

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
	pipelineId := createTestPipeline(t, workspace)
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
	pipelineId := createTestPipeline(t, workspace)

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
	pipelineId := createTestPipeline(t, workspace)
	var updateIds []string
	for range 2 {
		response := workspace.PipelineStartUpdate(Request{Body: []byte(`{}`)}, pipelineId)
		require.Zero(t, response.StatusCode)
		updateIds = append(updateIds, response.Body.(pipelines.StartUpdateResponse).UpdateId)
	}
	firstTimestamp := workspace.PipelineEventLog[pipelineId][0].Timestamp

	tests := []struct {
		name          string
		query         url.Values
		wantUpdateIds []string
		wantNextToken string
		wantStatus    int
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
			wantNextToken: "1",
		},
		{
			name:          "the next page",
			query:         url.Values{"max_results": {"1"}, "page_token": {"1"}},
			wantUpdateIds: []string{updateIds[0]},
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
				assert.Equal(t, tt.wantStatus, response.StatusCode)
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
