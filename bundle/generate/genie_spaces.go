package generate

import (
	"github.com/databricks/cli/libs/yamlutil"
	"github.com/databricks/databricks-sdk-go/service/dashboards"
	"go.yaml.in/yaml/v4"
)

func ConvertGenieSpaceToValue(genieSpace *dashboards.GenieSpace, filePath string) (*yaml.Node, error) {
	// Emit only the fields a user authors in a bundle. serialized_space is
	// written to a separate file and referenced via file_path, and output-only
	// fields (e.g. space_id, etag) must not appear in the generated config, so
	// we build the value field by field rather than marshaling the struct.
	dv := yamlutil.Mapping()
	yamlutil.Set(dv, "title", yamlutil.String(genieSpace.Title))
	yamlutil.Set(dv, "warehouse_id", yamlutil.String(genieSpace.WarehouseId))
	yamlutil.Set(dv, "file_path", yamlutil.String(filePath))

	if genieSpace.Description != "" {
		yamlutil.Set(dv, "description", yamlutil.String(genieSpace.Description))
	}

	if genieSpace.ParentPath != "" {
		yamlutil.Set(dv, "parent_path", yamlutil.String(ensureWorkspacePrefix(genieSpace.ParentPath)))
	}

	return dv, nil
}
