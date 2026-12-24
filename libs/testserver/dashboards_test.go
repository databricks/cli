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

func TestReplayDashboardUnpublish(t *testing.T) {
	c := newReplayClient(t, newReplayServer(t))
	const base = "/api/2.0/lakeview/dashboards"
	dashboard := c.call("POST", base, `{"display_name":"Sales"}`)
	path := base + "/" + dashboard["dashboard_id"].(string)
	c.call("POST", path+"/published", `{}`)
	// Pausing several schedules in map order would assign different times on replay.
	for range 10 {
		c.call("POST", path+"/schedules", `{
			"cron_schedule": {"quartz_cron_expression": "0 0 9 * * ?", "timezone_id": "UTC"}
		}`)
	}
	c.call("DELETE", path+"/published", "")
	c.call("GET", path+"/schedules", "")

	rec := c.workspace().Recording()
	require.NoError(t, VerifyReplay(t.Context(), newReplayServer(t), rec,
		c.workspace().Snapshot()))
}

func TestDashboardSubscribeOtherUsersAndDestinations(t *testing.T) {
	for _, tc := range []struct {
		name       string
		subscriber string
	}{
		{
			name:       "another user",
			subscriber: `{"user_subscriber":{"user_id":1000012346}}`,
		},
		{
			name:       "notification destination",
			subscriber: `{"destination_subscriber":{"destination_id":"alerts"}}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := NewFakeWorkspace("https://workspace.test", "dbapi123")
			schedule := dashboardSchedule{
				DashboardId:   "sales",
				ScheduleId:    "daily",
				subscriptions: map[string]dashboards.Subscription{},
			}
			req := Request{
				Workspace: w,
				Body:      []byte(`{"subscriber":` + tc.subscriber + `}`),
			}

			w.PublishedDashboards["sales"] = publishedDashboard{}
			assert.Equal(t, http.StatusForbidden, schedule.subscribe(req).StatusCode)
			assert.Empty(t, schedule.subscriptions)

			w.PublishedDashboards["sales"] = publishedDashboard{
				EmbedCredentials: true,
			}
			created := schedule.subscribe(req)
			require.Zero(t, created.StatusCode)
			assert.Equal(t, created, schedule.subscribe(req))
			assert.Len(t, schedule.subscriptions, 1)
		})
	}
}
