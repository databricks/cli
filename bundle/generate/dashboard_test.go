package generate_test

import (
	"testing"

	"github.com/databricks/cli/bundle/generate"
	"github.com/databricks/databricks-sdk-go/service/dashboards"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConvertDashboardPreservesParentPath(test *testing.T) {
	dashboard := &dashboards.Dashboard{
		DisplayName: "Example dashboard",
		ParentPath:  "/Workspace/Shared/custom-folder",
		WarehouseId: "warehouse-id",
	}
	value, err := generate.ConvertDashboardToValue(dashboard, "dashboard.lvdash.json")
	require.NoError(test, err)
	assert.Equal(test, dashboard.ParentPath, value.Get("parent_path").MustString())
	assert.Equal(test, "dashboard.lvdash.json", value.Get("file_path").MustString())
}
