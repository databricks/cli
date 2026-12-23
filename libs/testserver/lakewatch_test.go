package testserver_test

import (
	"testing"

	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/service/lakewatch"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLakewatchParserVersionLifecycle(t *testing.T) {
	ctx := t.Context()
	api := newUCWorkspace(t).Lakewatch
	parser, err := api.CreateParser(ctx, lakewatch.CreateParserRequest{
		Parser: lakewatch.Parser{
			CatalogName: "main",
			SchemaName:  "logs",
			ParserName:  "audit",
			Spec:        "fields: [action]",
		},
	})
	require.NoError(t, err)
	appendReq := lakewatch.CreateParserVersionRequest{
		Parent:        parser.Name,
		ParserVersion: lakewatch.ParserVersion{Spec: "fields: [action, user]"},
	}
	second, err := api.CreateParserVersion(ctx, appendReq)
	require.NoError(t, err)
	require.NoError(t, api.DeleteParserVersion(ctx, lakewatch.DeleteParserVersionRequest{
		Name: second.Name,
	}))
	latest := lakewatch.GetParserVersionRequest{Name: parser.Name + "/versions/latest"}
	first, err := api.GetParserVersion(ctx, latest)
	require.NoError(t, err)
	assert.Equal(t, int64(1), first.Version)
	assert.Equal(t, "fields: [action]", first.Spec)

	ds, err := api.CreateDatasource(ctx, lakewatch.CreateDatasourceRequest{
		Datasource: lakewatch.Datasource{
			CatalogName:    "main",
			SchemaName:     "logs",
			DatasourceName: "events",
			WarehouseId:    testserver.TestDefaultWarehouseId,
			Schedule:       lakewatch.Schedule{AtLeastEvery: "1h"},
			ExistingTable:  &lakewatch.ExistingTable{Name: "raw"},
			Parsers:        []lakewatch.ParserRef{{Id: parser.ParserId, Version: "1"}},
		},
	})
	require.NoError(t, err)
	removeParser := lakewatch.DeleteParserRequest{Name: parser.Name}
	removeFirst := lakewatch.DeleteParserVersionRequest{Name: first.Name}
	assert.ErrorIs(t, api.DeleteParser(ctx, removeParser), apierr.ErrResourceConflict)
	assert.ErrorIs(t, api.DeleteParserVersion(ctx, removeFirst), apierr.ErrResourceConflict)

	require.NoError(t, api.DeleteDatasource(ctx, lakewatch.DeleteDatasourceRequest{
		Name: ds.Name,
	}))
	require.NoError(t, api.DeleteParserVersion(ctx, removeFirst))
	_, err = api.GetParserVersion(ctx, latest)
	assert.ErrorIs(t, err, apierr.ErrNotFound)

	third, err := api.CreateParserVersion(ctx, appendReq)
	require.NoError(t, err)
	assert.Equal(t, int64(3), third.Version)
	require.NoError(t, api.DeleteParser(ctx, removeParser))
	_, err = api.GetParserVersion(ctx, lakewatch.GetParserVersionRequest{Name: third.Name})
	assert.ErrorIs(t, err, apierr.ErrNotFound)
}
