package direct

import (
	"slices"
	"testing"

	"github.com/databricks/cli/bundle/deployplan"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func filesSuccessors(t *testing.T, plan *deployplan.Plan) []string {
	g, err := makeGraph(plan)
	require.NoError(t, err)
	orderAfterFiles(g, plan)

	var after []string
	for _, e := range g.Adj[deployplan.FilesKey] {
		after = append(after, e.To)
	}
	slices.Sort(after)
	return after
}

// Resources use the synced files through literal paths, so the apply orders every other node after
// the files node, deletes included, as the upload before the apply did.
func TestOrderAfterFiles(t *testing.T) {
	plan := deployplan.NewPlanDirect()
	plan.Plan[deployplan.FilesKey] = &deployplan.PlanEntry{Action: deployplan.Update}
	plan.Plan["resources.jobs.foo"] = &deployplan.PlanEntry{Action: deployplan.Create}
	plan.Plan["resources.jobs.bar"] = &deployplan.PlanEntry{Action: deployplan.Skip}
	plan.Plan["resources.jobs.gone"] = &deployplan.PlanEntry{Action: deployplan.Delete}

	assert.Equal(t, []string{"resources.jobs.bar", "resources.jobs.foo", "resources.jobs.gone"}, filesSuccessors(t, plan))
}

// A files node that is only dropped from the state orders nothing.
func TestOrderAfterFilesSkipsDeletedFiles(t *testing.T) {
	plan := deployplan.NewPlanDirect()
	plan.Plan[deployplan.FilesKey] = &deployplan.PlanEntry{Action: deployplan.Delete}
	plan.Plan["resources.jobs.foo"] = &deployplan.PlanEntry{Action: deployplan.Create}

	assert.Empty(t, filesSuccessors(t, plan))
}
