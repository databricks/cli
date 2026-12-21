package direct

import (
	"context"
	"maps"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/bundle/direct/dstate"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/dynvar"
	"github.com/databricks/cli/libs/structs/structpath"
)

// UnknownReferenceField is a reference to a field that the target resource type does not have.
type UnknownReferenceField struct {
	// Reference is the reference without "${" and "}", e.g. "resources.volumes.bar.non_existent".
	Reference string

	// Value is the config value that holds the reference.
	Value dyn.Value

	// Path is the path of Value in the config.
	Path dyn.Path

	Err error
}

// FindUnknownReferenceFields returns the references in the resources of configRoot that the plan
// rejects because the field they name exists neither in the state nor in the remote type of the
// target resource. It checks the references in the config of each node (see extractReferences),
// not the ones a resource adds while preparing its input, with the plan's own check
// (checkReferenceFieldExists), so it finds only references the plan rejects too.
// It checks only the nodes makePlan plans against db (nil when the state is not read), and skips
// what the plan reports with another error: targets that are not planned, configs makePlan
// rejects, unparsable references and Terraform-only fields.
func FindUnknownReferenceFields(ctx context.Context, configRoot *config.Root, db *dstate.Database) ([]UnknownReferenceField, error) {
	adapters, err := dresources.InitAll(nil)
	if err != nil {
		return nil, err
	}

	planned := plannedNodes(ctx, configRoot, db)

	var result []UnknownReferenceField
	for _, node := range slices.Sorted(maps.Keys(planned)) {
		adapter := adapters[config.GetResourceTypeFromKey(node)]
		// An error here is the plan's to report.
		_ = walkReferences(configRoot.Value(), node, adapter.StateType(), func(path dyn.Path, _ *structpath.PathNode, v dyn.Value, ref dynvar.Ref) {
			seen := make(map[string]bool)
			for _, target := range ref.References() {
				if seen[target] || !strings.HasPrefix(target, "resources.") {
					continue
				}
				seen[target] = true
				if err := checkReference(adapters, planned, target); err != nil {
					result = append(result, UnknownReferenceField{
						Reference: target,
						Value:     v,
						Path:      path,
						Err:       err,
					})
				}
			}
		})
	}
	return result, nil
}

// plannedNodes returns the nodes the plan includes and does not delete (see planOffline); none
// when the plan cannot be built.
func plannedNodes(ctx context.Context, configRoot *config.Root, db *dstate.Database) map[string]bool {
	plan := planOffline(ctx, configRoot, db)
	if plan == nil {
		return nil
	}
	planned := make(map[string]bool)
	for node, entry := range plan.Plan {
		if entry.Action != deployplan.Delete {
			planned[node] = true
		}
	}
	return planned
}

// checkReference returns the plan's error for a reference to a field that the target resource type
// does not have, or nil, also when the plan reports the reference with another error.
func checkReference(adapters map[string]*dresources.Adapter, planned map[string]bool, target string) error {
	path, err := structpath.ParsePath(target)
	if err != nil {
		return nil //nolint:nilerr // the plan reports an unparsable reference
	}
	targetResourceKey, targetGroup, fieldPath, err := referenceTarget(path)
	if err != nil {
		return nil //nolint:nilerr // TFOnlyReferences reports Terraform-only fields
	}
	if fieldPath == nil || !planned[targetResourceKey] {
		return nil
	}
	return checkReferenceFieldExists(adapters[targetGroup], fieldPath, path)
}
