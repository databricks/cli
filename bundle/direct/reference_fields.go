package direct

import (
	"maps"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/libs/structs/structaccess"
	"github.com/databricks/cli/libs/structs/structpath"
)

// UnknownReferenceField is a reference to a field that the target resource type does not have.
type UnknownReferenceField struct {
	// Reference is the reference without "${" and "}", e.g. "resources.volumes.bar.non_existent".
	Reference string

	// Path is the path in the config of the value that holds the reference.
	Path *structpath.PathNode

	Err error
}

// FindUnknownReferenceFields returns the references in the resources of configRoot that the plan
// rejects because the field they name exists neither in the state nor in the remote type of the
// target resource. It checks the references in the config of each node of plan, an offline plan of
// configRoot (see PlanOffline), that the plan does not delete (see extractReferences), not the
// ones a resource adds while preparing its input, with the plan's own check
// (checkReferenceFieldExists), so it finds only references the plan rejects too. It skips what the
// plan reports with another error: a nil plan (one that cannot be built), targets that are not
// planned, unparsable references and Terraform-only fields.
func FindUnknownReferenceFields(configRoot *config.Root, plan *deployplan.Plan) ([]UnknownReferenceField, error) {
	adapters, err := dresources.InitAll(nil)
	if err != nil {
		return nil, err
	}

	planned := plannedNodes(plan)

	var result []UnknownReferenceField
	for _, node := range slices.Sorted(maps.Keys(planned)) {
		adapter := adapters[config.GetResourceTypeFromKey(node)]
		// An error here is the plan's to report.
		nodePath, err := structpath.ParsePath(node)
		if err != nil {
			continue
		}
		stateType := adapter.StateType()
		// An error here is the plan's to report.
		_ = configRoot.WalkNodeReferences(node, func(fieldPath *structpath.PathNode, text string) {
			// As ExtractReferences: a reference resolves against the state type.
			if structaccess.ValidatePath(stateType, fieldPath) != nil {
				return
			}
			seen := make(map[string]bool)
			for _, ref := range structpath.References(text) {
				target := ref.Path
				if seen[target] || !strings.HasPrefix(target, "resources.") {
					continue
				}
				seen[target] = true
				if err := checkReference(adapters, planned, target); err != nil {
					result = append(result, UnknownReferenceField{
						Reference: target,
						Path:      joinPath(nodePath, fieldPath),
						Err:       err,
					})
				}
			}
		})
	}
	return result, nil
}

// joinPath is the path of field below the node at base.
func joinPath(base, field *structpath.PathNode) *structpath.PathNode {
	out := base
	for _, n := range field.AsSlice() {
		if i, ok := n.Index(); ok {
			out = structpath.NewIndex(out, i)
		} else if k, v, ok := n.KeyValue(); ok {
			out = structpath.NewKeyValue(out, k, v)
		} else if k, ok := n.StringKey(); ok {
			out = structpath.NewStringKey(out, k)
		}
	}
	return out
}

// plannedNodes returns the nodes of plan that it does not delete; none for a nil plan.
func plannedNodes(plan *deployplan.Plan) map[string]bool {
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
