package clusters

import (
	"encoding/json"
	"net/url"
	"testing"

	"github.com/databricks/cli/libs/sdkgo"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	clusters "github.com/databricks/sdk-go/clusters/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClusterRowsAcrossPages(t *testing.T) {
	server := testserver.New(t)
	server.Handle("GET", "/api/2.1/clusters/list", func(req testserver.Request) any {
		q := req.URL.Query()
		assert.Equal(t, []string{"UI", "API"}, q["filter_by.cluster_sources"])
		assert.Equal(t, "2", q.Get("page_size"))
		switch q.Get("page_token") {
		case "":
			return `{"clusters":[{"cluster_source":"UI"},{}],"next_page_token":"next +"}`
		case "next +":
			return `{"clusters":[],"next_page_token":"last"}`
		default:
			assert.Equal(t, "last", q.Get("page_token"))
			return `{"clusters":[
				{"cluster_source":"API","start_time":9007199254740993}
			]}`
		}
	})
	cfg := &databricks.Config{Host: server.URL, Token: "token", AuthType: "pat"}
	w, err := databricks.NewWorkspaceClient(cfg)
	require.NoError(t, err)
	client, err := sdkgo.NewClient(t.Context(), w.Config, clusters.NewClient)
	require.NoError(t, err)

	var page json.RawMessage
	query := url.Values{"filter_by.cluster_sources": {"UI", "API"}}
	ctx := sdkgo.WithListFields(t.Context(), query, &page)
	items := client.ListClustersIter(ctx, clusters.ListClustersRequest{PageSize: new(2)})
	var rows []any
	for row, err := range clusterRows(items, &page) {
		require.NoError(t, err)
		rows = append(rows, row)
	}
	assert.Equal(t, []any{
		map[string]any{"cluster_source": "UI"},
		map[string]any{},
		map[string]any{
			"cluster_source": "API",
			"start_time":     json.Number("9007199254740993"),
		},
	}, rows)
}
