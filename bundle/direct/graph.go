package direct

import (
	"fmt"
	"maps"
	"slices"

	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/libs/dagrun"
)

func makeGraph(plan *deployplan.Plan) (*dagrun.Graph, error) {
	g := dagrun.NewGraph()

	// Add all nodes first
	for _, resourceKey := range slices.Sorted(maps.Keys(plan.Plan)) {
		g.AddNode(resourceKey)
	}

	// Add edges based on depends_on field.
	// For deletions, reverse direction so children are deleted before parents.
	for resourceKey, entry := range plan.Plan {
		if entry.DependsOn == nil {
			continue
		}

		isDelete := entry.Action == deployplan.Delete

		for _, dep := range entry.DependsOn {
			if _, exists := plan.Plan[dep.Node]; exists {
				if isDelete {
					g.AddDirectedEdge(resourceKey, dep.Node, dep.Label)
				} else {
					g.AddDirectedEdge(dep.Node, resourceKey, dep.Label)
				}
			} else if !isDelete {
				return nil, fmt.Errorf("invalid dependency %q, no such node %q", dep.Label, dep.Node)
			}
		}
	}

	return g, nil
}

// orderAfterFiles makes every other node of the apply wait for the files node. Resources read the
// synced files through literal paths under workspace.file_path, not through a reference to the
// node, so nothing in the plan orders them after the sync. The apply orders every resource after
// it, as the separate upload before the apply did, so a failed sync fails the deploy before any
// resource changes. The plan's own graph, which reports cycles, leaves these edges out.
func orderAfterFiles(g *dagrun.Graph, plan *deployplan.Plan) {
	files, ok := plan.Plan[deployplan.FilesKey]
	if !ok || files.Action == deployplan.Delete {
		return
	}
	for resourceKey := range plan.Plan {
		if resourceKey != deployplan.FilesKey {
			g.AddDirectedEdge(deployplan.FilesKey, resourceKey, "${"+deployplan.FilesKey+"}")
		}
	}
}
