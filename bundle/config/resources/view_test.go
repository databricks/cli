package resources

import (
	"net/url"
	"testing"

	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/experimental/mocks"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func TestViewNameAndURL(t *testing.T) {
	tests := []struct {
		name         string
		view         *View
		expectedName string
		expectedURL  string
	}{
		{
			name: "not deployed",
			view: &View{
				CatalogName: "main",
				SchemaName:  "sales",
				Name:        "orders",
			},
			expectedName: "main.sales.orders",
			expectedURL:  "",
		},
		{
			name: "deployed",
			view: &View{
				ID:          "main.sales.orders",
				CatalogName: "main",
				SchemaName:  "${resources.schemas.sales.name}",
				Name:        "orders",
			},
			expectedName: "main.sales.orders",
			expectedURL:  "https://host.test/explore/data/main/sales/orders",
		},
		{
			name: "removed from the config",
			view: &View{
				ID: "main.sales.orders",
			},
			expectedName: "main.sales.orders",
			expectedURL:  "https://host.test/explore/data/main/sales/orders",
		},
	}

	base, err := url.Parse("https://host.test")
	require.NoError(t, err)
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.expectedName, tc.view.GetName())
			tc.view.InitializeURL(*base)
			assert.Equal(t, tc.expectedURL, tc.view.URL)
		})
	}
}

func TestViewExists(t *testing.T) {
	tests := []struct {
		name           string
		table          *catalog.TableInfo
		err            error
		expectedExists bool
		expectedErr    string
	}{
		{
			name:           "missing",
			err:            &apierr.APIError{StatusCode: 404},
			expectedExists: false,
		},
		{
			name: "view",
			table: &catalog.TableInfo{
				FullName:  "main.sales.orders",
				TableType: catalog.TableTypeView,
			},
			expectedExists: true,
		},
		{
			name: "metric view",
			table: &catalog.TableInfo{
				FullName:  "main.sales.orders",
				TableType: catalog.TableTypeMetricView,
			},
			expectedExists: false,
			expectedErr:    `main.sales.orders exists as "METRIC_VIEW", not a view`,
		},
		{
			name:           "other error",
			err:            &apierr.APIError{StatusCode: 403, Message: "permission denied"},
			expectedExists: false,
			expectedErr:    "permission denied",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := mocks.NewMockWorkspaceClient(t)
			m.GetMockTablesAPI().EXPECT().GetByFullName(mock.Anything, "main.sales.orders").Return(tc.table, tc.err)

			exists, err := (&View{}).Exists(t.Context(), m.WorkspaceClient, "main.sales.orders")
			if tc.expectedErr != "" {
				assert.EqualError(t, err, tc.expectedErr)
			} else {
				assert.NoError(t, err)
			}
			assert.Equal(t, tc.expectedExists, exists)
		})
	}
}
