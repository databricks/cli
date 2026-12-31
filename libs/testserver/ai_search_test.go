package testserver_test

import (
	"encoding/json"
	"testing"

	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/service/aisearch"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAISearchInvalidStringKeyLeavesBatchUnapplied(t *testing.T) {
	ctx := t.Context()
	search := newUCWorkspace(t).AiSearch
	endpoint, err := search.CreateEndpoint(ctx, aisearch.CreateEndpointRequest{
		Parent:     "workspaces/1234",
		EndpointId: "search",
		Endpoint:   aisearch.Endpoint{EndpointType: aisearch.EndpointTypeStandard},
	})
	require.NoError(t, err)
	index, err := search.CreateIndex(ctx, aisearch.CreateIndexRequest{
		Parent:  endpoint.Name,
		IndexId: "main.default.products",
		Index: aisearch.Index{
			IndexType:  aisearch.IndexTypeDirectAccess,
			PrimaryKey: "sku",
			DirectAccessIndexSpec: &aisearch.DirectAccessIndexSpec{
				SchemaJson: `{"sku":"string","vector":"array<float>"}`,
				EmbeddingVectorColumns: []aisearch.EmbeddingVectorColumn{
					{Name: "vector", EmbeddingDimension: 2},
				},
			},
		},
	})
	require.NoError(t, err)

	// These keys sort in opposite orders as strings and as integers.
	_, err = search.UpsertData(ctx, aisearch.UpsertDataRequest{
		Name: index.Name,
		InputsJson: `[
			{"sku":"2","vector":[1,0]},
			{"sku":"10","vector":[0,1]}
		]`,
	})
	require.NoError(t, err)

	// The numeric key invalidates both the update and the insert before it.
	_, err = search.UpsertData(ctx, aisearch.UpsertDataRequest{
		Name: index.Name,
		InputsJson: `[
			{"sku":"2","vector":[1,1]},
			{"sku":"3","vector":[0,1]},
			{"sku":4,"vector":[1,0]}
		]`,
	})
	assert.ErrorIs(t, err, apierr.ErrInvalidParameterValue)

	rows, err := search.ScanIndex(ctx, aisearch.ScanIndexRequest{Name: index.Name})
	require.NoError(t, err)
	data, err := json.Marshal(rows.Data)
	require.NoError(t, err)
	assert.JSONEq(t, `[
		{"sku":"10","vector":[0,1]},
		{"sku":"2","vector":[1,0]}
	]`, string(data))
}
