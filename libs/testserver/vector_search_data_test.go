package testserver_test

import (
	"testing"

	"github.com/databricks/databricks-sdk-go/service/vectorsearch"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The classic CLI cannot set primary_keys, so exercise a valid DELETE via the SDK.
func TestDeleteVectorIndexRows(t *testing.T) {
	ctx := t.Context()
	w := newUCWorkspace(t)
	// Waits for the endpoint to be online, as the index requires.
	wait, err := w.VectorSearchEndpoints.CreateEndpoint(ctx, vectorsearch.CreateEndpoint{
		Name:         "search",
		EndpointType: vectorsearch.EndpointTypeStandard,
	})
	require.NoError(t, err)
	_, err = wait.Get()
	require.NoError(t, err)

	const name = "main.default.docs"
	indexes := w.VectorSearchIndexes
	_, err = indexes.CreateIndex(ctx, vectorsearch.CreateVectorIndexRequest{
		Name:         name,
		EndpointName: "search",
		PrimaryKey:   "id",
		IndexType:    vectorsearch.VectorIndexTypeDirectAccess,
		DirectAccessIndexSpec: &vectorsearch.DirectAccessVectorIndexSpec{
			SchemaJson: `{"id":"string","vector":"array<float>"}`,
			EmbeddingVectorColumns: []vectorsearch.EmbeddingVectorColumn{
				{Name: "vector", EmbeddingDimension: 2},
			},
		},
	})
	require.NoError(t, err)
	_, err = indexes.UpsertDataVectorIndex(ctx, vectorsearch.UpsertDataVectorIndexRequest{
		IndexName: name,
		InputsJson: `[
			{"id":"a","vector":[1,0]},
			{"id":"b","vector":[0,1]},
			{"id":"c","vector":[1,1]}
		]`,
	})
	require.NoError(t, err)

	result, err := indexes.DeleteDataVectorIndex(ctx,
		vectorsearch.DeleteDataVectorIndexRequest{
			IndexName:   name,
			PrimaryKeys: []string{"a", "c"},
		})
	require.NoError(t, err)
	assert.Equal(t, vectorsearch.DeleteDataStatusSuccess, result.Status)
	require.NotNil(t, result.Result)
	assert.Equal(t, int64(2), result.Result.SuccessRowCount)

	rows, err := indexes.ScanIndex(ctx, vectorsearch.ScanVectorIndexRequest{
		IndexName: name,
	})
	require.NoError(t, err)
	assert.Len(t, rows.Data, 1)
	assert.Equal(t, "b", rows.LastPrimaryKey)
}
