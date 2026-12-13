package testserver

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/databricks/databricks-sdk-go/service/pipelines"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPipelinesList(t *testing.T) {
	e := newTestEmbedded(t)
	const path = embeddedTestHost + "/api/2.0/pipelines"
	for _, name := range []string{"a", "b", "c"} {
		status, body := call(t, e, http.MethodPost, path, "", `{"name": "`+name+`"}`)
		require.Equal(t, http.StatusOK, status, body)
	}

	status, body := call(t, e, http.MethodGet, path+"?max_results=2", "", "")
	require.Equal(t, http.StatusOK, status, body)
	var page pipelines.ListPipelinesResponse
	require.NoError(t, json.Unmarshal([]byte(body), &page))
	require.Len(t, page.Statuses, 2)
	require.NotEmpty(t, page.NextPageToken)
	names := []string{page.Statuses[0].Name, page.Statuses[1].Name}

	status, body = call(t, e, http.MethodGet, path+"?max_results=2&page_token="+page.NextPageToken, "", "")
	require.Equal(t, http.StatusOK, status, body)
	page = pipelines.ListPipelinesResponse{}
	require.NoError(t, json.Unmarshal([]byte(body), &page))
	require.Len(t, page.Statuses, 1)
	assert.Empty(t, page.NextPageToken)
	assert.ElementsMatch(t, []string{"a", "b", "c"}, append(names, page.Statuses[0].Name))
	assert.NotEmpty(t, page.Statuses[0].PipelineId)

	for _, query := range []string{"filter=name%20LIKE%20%27a%27", "order_by=name", "page_token=x"} {
		status, _ = call(t, e, http.MethodGet, path+"?"+query, "", "")
		assert.Equal(t, http.StatusBadRequest, status, query)
	}
}
