package statemgmt

import (
	"strings"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/deploy/terraform"
)

// reverseInterpolate returns a copy of the configuration with terraform-style resource
// references converted to bundle-style.
// Example: ${databricks_pipeline.my_etl.id} → ${resources.pipelines.my_etl.id}
func reverseInterpolate(root *config.Root) (*config.Root, error) {
	return root.WithReferencesRewritten(bundleReference)
}

// bundleReference returns the bundle-style reference for the path of a terraform-style
// one, and false for any other path.
func bundleReference(path string) (string, bool) {
	// Need at least 2 components: resource_type.resource_name
	end := strings.IndexAny(path, ".[")
	if end < 0 {
		return "", false
	}

	resourceType := path[:end]
	isAlreadyBundleFormat := resourceType == "resources"
	if isAlreadyBundleFormat {
		return "", false
	}

	bundleGroup, ok := terraform.TerraformToGroupName[resourceType]
	if !ok {
		return "", false
	}

	// Reconstruct path in bundle format:
	// databricks_pipeline.my_pipeline.id → resources.pipelines.my_pipeline.id
	return "${resources." + bundleGroup + path[end:] + "}", true
}
