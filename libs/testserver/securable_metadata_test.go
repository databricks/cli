package testserver_test

import (
	"testing"

	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSchemaMetadataFollowsItsParent(t *testing.T) {
	w := newUCWorkspace(t)
	ctx := t.Context()
	_, err := w.Catalogs.Create(ctx, catalog.CreateCatalog{Name: "Sales"})
	require.NoError(t, err)
	_, err = w.Schemas.Create(ctx, catalog.CreateSchema{
		CatalogName: "Sales",
		Name:        "orders",
	})
	require.NoError(t, err)
	_, err = w.EntityTagAssignments.Create(ctx, catalog.CreateEntityTagAssignmentRequest{
		TagAssignment: catalog.EntityTagAssignment{
			EntityType: "schemas",
			EntityName: "sales.Orders",
			TagKey:     "internal",
		},
	})
	require.NoError(t, err)

	_, err = w.Catalogs.Update(ctx, catalog.UpdateCatalog{
		Name:    "Sales",
		NewName: "Retail",
	})
	require.NoError(t, err)
	tag, err := w.EntityTagAssignments.Get(ctx, catalog.GetEntityTagAssignmentRequest{
		EntityType: "schemas",
		EntityName: "Retail.orders",
		TagKey:     "internal",
	})
	require.NoError(t, err)
	assert.Equal(t, "Retail.orders", tag.EntityName)

	_, err = w.Schemas.Update(ctx, catalog.UpdateSchema{
		FullName: "Retail.orders",
		NewName:  "inventory",
	})
	require.NoError(t, err)
	list := catalog.ListEntityTagAssignmentsRequest{
		EntityType: "schemas",
		EntityName: "Retail.inventory",
	}
	tags, err := w.EntityTagAssignments.ListAll(ctx, list)
	require.NoError(t, err)
	require.Len(t, tags, 1)
	assert.Equal(t, "Retail.inventory", tags[0].EntityName)

	require.NoError(t, w.Catalogs.Delete(ctx, catalog.DeleteCatalogRequest{
		Name:  "Retail",
		Force: true,
	}))
	_, err = w.Catalogs.Create(ctx, catalog.CreateCatalog{Name: "Retail"})
	require.NoError(t, err)
	schema := catalog.CreateSchema{CatalogName: "Retail", Name: "inventory"}
	_, err = w.Schemas.Create(ctx, schema)
	require.NoError(t, err)
	tags, err = w.EntityTagAssignments.ListAll(ctx, list)
	require.NoError(t, err)
	assert.Empty(t, tags)

	_, err = w.EntityTagAssignments.Create(ctx, catalog.CreateEntityTagAssignmentRequest{
		TagAssignment: catalog.EntityTagAssignment{
			EntityType: list.EntityType,
			EntityName: list.EntityName,
			TagKey:     "internal",
		},
	})
	require.NoError(t, err)
	require.NoError(t, w.Schemas.Delete(ctx, catalog.DeleteSchemaRequest{
		FullName: list.EntityName,
	}))
	_, err = w.Schemas.Create(ctx, schema)
	require.NoError(t, err)
	tags, err = w.EntityTagAssignments.ListAll(ctx, list)
	require.NoError(t, err)
	assert.Empty(t, tags)
}
