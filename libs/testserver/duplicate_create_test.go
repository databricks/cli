package testserver

import (
	"strconv"
	"strings"
	"testing"

	"github.com/databricks/databricks-sdk-go/service/sql"
	"github.com/databricks/databricks-sdk-go/service/workspace"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A create that the backend applied but whose response was lost is often sent again. The cloud
// rejects the second one for these types, and a fake that accepts it hides the duplicate.
func TestCreateRejectsExistingName(t *testing.T) {
	tests := []struct {
		name      string
		create    func(w *FakeWorkspace, body string) Response
		body      string
		second    string
		status    int
		errorCode string
		message   string
	}{
		{
			name:      "volume",
			create:    func(w *FakeWorkspace, body string) Response { return w.VolumesCreate(Request{Body: []byte(body)}) },
			body:      `{"catalog_name":"main","schema_name":"s","name":"v","volume_type":"MANAGED"}`,
			second:    `{"catalog_name":"main","schema_name":"S","name":"V","volume_type":"MANAGED"}`,
			status:    400,
			errorCode: "RESOURCE_ALREADY_EXISTS",
			message:   "Volume 'main.s.v' already exists",
		},
		{
			name: "external location",
			create: func(w *FakeWorkspace, body string) Response {
				return w.ExternalLocationsCreate(Request{Body: []byte(body)})
			},
			body:      `{"name":"loc","url":"s3://bucket/a","credential_name":"cred"}`,
			second:    `{"name":"loc","url":"s3://bucket/b","credential_name":"cred"}`,
			status:    400,
			errorCode: "EXTERNAL_LOCATION_ALREADY_EXISTS",
			message:   "External Location 'loc' already exists",
		},
		{
			name: "SQL warehouse",
			create: func(w *FakeWorkspace, body string) Response {
				return w.SqlWarehousesUpsert(Request{Body: []byte(body)}, "")
			},
			body:      `{"name":"wh","cluster_size":"2X-Small"}`,
			status:    400,
			errorCode: "INVALID_PARAMETER_VALUE",
			message:   "SQL warehouse with name `wh` already exists",
		},
		{
			name: "instance pool",
			create: func(w *FakeWorkspace, body string) Response {
				response, ok := w.InstancePoolsCreate(Request{Body: []byte(body)}).(Response)
				require.True(t, ok)
				return response
			},
			body:      `{"instance_pool_name":"pool","node_type_id":"i3.xlarge"}`,
			status:    400,
			errorCode: "INVALID_PARAMETER_VALUE",
			message:   "Instance Pool with name: pool already exists.",
		},
		{
			name: "alert",
			create: func(w *FakeWorkspace, body string) Response {
				w.WorkspaceMkdirs(workspace.Mkdirs{Path: "/Users/u"})
				return w.AlertsUpsert(Request{Body: []byte(body)}, "")
			},
			body:      `{"display_name":"a","parent_path":"/Users/u","warehouse_id":"w","query_text":"select 1"}`,
			status:    409,
			errorCode: "ALREADY_EXISTS",
			message:   "A node of same type ALERT_V2 with name 'a.dbalert.json' already exists under parent [/Users/u]",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := NewFakeWorkspace("http://test", "dbapi123")
			first := tt.create(w, tt.body)
			require.Contains(t, []int{0, 200}, first.StatusCode, "%v", first.Body)

			second := tt.body
			if tt.second != "" {
				second = tt.second
			}
			response := tt.create(w, second)
			assert.Equal(t, tt.status, response.StatusCode)
			// [/Users/u] stands for the folder's object id, which the fake generates.
			message := strings.ReplaceAll(tt.message, "[/Users/u]", strconv.FormatInt(w.directories["/Users/u"].ObjectId, 10))
			assert.Equal(t, map[string]string{"error_code": tt.errorCode, "message": message}, response.Body)
		})
	}
}

func TestAlertRenameFreesOldName(t *testing.T) {
	w := NewFakeWorkspace("http://test", "dbapi123")
	upsert := func(name, id string) Response {
		body := `{"display_name":"` + name + `","parent_path":"/Users/u","warehouse_id":"w","query_text":"select 1"}`
		return w.AlertsUpsert(Request{Body: []byte(body)}, id)
	}
	created := upsert("a", "")
	require.Equal(t, 200, created.StatusCode)
	require.Equal(t, 200, upsert("b", created.Body.(sql.AlertV2).Id).StatusCode)

	again := upsert("a", "")
	assert.Equal(t, 200, again.StatusCode, "%v", again.Body)
}

// An update that names no path leaves the alert's file where it is.
func TestAlertUpdateWithoutPathKeepsFile(t *testing.T) {
	w := NewFakeWorkspace("http://test", "dbapi123")
	created := w.AlertsUpsert(Request{Body: []byte(`{"display_name":"a","parent_path":"/Users/u","warehouse_id":"w","query_text":"select 1"}`)}, "")
	require.Equal(t, 200, created.StatusCode)
	updated := w.AlertsUpsert(Request{Body: []byte(`{"custom_summary":"new"}`)}, created.Body.(sql.AlertV2).Id)
	require.Equal(t, 200, updated.StatusCode)
	assert.Contains(t, w.files, "/Users/u/a.dbalert.json")
}
