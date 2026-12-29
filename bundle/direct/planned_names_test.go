package direct

import (
	"testing"

	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/libs/structs/structvar"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/stretchr/testify/assert"
)

func TestPlannedNames(t *testing.T) {
	b := &DeploymentBundle{}
	plan := &deployplan.Plan{Plan: map[string]*deployplan.PlanEntry{}}
	add := func(key string, action deployplan.ActionType, value any, refs map[string]string) {
		plan.Plan[key] = &deployplan.PlanEntry{Action: action}
		b.StateCache.Store(key, &structvar.StructVar{Value: value, Refs: refs})
	}
	add("resources.jobs.a", deployplan.Create, &jobs.JobSettings{Name: "shared"}, nil)
	add("resources.jobs.b", deployplan.Update, &jobs.JobSettings{Name: "shared"}, nil)
	add("resources.jobs.c", deployplan.Create, &jobs.JobSettings{Name: "solo"}, nil)
	// Skipped and deleted resources carry no stamp of this deploy, so they do not share a name.
	add("resources.jobs.d", deployplan.Skip, &jobs.JobSettings{Name: "solo"}, nil)
	add("resources.jobs.e", deployplan.Delete, &jobs.JobSettings{Name: "solo"}, nil)
	// Names are compared per type: a pipeline named like a job does not count.
	add("resources.pipelines.p", deployplan.Create, &dresources.PipelineState{Name: "solo"}, nil)
	add("resources.pipelines.q", deployplan.Create, &dresources.PipelineState{Name: "pending"}, map[string]string{"name": "${resources.jobs.c.name}"})

	names := b.plannedNames(plan)
	assert.False(t, names.Unique("jobs", "shared"))
	assert.True(t, names.Unique("jobs", "solo"))
	// A pipeline name that is resolved during the deploy could equal any other.
	assert.False(t, names.Unique("pipelines", "solo"))
}
