package testserver

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/databricks/databricks-sdk-go/service/dashboards"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDashboardRevertAfterPathReuse(t *testing.T) {
	w := NewFakeWorkspace("https://workspace.test", "dbapi123")
	create := Request{
		URL:  &url.URL{},
		Body: []byte(`{"display_name":"Sales","serialized_dashboard":"{}"}`),
	}
	created := w.DashboardCreate(create)
	require.Zero(t, created.StatusCode)
	first := created.Body.(dashboards.Dashboard)
	req := Request{
		Vars: map[string]string{"dashboard_id": first.DashboardId},
		Body: []byte("{}"),
	}
	require.Zero(t, w.DashboardPublish(req).StatusCode)
	require.Zero(t, w.WorkspaceDelete(first.Path, false).StatusCode)

	create.Body = []byte(`{"display_name":"Sales","serialized_dashboard":"{\"pages\":[]}"}`)
	replacement := w.DashboardCreate(create)
	require.Zero(t, replacement.StatusCode)
	second := replacement.Body.(dashboards.Dashboard)
	require.Equal(t, first.Path, second.Path)

	assert.Equal(t, http.StatusNotFound, w.DashboardRevert(req).StatusCode)
	entry, ok := w.dashboardEntry(first.Path)
	require.True(t, ok)
	assert.Equal(t, second.SerializedDashboard, string(entry.Data))
}

func TestTrashedDashboardCannotBeUpdatedOrPublished(t *testing.T) {
	w := NewFakeWorkspace("https://workspace.test", "dbapi123")
	req := Request{
		URL:  &url.URL{},
		Body: []byte(`{"display_name":"Sales"}`),
	}
	created := w.DashboardCreate(req)
	require.Zero(t, created.StatusCode)
	id := created.Body.(dashboards.Dashboard).DashboardId
	req.Vars = map[string]string{"dashboard_id": id}
	require.Zero(t, w.DashboardTrash(req).StatusCode)

	assert.Equal(t, http.StatusNotFound, w.DashboardUpdate(req).StatusCode)
	req.Body = []byte("{}")
	assert.Equal(t, http.StatusNotFound, w.DashboardPublish(req).StatusCode)
}
