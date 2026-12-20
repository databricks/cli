package generate

import (
	"github.com/databricks/cli/libs/yamlutil"
	"github.com/databricks/databricks-sdk-go/service/dashboards"
	"go.yaml.in/yaml/v4"
)

func ConvertDashboardToValue(dashboard *dashboards.Dashboard, filePath string) (*yaml.Node, error) {
	// The majority of fields of the dashboard struct are read-only.
	// We copy the relevant fields manually.
	dv := yamlutil.Mapping()
	yamlutil.Set(dv, "display_name", yamlutil.String(dashboard.DisplayName))
	yamlutil.Set(dv, "warehouse_id", yamlutil.String(dashboard.WarehouseId))
	yamlutil.Set(dv, "file_path", yamlutil.String(filePath))

	return dv, nil
}
