package direct

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/bundle/terraform_dabs_map"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/dynvar"
	"github.com/databricks/cli/libs/structs/structpath"
)

// checkReferenceTargets reports references to resources that are not defined in the config.
// Config validation does not check ${resources...} references, so such a reference reaches
// the planner. If the target is still in the state (it was removed from the config since the
// last deploy), the planner plans it for deletion and has no new state to read the field from.
//
// A reference to the id of a resource planned for deletion is left to
// [deployplan.Plan.CheckReferencesToDeleted]: its resolution is delayed until apply, so it
// only matters when the referring resource stays in the plan after --select. When another
// reference already fails the plan, the id ones are reported with it, so that one run lists
// every reference to fix.
func checkReferenceTargets(configRoot *config.Root, plan *deployplan.Plan) error {
	found, failsPlan := findReferenceTargetErrors(configRoot, plan)
	if !failsPlan {
		return nil
	}
	errs := make([]error, 0, len(found))
	for _, f := range found {
		errs = append(errs, f.Err)
	}
	return errors.Join(errs...)
}

// referenceTargetError is a reference from Node to dep.Node, a resource that is not defined in
// the config or is planned for deletion.
type referenceTargetError struct {
	Node string
	Dep  deployplan.DependsOnEntry
	Err  error
}

// findReferenceTargetErrors returns what [checkReferenceTargets] reports, and whether those
// references fail the plan (false when they are only id references to deleted resources).
func findReferenceTargetErrors(configRoot *config.Root, plan *deployplan.Plan) ([]referenceTargetError, bool) {
	// Destroy plans without a config: every entry is a delete.
	if configRoot == nil || plan == nil {
		return nil, false
	}

	var found []referenceTargetError
	failsPlan := false
	for _, node := range slices.Sorted(maps.Keys(plan.Plan)) {
		entry := plan.Plan[node]
		if entry.Action == deployplan.Delete {
			continue
		}
		for _, dep := range entry.DependsOn {
			target := plan.Plan[dep.Node]
			switch {
			case target == nil:
				// A Terraform-style reference (e.g. ${databricks_pipeline.x.id}) names no
				// resource node, and a target that is in the config but has no plan entry
				// (e.g. empty grants) is not a missing resource; makeGraph reports both.
				if dep.Node == "" {
					continue
				}
				targetPath, err := dyn.NewPathFromString(dep.Node)
				if err != nil {
					continue
				}
				if v, _ := dyn.GetByPath(configRoot.Value(), targetPath); v.IsValid() {
					continue
				}
				found = append(found, referenceTargetError{
					Node: node,
					Dep:  dep,
					Err:  fmt.Errorf("cannot plan %s: %s refers to %s, which is not defined in the bundle configuration", node, dep.Label, dep.Node),
				})
				failsPlan = true
			case target.Action == deployplan.Delete:
				found = append(found, referenceTargetError{
					Node: node,
					Dep:  dep,
					Err:  deployplan.ReferenceToDeletedError(node, dep),
				})
				if !isIDReference(dep.Label) {
					failsPlan = true
				}
			}
		}
	}
	return found, failsPlan
}

// MissingReferenceTarget is a reference to a resource that is not defined in the config or is
// planned for deletion, which the plan rejects.
type MissingReferenceTarget struct {
	// Node is the resource that holds the reference.
	Node string

	// Target is the resource the reference names, e.g. "resources.catalogs.bar".
	Target string

	// Value is the config value that holds the reference, and Path its path in the config. They
	// are empty for a reference the config does not hold, such as lifecycle.depends_on.
	Value dyn.Value
	Path  dyn.Path

	// ID is set when the reference reads the target's id, and Deleted when the target is planned
	// for deletion.
	ID      bool
	Deleted bool

	// Err is the plan's error for the reference.
	Err error
}

// FindMissingReferenceTargets returns the references in the resources of configRoot that the plan
// of [DeploymentBundle.CalculatePlan] rejects because their target resource is not defined in the
// config or is planned for deletion, with the same errors (see checkReferenceTargets), for plan,
// an offline plan of configRoot (see PlanOffline). Each reference comes once per config value that
// holds it.
//
// The plan rejects all of them when one of them fails it (see [MissingReferenceTarget.FailsPlan]);
// otherwise [deployplan.Plan.CheckReferencesToDeleted] rejects the ones that stay in the plan after
// --select.
func FindMissingReferenceTargets(configRoot *config.Root, plan *deployplan.Plan) (result []MissingReferenceTarget, err error) {
	found, _ := findReferenceTargetErrors(configRoot, plan)
	if len(found) == 0 {
		return nil, nil
	}

	adapters, err := dresources.InitAll(nil)
	if err != nil {
		return nil, err
	}

	for _, f := range found {
		target := plan.Plan[f.Dep.Node]
		deleted := target != nil && target.Action == deployplan.Delete
		id := isIDReference(f.Dep.Label)
		n := len(result)
		adapter := adapters[config.GetResourceTypeFromKey(f.Node)]
		if adapter != nil {
			// An error here is the plan's to report.
			_ = walkReferences(configRoot.Value(), f.Node, adapter.StateType(), func(path dyn.Path, _ *structpath.PathNode, v dyn.Value, ref dynvar.Ref) {
				for _, target := range ref.References() {
					if "${"+target+"}" == f.Dep.Label {
						result = append(result, MissingReferenceTarget{Node: f.Node, Target: f.Dep.Node, Value: v, Path: path, ID: id, Deleted: deleted, Err: f.Err})
						return
					}
				}
			})
		}
		// A reference the adapter registers itself, under a state path the config does not
		// have (e.g. a secret scope ACL's principal, from user_name), is found by its value in
		// the node's config.
		for _, loc := range findReferenceInConfig(configRoot.Value(), f.Node, f.Dep.Label) {
			if !slices.ContainsFunc(result[n:], func(r MissingReferenceTarget) bool { return r.Path.Equal(loc.path) }) {
				result = append(result, MissingReferenceTarget{Node: f.Node, Target: f.Dep.Node, Value: loc.value, Path: loc.path, ID: id, Deleted: deleted, Err: f.Err})
			}
		}
		if len(result) == n {
			result = append(result, MissingReferenceTarget{Node: f.Node, Target: f.Dep.Node, ID: id, Deleted: deleted, Err: f.Err})
		}
	}
	// By resource, then in config path order, so the order does not depend on DependsOn.
	slices.SortStableFunc(result, func(a, b MissingReferenceTarget) int {
		if c := strings.Compare(a.Node, b.Node); c != 0 {
			return c
		}
		return comparePaths(a.Path, b.Path)
	})
	return result, nil
}

// comparePaths orders paths component by component, indexes as numbers, so tasks[2] comes before
// tasks[10].
func comparePaths(a, b dyn.Path) int {
	for i := range min(len(a), len(b)) {
		if c := strings.Compare(a[i].Key(), b[i].Key()); c != 0 {
			return c
		}
		if c := cmp.Compare(a[i].Index(), b[i].Index()); c != 0 {
			return c
		}
	}
	return cmp.Compare(len(a), len(b))
}

type configReference struct {
	path  dyn.Path
	value dyn.Value
}

// findReferenceInConfig returns the values in the config of node, not in its permissions or grants
// nodes, that hold label, e.g. "${resources.jobs.a.name}".
func findReferenceInConfig(root dyn.Value, node, label string) []configReference {
	path, err := dyn.NewPathFromString(node)
	if err != nil {
		return nil
	}
	val, err := dyn.GetByPath(root, path)
	if err != nil {
		return nil
	}
	nodeType := config.GetResourceTypeFromKey(node)
	var result []configReference
	_ = dyn.WalkReadOnly(val, func(p dyn.Path, v dyn.Value) error {
		fullPath := append(slices.Clone(path), p...)
		if config.GetResourceTypeFromKey(fullPath.String()) != nodeType {
			return nil
		}
		ref, ok := dynvar.NewRef(v)
		if !ok {
			return nil
		}
		if slices.ContainsFunc(ref.References(), func(target string) bool { return "${"+target+"}" == label }) {
			result = append(result, configReference{path: fullPath, value: v})
		}
		return nil
	})
	return result
}

// FailsPlan reports whether the plan rejects the reference by itself; it accepts an id reference
// to a deleted resource, unless another reference fails it.
func (m MissingReferenceTarget) FailsPlan() bool {
	return !m.ID || !m.Deleted
}

// isIDReference reports whether ref ("${resources.<type>.<name>...}") reads the target's
// id, after the same Terraform-style path translation as [DeploymentBundle.LookupReferencePreDeploy]
// (e.g. "spec.id" of a postgres project is its "id").
func isIDReference(ref string) bool {
	path, err := structpath.ParsePath(strings.TrimSuffix(strings.TrimPrefix(ref, "${"), "}"))
	if err != nil {
		return false
	}
	targetKey, fieldPath := splitResourcePath(path)
	fieldPath, err = terraform_dabs_map.TerraformPathToDABs(config.GetResourceTypeFromKey(targetKey), fieldPath)
	return err == nil && fieldPath.String() == "id"
}
