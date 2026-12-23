package direct

import (
	"reflect"
	"slices"

	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/libs/structs/structdiff"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/databricks-sdk-go/service/postgres"
)

func isPostgresSpec(state any) bool {
	switch state.(type) {
	case *dresources.PostgresProjectState, *dresources.PostgresBranchState, *dresources.PostgresEndpointState, *dresources.PostgresRoleState:
		return true
	}
	return false
}

// A missing remote object and a local child edit must use the same paths. Otherwise
// the child's narrow update mask drops the parent and leaves configured siblings unowned.
func expandPostgresRepairChanges(localDiff, remoteDiff []structdiff.Change) ([]structdiff.Change, error) {
	var result []structdiff.Change
	for _, ch := range remoteDiff {
		switch ch.New.(type) {
		case postgres.ProjectDefaultEndpointSettings, postgres.RoleAttributes:
			if ch.Old == nil && slices.ContainsFunc(localDiff, func(local structdiff.Change) bool {
				return local.Path.Len() > ch.Path.Len() && local.Path.HasPrefix(ch.Path)
			}) {
				// Diffing against an empty object preserves explicit false, treats maps
				// atomically, and leaves opaque SDK durations intact.
				children, err := structdiff.GetStructDiff(reflect.Zero(reflect.TypeOf(ch.New)).Interface(), ch.New, nil)
				if err != nil {
					return nil, err
				}
				for _, child := range children {
					child.Path, err = structpath.ParsePath(ch.Path.String() + "." + child.Path.String())
					if err != nil {
						return nil, err
					}
					result = append(result, child)
				}
				continue
			}
		}
		result = append(result, ch)
	}
	return result, nil
}
