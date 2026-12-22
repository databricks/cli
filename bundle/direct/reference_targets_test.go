package direct

import (
	"testing"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestIsIDReference(t *testing.T) {
	for ref, want := range map[string]bool{
		"${resources.jobs.foo.id}":                   true,
		"${resources.jobs.foo.name}":                 false,
		"${resources.jobs.foo.tasks[0].id}":          false,
		"${resources.postgres_projects.p.spec.id}":   true,
		"${resources.postgres_projects.p.id}":        true,
		"${resources.schemas.s.grants[0].principal}": false,
		"not a reference":                            false,
	} {
		assert.Equal(t, want, isIDReference(ref), ref)
	}
}

// A reference to the id of a resource planned for deletion is left to the check after
// --select, also when it is spelled the Terraform way.
func TestCheckReferenceTargetsLeavesIDReferences(t *testing.T) {
	for label, wantErr := range map[string]bool{
		"${resources.postgres_projects.p.id}":      false,
		"${resources.postgres_projects.p.spec.id}": false,
		"${resources.postgres_projects.p.name}":    true,
	} {
		plan := deployplan.NewPlanDirect()
		plan.Plan["resources.postgres_projects.p"] = &deployplan.PlanEntry{Action: deployplan.Delete}
		plan.Plan["resources.jobs.live"] = &deployplan.PlanEntry{
			DependsOn: []deployplan.DependsOnEntry{{Node: "resources.postgres_projects.p", Label: label}},
		}
		err := checkReferenceTargets(&config.Root{}, plan)
		if wantErr {
			assert.ErrorContains(t, err, label+" refers to resources.postgres_projects.p, which was removed", label)
		} else {
			assert.NoError(t, err, label)
		}
	}
}

// A Terraform-style reference has no resource node; it is left to makeGraph, which
// reports it, instead of being reported as a resource missing from the config.
func TestCheckReferenceTargetsLeavesTerraformReferences(t *testing.T) {
	plan := deployplan.NewPlanDirect()
	plan.Plan["resources.jobs.live"] = &deployplan.PlanEntry{
		DependsOn: []deployplan.DependsOnEntry{{Node: "", Label: "${databricks_pipeline.x.id}"}},
	}
	assert.NoError(t, checkReferenceTargets(&config.Root{}, plan))
}

// When a field reference fails the plan, the id references to deleted resources are
// reported with it, so that one run lists every reference to fix.
func TestCheckReferenceTargetsReportsIDReferencesWithFieldReference(t *testing.T) {
	plan := deployplan.NewPlanDirect()
	plan.Plan["resources.jobs.gone"] = &deployplan.PlanEntry{Action: deployplan.Delete}
	plan.Plan["resources.jobs.by_id"] = &deployplan.PlanEntry{
		DependsOn: []deployplan.DependsOnEntry{{Node: "resources.jobs.gone", Label: "${resources.jobs.gone.id}"}},
	}
	plan.Plan["resources.jobs.by_name"] = &deployplan.PlanEntry{
		DependsOn: []deployplan.DependsOnEntry{{Node: "resources.jobs.gone", Label: "${resources.jobs.gone.name}"}},
	}
	err := checkReferenceTargets(&config.Root{}, plan)
	assert.ErrorContains(t, err, "cannot plan resources.jobs.by_name: ${resources.jobs.gone.name} refers to resources.jobs.gone")
	assert.ErrorContains(t, err, "cannot plan resources.jobs.by_id: ${resources.jobs.gone.id} refers to resources.jobs.gone")
}

// A target is read by its node key, so a key with a space is found when it is in the
// config and reported when it is not.
func TestCheckReferenceTargetsReadsSpacedKeys(t *testing.T) {
	plan := deployplan.NewPlanDirect()
	plan.Plan["resources.jobs.live"] = &deployplan.PlanEntry{
		DependsOn: []deployplan.DependsOnEntry{{Node: "resources.jobs.my job", Label: "${resources.jobs.my job.name}"}},
	}
	err := checkReferenceTargets(&config.Root{}, plan)
	assert.ErrorContains(t, err, "refers to resources.jobs.my job, which is not defined in the bundle configuration")

	root, diags := config.LoadFromBytes("databricks.yml", []byte(`resources:
  jobs:
    "my job": {name: "x"}
`))
	require.NoError(t, diags.Error())
	assert.NoError(t, checkReferenceTargets(root, plan))
}
