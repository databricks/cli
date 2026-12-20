package generate

import (
	"github.com/databricks/cli/libs/yamlutil"
	"go.yaml.in/yaml/v4"
)

// resourceConfig wraps the configuration of one resource in the
// resources.<group>.<key> mappings of a bundle configuration file.
func resourceConfig(group, key string, value *yaml.Node) *yaml.Node {
	byKey := yamlutil.Mapping()
	yamlutil.Set(byKey, key, value)
	byGroup := yamlutil.Mapping()
	yamlutil.Set(byGroup, group, byKey)
	root := yamlutil.Mapping()
	yamlutil.Set(root, "resources", byGroup)
	return root
}
