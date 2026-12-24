package testserver_test

import (
	"testing"

	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func tagSecurable(t *testing.T, w *databricks.WorkspaceClient, kind, name string) {
	t.Helper()
	req := catalog.CreateEntityTagAssignmentRequest{
		TagAssignment: catalog.EntityTagAssignment{
			EntityType: kind,
			EntityName: name,
			TagKey:     "internal",
		},
	}
	_, err := w.EntityTagAssignments.Create(t.Context(), req)
	require.NoError(t, err)
}

func securableTags(
	t *testing.T, w *databricks.WorkspaceClient, kind, name string,
) []catalog.EntityTagAssignment {
	t.Helper()
	list := catalog.ListEntityTagAssignmentsRequest{
		EntityType: kind,
		EntityName: name,
	}
	tags, err := w.EntityTagAssignments.ListAll(t.Context(), list)
	require.NoError(t, err)
	return tags
}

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
	tagSecurable(t, w, "schemas", "sales.Orders")
	_, err = w.Connections.Create(ctx, catalog.CreateConnection{
		Parent:         "schemas/Sales.orders",
		Name:           "warehouse",
		ConnectionType: catalog.ConnectionTypePostgresql,
	})
	require.NoError(t, err)
	tagSecurable(t, w, "connections", "Sales.orders.warehouse")
	const email = "sales@example.test"
	update := catalog.UpdateAccessRequestDestinationsRequest{
		AccessRequestDestinations: catalog.AccessRequestDestinations{
			Securable: catalog.Securable{
				Type:     catalog.SecurableTypeConnection,
				FullName: "Sales.orders.warehouse",
			},
			Destinations: []catalog.NotificationDestination{{
				DestinationType: catalog.DestinationTypeEmail,
				DestinationId:   email,
			}},
		},
		UpdateMask: "destinations",
	}
	_, err = w.Rfa.UpdateAccessRequestDestinations(ctx, update)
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
	conn := securableTags(t, w, "connections", "Retail.orders.warehouse")
	require.Len(t, conn, 1)
	assert.Equal(t, "Retail.orders.warehouse", conn[0].EntityName)
	get := catalog.GetAccessRequestDestinationsRequest{
		SecurableType: "connection",
		FullName:      "Retail.orders.warehouse",
	}
	dest, err := w.Rfa.GetAccessRequestDestinations(ctx, get)
	require.NoError(t, err)
	require.Len(t, dest.Destinations, 1)
	assert.Equal(t, email, dest.Destinations[0].DestinationId)

	_, err = w.Schemas.Update(ctx, catalog.UpdateSchema{
		FullName: "Retail.orders",
		NewName:  "inventory",
	})
	require.NoError(t, err)
	tags := securableTags(t, w, "schemas", "Retail.inventory")
	require.Len(t, tags, 1)
	assert.Equal(t, "Retail.inventory", tags[0].EntityName)
	conn = securableTags(t, w, "connections", "Retail.inventory.warehouse")
	require.Len(t, conn, 1)
	assert.Equal(t, "Retail.inventory.warehouse", conn[0].EntityName)

	require.NoError(t, w.Catalogs.Delete(ctx, catalog.DeleteCatalogRequest{
		Name:  "Retail",
		Force: true,
	}))
	_, err = w.Catalogs.Create(ctx, catalog.CreateCatalog{Name: "Retail"})
	require.NoError(t, err)
	schema := catalog.CreateSchema{CatalogName: "Retail", Name: "inventory"}
	_, err = w.Schemas.Create(ctx, schema)
	require.NoError(t, err)
	assert.Empty(t, securableTags(t, w, "schemas", "Retail.inventory"))
	assert.Empty(t, securableTags(t, w, "connections", "Retail.inventory.warehouse"))

	tagSecurable(t, w, "schemas", "Retail.inventory")
	require.NoError(t, w.Schemas.Delete(ctx, catalog.DeleteSchemaRequest{
		FullName: "Retail.inventory",
	}))
	_, err = w.Schemas.Create(ctx, schema)
	require.NoError(t, err)
	assert.Empty(t, securableTags(t, w, "schemas", "Retail.inventory"))
}

func TestServiceDeletionDropsTags(t *testing.T) {
	w := newUCWorkspace(t)
	ctx := t.Context()
	model, err := w.AiGateway.CreateModelService(ctx, catalog.CreateModelServiceRequest{
		Parent:         "schemas/main.default",
		ModelServiceId: "model",
	})
	require.NoError(t, err)
	mcp, err := w.AiGateway.CreateMcpService(ctx, catalog.CreateMcpServiceRequest{
		Parent:       "schemas/main.default",
		McpServiceId: "mcp",
	})
	require.NoError(t, err)
	tagSecurable(t, w, "model-services", "main.default.model")
	tagSecurable(t, w, "mcp-services", "main.default.mcp")
	deleteModel := catalog.DeleteModelServiceRequest{Name: model.Name}
	deleteMcp := catalog.DeleteMcpServiceRequest{Name: mcp.Name}
	require.NoError(t, w.AiGateway.DeleteModelService(ctx, deleteModel))
	require.NoError(t, w.AiGateway.DeleteMcpService(ctx, deleteMcp))
	assert.ErrorIs(t, w.AiGateway.DeleteMcpService(ctx, deleteMcp), apierr.ErrNotFound)
	assert.Empty(t, securableTags(t, w, "model-services", "main.default.model"))
	assert.Empty(t, securableTags(t, w, "mcp-services", "main.default.mcp"))
}
