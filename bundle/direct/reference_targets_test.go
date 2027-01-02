package direct

import (
	"slices"
	"testing"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct/dstate"
	"github.com/databricks/cli/libs/structs/structpath"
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

func TestFindMissingReferenceTargets(t *testing.T) {
	root, diags := config.LoadFromBytes("databricks.yml", []byte(`
resources:
  jobs:
    live:
      name: "${resources.jobs.absent.name}"
      description: "${resources.jobs.gone.name} ${resources.jobs.gone.name}"
      tags:
        k: "${resources.jobs.gone.name}"
    by_id: {name: "${resources.jobs.gone.id}"}
`))
	require.Empty(t, diags)
	db := &dstate.Database{State: map[string]dstate.ResourceEntry{"resources.jobs.gone": {ID: "1"}}}

	found := FindMissingReferenceTargets(root, PlanOffline(t.Context(), root, db))
	var got []string
	for _, f := range found {
		got = append(got, f.Path.String()+" -> "+f.Target)
	}
	// Each config value that holds a reference, also the id one, which the plan reports with the others.
	assert.Equal(t, []string{
		"resources.jobs.by_id.name -> resources.jobs.gone",
		"resources.jobs.live.description -> resources.jobs.gone",
		"resources.jobs.live.name -> resources.jobs.absent",
		"resources.jobs.live.tags.k -> resources.jobs.gone",
	}, got)
	assert.EqualError(t, found[2].Err, "cannot plan resources.jobs.live: ${resources.jobs.absent.name} refers to resources.jobs.absent, which is not defined in the bundle configuration")
	assert.EqualError(t, found[0].Err, "cannot plan resources.jobs.by_id: ${resources.jobs.gone.id} refers to resources.jobs.gone, which was removed from the bundle configuration and is planned for deletion; remove the reference, remove resources.jobs.by_id too, or add resources.jobs.gone back to the configuration")
}

// Id references to deleted resources alone do not fail the plan.
func TestFindMissingReferenceTargetsOnlyIDReferences(t *testing.T) {
	root, diags := config.LoadFromBytes("databricks.yml", []byte(`
resources:
  jobs:
    by_id: {name: "${resources.jobs.gone.id}"}
`))
	require.Empty(t, diags)
	db := &dstate.Database{State: map[string]dstate.ResourceEntry{"resources.jobs.gone": {ID: "1"}}}

	found := FindMissingReferenceTargets(root, PlanOffline(t.Context(), root, db))
	require.Len(t, found, 1)
	assert.False(t, found[0].FailsPlan())
	assert.Equal(t, "resources.jobs.by_id.name", found[0].Path.String())
}

// A secret scope ACL's principal is a reference its adapter registers under a state path the config
// does not have; each config value that holds it gets its own location.
func TestFindMissingReferenceTargetsSecretScopeACLs(t *testing.T) {
	root, diags := config.LoadFromBytes("databricks.yml", []byte(`
resources:
  secret_scopes:
    s:
      name: s
      permissions:
        - {level: READ, user_name: "${resources.jobs.gone.name}"}
        - {level: READ, group_name: "${resources.jobs.gone.name}"}
        - {level: READ, service_principal_name: "${resources.jobs.gone.name}"}
`))
	require.Empty(t, diags)

	found := FindMissingReferenceTargets(root, PlanOffline(t.Context(), root, nil))
	var got []string
	for _, f := range found {
		got = append(got, f.Path.String())
		assert.NotEmpty(t, f.Locations, f.Path.String())
	}
	assert.Equal(t, []string{
		"resources.secret_scopes.s.permissions[0].user_name",
		"resources.secret_scopes.s.permissions[1].group_name",
		"resources.secret_scopes.s.permissions[2].service_principal_name",
	}, got)
}

func TestComparePaths(t *testing.T) {
	paths := []string{"a.tasks[10].x", "a.tasks[2].x", "a.name", "a.tasks[2]"}
	parsed := make([]*structpath.PathNode, len(paths))
	for i, p := range paths {
		parsed[i] = structpath.MustParsePath(p)
	}
	slices.SortFunc(parsed, comparePaths)
	var got []string
	for _, p := range parsed {
		got = append(got, p.String())
	}
	assert.Equal(t, []string{"a.name", "a.tasks[2]", "a.tasks[2].x", "a.tasks[10].x"}, got)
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
