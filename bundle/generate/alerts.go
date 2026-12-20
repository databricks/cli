package generate

import (
	"github.com/databricks/cli/libs/yamlutil"
	"github.com/databricks/databricks-sdk-go/service/sql"
	"go.yaml.in/yaml/v4"
)

func ConvertAlertToValue(alert *sql.AlertV2, filePath string) (*yaml.Node, error) {
	// The majority of fields of the alert struct are present in .dbalert.json file.
	// We copy the relevant fields manually.
	dv := yamlutil.Mapping()
	yamlutil.Set(dv, "display_name", yamlutil.String(alert.DisplayName))
	yamlutil.Set(dv, "warehouse_id", yamlutil.String(alert.WarehouseId))
	yamlutil.Set(dv, "file_path", yamlutil.String(filePath))

	return dv, nil
}
