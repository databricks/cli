package testserver

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/databricks/databricks-sdk-go/service/sql"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func getJSON[T any](t *testing.T, e *Embedded, path string) (int, T) {
	status, body := call(t, e, http.MethodGet, embeddedTestHost+path, "", "")
	var v T
	if status == http.StatusOK {
		require.NoError(t, json.Unmarshal([]byte(body), &v), body)
	}
	return status, v
}

func TestLegacyDashboardsList(t *testing.T) {
	e := newTestEmbedded(t)
	w := e.Workspace()
	for _, name := range []string{"a", "b", "c"} {
		w.addLegacyDashboard(name)
	}
	_, page := getJSON[sql.ListResponse](t, e, "/api/2.0/preview/sql/dashboards?page=1&page_size=2")
	assert.Len(t, page.Results, 2)
	assert.Equal(t, 3, page.Count)
	_, page = getJSON[sql.ListResponse](t, e, "/api/2.0/preview/sql/dashboards?page=2&page_size=2")
	assert.Len(t, page.Results, 1)
	_, page = getJSON[sql.ListResponse](t, e, "/api/2.0/preview/sql/dashboards?page=3&page_size=2")
	assert.Empty(t, page.Results, "past the end, which ends the SDK's iteration")

	status, d := getJSON[sql.Dashboard](t, e, "/api/2.0/preview/sql/dashboards/no-such-id")
	assert.Equal(t, http.StatusNotFound, status, d)
	status, _ = getJSON[sql.ListResponse](t, e, "/api/2.0/preview/sql/dashboards?q=a")
	assert.Equal(t, http.StatusBadRequest, status)
}

func TestSqlAlertsAndQueriesList(t *testing.T) {
	e := newTestEmbedded(t)
	w := e.Workspace()
	for _, name := range []string{"a", "b", "c"} {
		w.addSqlAlert(name)
		w.addSqlQuery(name)
	}

	_, alerts := getJSON[sql.ListAlertsResponse](t, e, "/api/2.0/sql/alerts?page_size=2")
	assert.Len(t, alerts.Results, 2)
	require.NotEmpty(t, alerts.NextPageToken)
	_, alerts = getJSON[sql.ListAlertsResponse](t, e, "/api/2.0/sql/alerts?page_size=2&page_token="+alerts.NextPageToken)
	assert.Len(t, alerts.Results, 1)
	assert.Empty(t, alerts.NextPageToken)

	_, queries := getJSON[sql.ListQueryObjectsResponse](t, e, "/api/2.0/sql/queries")
	assert.Len(t, queries.Results, 3)
	assert.Empty(t, queries.NextPageToken)

	status, _ := getJSON[sql.ListQueryObjectsResponse](t, e, "/api/2.0/sql/queries?page_token=x")
	assert.Equal(t, http.StatusBadRequest, status)
}

func TestMetastoresList(t *testing.T) {
	e := newTestEmbedded(t)
	_, list := getJSON[catalog.ListMetastoresResponse](t, e, "/api/2.1/unity-catalog/metastores")
	require.Len(t, list.Metastores, 1, "the metastore assigned to the workspace")
	assert.Equal(t, TestMetastore.MetastoreId, list.Metastores[0].MetastoreId)

	// Assuming the assigned metastore's name makes no second one.
	id, assumed, err := e.Workspace().Assume(AssumedMetastore, list.Metastores[0].Name)
	require.NoError(t, err)
	assert.Equal(t, TestMetastore.MetastoreId, id)
	assert.False(t, assumed)

	e.Workspace().addMetastore("other")
	_, list = getJSON[catalog.ListMetastoresResponse](t, e, "/api/2.1/unity-catalog/metastores?max_results=1")
	assert.Len(t, list.Metastores, 1)
	require.NotEmpty(t, list.NextPageToken)
	_, list = getJSON[catalog.ListMetastoresResponse](t, e, "/api/2.1/unity-catalog/metastores?max_results=1&page_token="+list.NextPageToken)
	require.Len(t, list.Metastores, 1)
	assert.Equal(t, "other", list.Metastores[0].Name)
}

func TestUsagePoliciesList(t *testing.T) {
	e := newTestEmbedded(t)
	w := e.Workspace()
	for _, name := range []string{"Team Budget", "team budget 2", "other"} {
		w.addUsagePolicy(name)
	}
	type list struct {
		Policies      []UsagePolicy `json:"policies"`
		NextPageToken string        `json:"next_page_token"`
	}

	// A partial match that ignores case, as the index's filter is.
	_, l := getJSON[list](t, e, "/api/2.0/serverless-policies?filter_by.policy_name=TEAM%20budget")
	assert.Len(t, l.Policies, 2)
	_, l = getJSON[list](t, e, "/api/2.0/serverless-policies")
	assert.Len(t, l.Policies, 3)

	status, _ := getJSON[list](t, e, "/api/2.0/serverless-policies?filter_by.creator=x")
	assert.Equal(t, http.StatusBadRequest, status)
}
