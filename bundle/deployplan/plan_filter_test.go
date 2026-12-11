package deployplan_test

import (
	"slices"
	"testing"

	"github.com/databricks/cli/bundle/deployplan"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func planWithDeps() *deployplan.Plan {
	p := deployplan.NewPlanDirect()
	p.Plan["resources.jobs.foo"] = &deployplan.PlanEntry{
		DependsOn: []deployplan.DependsOnEntry{{Node: "resources.jobs.bar"}},
	}
	p.Plan["resources.jobs.bar"] = &deployplan.PlanEntry{
		DependsOn: []deployplan.DependsOnEntry{{Node: "resources.jobs.baz"}},
	}
	p.Plan["resources.jobs.baz"] = &deployplan.PlanEntry{}
	p.Plan["resources.jobs.independent"] = &deployplan.PlanEntry{}
	return p
}

func planWithGrants() *deployplan.Plan {
	p := deployplan.NewPlanDirect()
	p.Plan["resources.schemas.bronze"] = &deployplan.PlanEntry{}
	// Sub-nodes depend on the parent (to resolve full_name), not the other way around.
	p.Plan["resources.schemas.bronze.grants"] = &deployplan.PlanEntry{
		DependsOn: []deployplan.DependsOnEntry{{Node: "resources.schemas.bronze"}},
	}
	p.Plan["resources.schemas.bronze.permissions"] = &deployplan.PlanEntry{
		DependsOn: []deployplan.DependsOnEntry{{Node: "resources.schemas.bronze"}},
	}
	p.Plan["resources.schemas.silver"] = &deployplan.PlanEntry{}
	p.Plan["resources.schemas.silver.grants"] = &deployplan.PlanEntry{
		DependsOn: []deployplan.DependsOnEntry{{Node: "resources.schemas.silver"}},
	}
	return p
}

func TestFilterToSelected_Direct(t *testing.T) {
	p := planWithDeps()
	require.NoError(t, p.FilterToSelected(t.Context(), []string{"jobs.foo"}))
	assert.Contains(t, p.Plan, "resources.jobs.foo")
	assert.Contains(t, p.Plan, "resources.jobs.bar")
	assert.Contains(t, p.Plan, "resources.jobs.baz")
	assert.NotContains(t, p.Plan, "resources.jobs.independent")
	assert.Equal(t, 1, p.NotSelected)
}

func TestFilterToSelected_NoDeps(t *testing.T) {
	p := planWithDeps()
	require.NoError(t, p.FilterToSelected(t.Context(), []string{"jobs.baz"}))
	assert.Contains(t, p.Plan, "resources.jobs.baz")
	assert.NotContains(t, p.Plan, "resources.jobs.foo")
	assert.NotContains(t, p.Plan, "resources.jobs.bar")
	assert.NotContains(t, p.Plan, "resources.jobs.independent")
	assert.Equal(t, 3, p.NotSelected)
}

func TestFilterToSelected_Multiple(t *testing.T) {
	p := planWithDeps()
	require.NoError(t, p.FilterToSelected(t.Context(), []string{"jobs.baz", "jobs.independent"}))
	assert.Contains(t, p.Plan, "resources.jobs.baz")
	assert.Contains(t, p.Plan, "resources.jobs.independent")
	assert.NotContains(t, p.Plan, "resources.jobs.foo")
	assert.NotContains(t, p.Plan, "resources.jobs.bar")
	assert.Equal(t, 2, p.NotSelected)
}

func TestFilterToSelected_Unqualified(t *testing.T) {
	p := planWithDeps()
	require.NoError(t, p.FilterToSelected(t.Context(), []string{"baz"}))
	assert.Contains(t, p.Plan, "resources.jobs.baz")
	assert.NotContains(t, p.Plan, "resources.jobs.foo")
	assert.Equal(t, 3, p.NotSelected)
}

func TestFilterToSelected_IncludesGrantsAndPermissions(t *testing.T) {
	p := planWithGrants()
	require.NoError(t, p.FilterToSelected(t.Context(), []string{"schemas.bronze"}))
	assert.Contains(t, p.Plan, "resources.schemas.bronze")
	assert.Contains(t, p.Plan, "resources.schemas.bronze.grants")
	assert.Contains(t, p.Plan, "resources.schemas.bronze.permissions")
	assert.NotContains(t, p.Plan, "resources.schemas.silver")
	assert.NotContains(t, p.Plan, "resources.schemas.silver.grants")
}

func TestFilterToSelected_MissingSubNodesAreSkipped(t *testing.T) {
	p := planWithGrants()
	// silver has grants but no permissions node; selecting it must not fail.
	require.NoError(t, p.FilterToSelected(t.Context(), []string{"schemas.silver"}))
	assert.Contains(t, p.Plan, "resources.schemas.silver")
	assert.Contains(t, p.Plan, "resources.schemas.silver.grants")
	assert.NotContains(t, p.Plan, "resources.schemas.silver.permissions")
	assert.NotContains(t, p.Plan, "resources.schemas.bronze")
}

// A grants/permissions sub-node is not addressable via --select.
func TestFilterToSelected_SubNodeNotSelectable(t *testing.T) {
	p := planWithGrants()
	err := p.FilterToSelected(t.Context(), []string{"schemas.bronze.grants"})
	assert.ErrorContains(t, err, "no such resource: schemas.bronze.grants")
}

func TestFilterToSelected_Missing(t *testing.T) {
	p := planWithDeps()
	assert.ErrorContains(t, p.FilterToSelected(t.Context(), []string{"nope"}), "no such resource: nope")
	assert.ErrorContains(t, p.FilterToSelected(t.Context(), []string{"jobs.nope"}), "no such resource: jobs.nope")
}

// A resource planned for deletion (removed from config, present in state) is
// selectable just like a created or updated one.
func TestFilterToSelected_Deletion(t *testing.T) {
	p := deployplan.NewPlanDirect()
	p.Plan["resources.jobs.keep"] = &deployplan.PlanEntry{}
	p.Plan["resources.jobs.gone"] = &deployplan.PlanEntry{Action: deployplan.Delete}

	require.NoError(t, p.FilterToSelected(t.Context(), []string{"jobs.gone"}))
	assert.Contains(t, p.Plan, "resources.jobs.gone")
	assert.NotContains(t, p.Plan, "resources.jobs.keep")
	assert.Equal(t, 1, p.NotSelected)
}

// An unqualified selector matching a created resource of one type and a deleted
// resource of another is ambiguous and must be reported, not silently resolved.
func TestFilterToSelected_AmbiguousAcrossCreateAndDelete(t *testing.T) {
	p := deployplan.NewPlanDirect()
	p.Plan["resources.jobs.thing"] = &deployplan.PlanEntry{}
	p.Plan["resources.pipelines.thing"] = &deployplan.PlanEntry{Action: deployplan.Delete}

	err := p.FilterToSelected(t.Context(), []string{"thing"})
	assert.ErrorContains(t, err, "ambiguous resource: thing")
	assert.ErrorContains(t, err, "jobs.thing, pipelines.thing")
	assert.ErrorContains(t, err, "use a qualified name to disambiguate")
}

// A resource present in both config and state (any redeploy) appears as a duplicate
// key; ResolveSelectors collapses it so an unqualified selector is not falsely
// ambiguous against itself.
func TestResolveSelectors_DeduplicatesKeys(t *testing.T) {
	keys := []string{"resources.jobs.foo", "resources.jobs.foo"}
	resolved, err := deployplan.ResolveSelectors(slices.Values(keys), []string{"foo"})
	require.NoError(t, err)
	assert.Equal(t, []string{"resources.jobs.foo"}, resolved)
}

// Internal resource types (internal_immutable_snapshots) are not --select-addressable
// and must not resolve a selector, make an unqualified name ambiguous, or leak into an
// error — even when a user resource shares the internal resource's name.
func TestResolveSelectors_IgnoresInternalTypes(t *testing.T) {
	keys := []string{"resources.jobs.immutable", "resources.internal_immutable_snapshots.immutable"}

	// Unqualified: resolves to the user resource, not ambiguous.
	resolved, err := deployplan.ResolveSelectors(slices.Values(keys), []string{"immutable"})
	require.NoError(t, err)
	assert.Equal(t, []string{"resources.jobs.immutable"}, resolved)

	// Qualified internal type: not selectable.
	_, err = deployplan.ResolveSelectors(slices.Values(keys), []string{"internal_immutable_snapshots.immutable"})
	assert.ErrorContains(t, err, "no such resource")

	// Ambiguity error must not mention the internal type.
	keys2 := []string{"resources.jobs.immutable", "resources.pipelines.immutable", "resources.internal_immutable_snapshots.immutable"}
	_, err = deployplan.ResolveSelectors(slices.Values(keys2), []string{"immutable"})
	require.Error(t, err)
	assert.ErrorContains(t, err, "jobs.immutable")
	assert.NotContains(t, err.Error(), "internal_immutable_snapshots")
}

// A pattern resolves to every top-level resource it matches, sorted. Duplicate keys
// collapse, and grants/permissions sub-nodes are not listed (FilterToSelected adds them).
func TestResolveSelectors_Pattern(t *testing.T) {
	keys := []string{"resources.jobs.etl_daily", "resources.jobs.etl_daily", "resources.jobs.etl_daily.permissions", "resources.jobs.report", "resources.jobs.cleanup_etl", "resources.pipelines.etl_raw", "resources.pipelines.ingest", "resources.schemas.bronze", "resources.schemas.bronze.grants", "resources.internal_immutable_snapshots.etl_snap"}
	tests := []struct {
		selector string
		want     []string
	}{
		{
			selector: "jobs.*",
			want: []string{
				"resources.jobs.cleanup_etl",
				"resources.jobs.etl_daily",
				"resources.jobs.report",
			},
		},
		{
			selector: "jobs.etl_*",
			want:     []string{"resources.jobs.etl_daily"},
		},
		{
			selector: "jobs.*_etl",
			want:     []string{"resources.jobs.cleanup_etl"},
		},
		{
			selector: "jobs.*etl*",
			want: []string{
				"resources.jobs.cleanup_etl",
				"resources.jobs.etl_daily",
			},
		},
		{
			selector: "jobs.e*_*y",
			want:     []string{"resources.jobs.etl_daily"},
		},
		// Without a type, the pattern matches names across all (non-internal) types.
		{
			selector: "etl_*",
			want: []string{
				"resources.jobs.etl_daily",
				"resources.pipelines.etl_raw",
			},
		},
		{
			selector: "*etl*",
			want: []string{
				"resources.jobs.cleanup_etl",
				"resources.jobs.etl_daily",
				"resources.pipelines.etl_raw",
			},
		},
		{
			selector: "e*l*a*",
			want: []string{
				"resources.jobs.etl_daily",
				"resources.pipelines.etl_raw",
			},
		},
		{
			selector: "*",
			want: []string{
				"resources.jobs.cleanup_etl",
				"resources.jobs.etl_daily",
				"resources.jobs.report",
				"resources.pipelines.etl_raw",
				"resources.pipelines.ingest",
				"resources.schemas.bronze",
			},
		},
		// The type may be a pattern too.
		{
			selector: "*.etl_*",
			want: []string{
				"resources.jobs.etl_daily",
				"resources.pipelines.etl_raw",
			},
		},
		{
			selector: "p*.*",
			want: []string{
				"resources.pipelines.etl_raw",
				"resources.pipelines.ingest",
			},
		},
		{
			selector: "*s.bronze",
			want:     []string{"resources.schemas.bronze"},
		},
		{
			selector: "*.*",
			want: []string{
				"resources.jobs.cleanup_etl",
				"resources.jobs.etl_daily",
				"resources.jobs.report",
				"resources.pipelines.etl_raw",
				"resources.pipelines.ingest",
				"resources.schemas.bronze",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.selector, func(t *testing.T) {
			resolved, err := deployplan.ResolveSelectors(slices.Values(keys), []string{tt.selector})
			require.NoError(t, err)
			assert.Equal(t, tt.want, resolved)
		})
	}
}

// Patterns and names mix; selector order is preserved, each pattern's matches sorted,
// and a key selected twice is listed once.
func TestResolveSelectors_PatternMixedWithNames(t *testing.T) {
	keys := []string{"resources.jobs.b", "resources.jobs.a", "resources.pipelines.p"}
	resolved, err := deployplan.ResolveSelectors(slices.Values(keys), []string{"pipelines.*", "a", "jobs.*"})
	require.NoError(t, err)
	assert.Equal(t, []string{"resources.pipelines.p", "resources.jobs.a", "resources.jobs.b"}, resolved)
}

// A pattern that matches nothing is an error, whether the type has no resources, is
// misspelled or is internal. "*" never matches a "." so sub-nodes and extra path
// segments are not matched.
func TestResolveSelectors_PatternNoMatch(t *testing.T) {
	keys := []string{"resources.jobs.foo", "resources.jobs.foo.permissions", "resources.internal_immutable_snapshots.s"}
	for _, s := range []string{
		"pipelines.*", "job.*", "internal_immutable_snapshots.*", "internal_*.*", "s*",
		"jobs.foo.*", "jobs.*.permissions", "*.*.*", "jobs.f*x", "jobs.*o*o*o", "*.bar",
	} {
		_, err := deployplan.ResolveSelectors(slices.Values(keys), []string{s})
		assert.EqualError(t, err, "no resources match "+s)
	}
}

// A selector containing "*" is always a pattern, also when resource keys contain "*":
// "*" matches a literal "*" like any other character. So "jobs.*" selects every job,
// one keyed "*" included, and "my*job" also selects my_big_job. What a selector selects
// never depends on which keys happen to exist.
func TestResolveSelectors_PatternMatchesStarKeys(t *testing.T) {
	keys := []string{
		"resources.jobs.*",
		"resources.jobs.my*job",
		"resources.jobs.my_big_job",
		"resources.pipelines.*",
	}
	tests := []struct {
		selector string
		want     []string
	}{
		{
			selector: "*",
			want: []string{
				"resources.jobs.*",
				"resources.jobs.my*job",
				"resources.jobs.my_big_job",
				"resources.pipelines.*",
			},
		},
		{
			selector: "jobs.*",
			want: []string{
				"resources.jobs.*",
				"resources.jobs.my*job",
				"resources.jobs.my_big_job",
			},
		},
		{
			selector: "my*job",
			want: []string{
				"resources.jobs.my*job",
				"resources.jobs.my_big_job",
			},
		},
		{
			selector: "*.*",
			want: []string{
				"resources.jobs.*",
				"resources.jobs.my*job",
				"resources.jobs.my_big_job",
				"resources.pipelines.*",
			},
		},
		{
			selector: "pipelines.*",
			want:     []string{"resources.pipelines.*"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.selector, func(t *testing.T) {
			resolved, err := deployplan.ResolveSelectors(slices.Values(keys), []string{tt.selector})
			require.NoError(t, err)
			assert.Equal(t, tt.want, resolved)
		})
	}
}

// Multiple live dependents of the same deleted resource are all reported in one error.
func TestFilterToSelected_DeletionErrorsOnMultipleLiveDependents(t *testing.T) {
	p := deployplan.NewPlanDirect()
	p.Plan["resources.jobs.gone"] = &deployplan.PlanEntry{Action: deployplan.Delete}
	p.Plan["resources.jobs.consumer1"] = &deployplan.PlanEntry{
		DependsOn: []deployplan.DependsOnEntry{{Node: "resources.jobs.gone"}},
	}
	p.Plan["resources.jobs.consumer2"] = &deployplan.PlanEntry{
		DependsOn: []deployplan.DependsOnEntry{{Node: "resources.jobs.gone"}},
	}

	err := p.FilterToSelected(t.Context(), []string{"jobs.gone"})
	require.Error(t, err)
	assert.ErrorContains(t, err, "jobs.consumer1")
	assert.ErrorContains(t, err, "jobs.consumer2")
}

// When a resource is pulled in by the reverse-edge BFS as a Delete dependent, its own
// grants/permissions sub-nodes must also be included in the filtered plan.
func TestFilterToSelected_DeletionIncludesTransitiveDependentSubNodes(t *testing.T) {
	p := deployplan.NewPlanDirect()
	p.Plan["resources.schemas.gone"] = &deployplan.PlanEntry{Action: deployplan.Delete}
	// consumer depends on gone and is also being deleted.
	p.Plan["resources.schemas.consumer"] = &deployplan.PlanEntry{
		Action:    deployplan.Delete,
		DependsOn: []deployplan.DependsOnEntry{{Node: "resources.schemas.gone"}},
	}
	// consumer's grants sub-node also depends on consumer (sub-node → parent).
	p.Plan["resources.schemas.consumer.grants"] = &deployplan.PlanEntry{
		Action:    deployplan.Delete,
		DependsOn: []deployplan.DependsOnEntry{{Node: "resources.schemas.consumer"}},
	}

	require.NoError(t, p.FilterToSelected(t.Context(), []string{"schemas.gone"}))
	assert.Contains(t, p.Plan, "resources.schemas.gone")
	assert.Contains(t, p.Plan, "resources.schemas.consumer")
	assert.Contains(t, p.Plan, "resources.schemas.consumer.grants")
}

// Selecting a deployed resource drags in its dependencies so its references
// resolve; the dependency keeps its planned action.
func TestFilterToSelected_DependencyIncluded(t *testing.T) {
	p := deployplan.NewPlanDirect()
	p.Plan["resources.jobs.foo"] = &deployplan.PlanEntry{
		DependsOn: []deployplan.DependsOnEntry{{Node: "resources.jobs.bar"}},
	}
	p.Plan["resources.jobs.bar"] = &deployplan.PlanEntry{Action: deployplan.Create}

	require.NoError(t, p.FilterToSelected(t.Context(), []string{"jobs.foo"}))
	assert.Contains(t, p.Plan, "resources.jobs.bar")
	assert.Equal(t, deployplan.Create, p.Plan["resources.jobs.bar"].Action)
}

// Explicitly selecting a resource planned for deletion still deletes it.
func TestFilterToSelected_ExplicitDeleteKept(t *testing.T) {
	p := deployplan.NewPlanDirect()
	p.Plan["resources.jobs.gone"] = &deployplan.PlanEntry{Action: deployplan.Delete}

	require.NoError(t, p.FilterToSelected(t.Context(), []string{"jobs.gone"}))
	assert.Equal(t, deployplan.Delete, p.Plan["resources.jobs.gone"].Action)
}

// Selecting a resource for deletion drags in and deletes its dependents (resources
// that reference it), since leaving them would break their configuration. The
// dependency direction is reversed for deletes, mirroring `bundle destroy`.
func TestFilterToSelected_DeletionIncludesDependents(t *testing.T) {
	p := deployplan.NewPlanDirect()
	p.Plan["resources.jobs.gone"] = &deployplan.PlanEntry{Action: deployplan.Delete}
	// consumer referenced gone, so its state records a dependency on gone; both were
	// removed from config and are planned for deletion.
	p.Plan["resources.jobs.consumer"] = &deployplan.PlanEntry{
		Action:    deployplan.Delete,
		DependsOn: []deployplan.DependsOnEntry{{Node: "resources.jobs.gone"}},
	}
	p.Plan["resources.jobs.unrelated"] = &deployplan.PlanEntry{Action: deployplan.Delete}

	require.NoError(t, p.FilterToSelected(t.Context(), []string{"jobs.gone"}))
	assert.Equal(t, deployplan.Delete, p.Plan["resources.jobs.gone"].Action)
	assert.Equal(t, deployplan.Delete, p.Plan["resources.jobs.consumer"].Action)
	assert.NotContains(t, p.Plan, "resources.jobs.unrelated")
}

// Deleting a resource that a live (non-delete) dependent still references is an error:
// proceeding would leave the dependent broken. Both the deleted and the live resource
// are named in the message without the "resources." prefix.
func TestFilterToSelected_DeletionErrorsOnLiveDependent(t *testing.T) {
	p := deployplan.NewPlanDirect()
	p.Plan["resources.jobs.gone"] = &deployplan.PlanEntry{Action: deployplan.Delete}
	// live still references gone and has a pending update.
	p.Plan["resources.jobs.live"] = &deployplan.PlanEntry{
		Action:    deployplan.Update,
		DependsOn: []deployplan.DependsOnEntry{{Node: "resources.jobs.gone"}},
	}

	err := p.FilterToSelected(t.Context(), []string{"jobs.gone"})
	require.Error(t, err)
	assert.ErrorContains(t, err, "cannot delete jobs.gone")
	assert.ErrorContains(t, err, "jobs.live still references it")
}

// Selecting a resource for deletion leaves its own dependencies alone: they are not
// pulled into the plan, so they stay deployed untouched.
func TestFilterToSelected_DeletionLeavesDependencies(t *testing.T) {
	p := deployplan.NewPlanDirect()
	p.Plan["resources.jobs.gone"] = &deployplan.PlanEntry{
		Action:    deployplan.Delete,
		DependsOn: []deployplan.DependsOnEntry{{Node: "resources.jobs.lib"}},
	}
	p.Plan["resources.jobs.lib"] = &deployplan.PlanEntry{Action: deployplan.Skip}

	require.NoError(t, p.FilterToSelected(t.Context(), []string{"jobs.gone"}))
	assert.Contains(t, p.Plan, "resources.jobs.gone")
	assert.NotContains(t, p.Plan, "resources.jobs.lib")
}

func TestFilterToExcluded_LeavesOtherResourcesAndDeduplicatesSelectors(t *testing.T) {
	p := planWithDeps()
	require.NoError(t, p.FilterToExcluded([]string{"jobs.independent", "independent", "jobs.independent"}, nil))
	assert.NotContains(t, p.Plan, "resources.jobs.independent")
	assert.Contains(t, p.Plan, "resources.jobs.foo")
	assert.Contains(t, p.Plan, "resources.jobs.bar")
	assert.Contains(t, p.Plan, "resources.jobs.baz")
	assert.Equal(t, 1, p.NotSelected)
}

func TestFilterToExcluded_RemovesGrantsAndPermissions(t *testing.T) {
	p := planWithGrants()
	require.NoError(t, p.FilterToExcluded([]string{"schemas.bronze"}, nil))
	assert.NotContains(t, p.Plan, "resources.schemas.bronze")
	assert.NotContains(t, p.Plan, "resources.schemas.bronze.grants")
	assert.NotContains(t, p.Plan, "resources.schemas.bronze.permissions")
	assert.Contains(t, p.Plan, "resources.schemas.silver")
	assert.Contains(t, p.Plan, "resources.schemas.silver.grants")
	assert.Equal(t, 3, p.NotSelected)
}

func TestFilterToExcluded_RejectsRequiredDependencyWithoutChangingPlan(t *testing.T) {
	p := planWithDeps()
	p.Plan["resources.jobs.foo"].DependsOn[0].Label = "${resources.jobs.bar.id}"
	err := p.FilterToExcluded([]string{"jobs.bar"}, nil)
	require.Error(t, err)
	assert.ErrorContains(t, err, "cannot exclude jobs.bar: jobs.foo depends on it")
	assert.ErrorContains(t, err, "${resources.jobs.bar.id}")
	assert.Len(t, p.Plan, 4)
	assert.Zero(t, p.NotSelected)
}

func TestFilterToExcluded_RejectsUnknownAndAmbiguousSelectors(t *testing.T) {
	p := deployplan.NewPlanDirect()
	p.Plan["resources.jobs.same"] = &deployplan.PlanEntry{}
	p.Plan["resources.pipelines.same"] = &deployplan.PlanEntry{}
	assert.ErrorContains(t, p.FilterToExcluded([]string{"unknown"}, nil), "no such resource: unknown")
	assert.ErrorContains(t, p.FilterToExcluded([]string{"same"}, nil), "ambiguous resource: same")
	assert.Len(t, p.Plan, 2)
}

func TestFilterToExcluded_OmitsSelectedDeletion(t *testing.T) {
	p := deployplan.NewPlanDirect()
	p.Plan["resources.jobs.keep"] = &deployplan.PlanEntry{Action: deployplan.Create}
	p.Plan["resources.jobs.gone"] = &deployplan.PlanEntry{Action: deployplan.Delete}
	require.NoError(t, p.FilterToExcluded([]string{"jobs.gone"}, nil))
	assert.NotContains(t, p.Plan, "resources.jobs.gone")
	assert.Equal(t, deployplan.Create, p.Plan["resources.jobs.keep"].Action)
	assert.Equal(t, 1, p.NotSelected)
}

func TestFilterToExcluded_RejectsIDChangesNeededByExcludedResource(t *testing.T) {
	for _, action := range []deployplan.ActionType{deployplan.Delete, deployplan.Recreate, deployplan.UpdateWithID} {
		t.Run(string(action), func(t *testing.T) {
			p := deployplan.NewPlanDirect()
			p.Plan["resources.jobs.bar"] = &deployplan.PlanEntry{Action: action}
			p.Plan["resources.jobs.foo"] = &deployplan.PlanEntry{Action: deployplan.Update}
			existingDependencies := map[string][]deployplan.DependsOnEntry{
				"resources.jobs.foo": {
					{Node: "resources.jobs.bar", Label: deployplan.LifecycleDependsOnLabel},
					{Node: "resources.jobs.bar", Label: "${resources.jobs.bar.id}"},
				},
			}

			err := p.FilterToExcluded([]string{"jobs.foo"}, existingDependencies)
			require.Error(t, err)
			assert.ErrorContains(t, err, "deployed jobs.foo still depends on jobs.bar through ${resources.jobs.bar.id}")
			assert.ErrorContains(t, err, "planned for "+string(action))
			assert.Len(t, p.Plan, 2)
			assert.Zero(t, p.NotSelected)
		})
	}
}

func TestFilterToExcluded_AllowsStableDependencyOfExcludedResource(t *testing.T) {
	p := deployplan.NewPlanDirect()
	p.Plan["resources.jobs.bar"] = &deployplan.PlanEntry{Action: deployplan.Update}
	p.Plan["resources.jobs.foo"] = &deployplan.PlanEntry{Action: deployplan.Update}
	require.NoError(t, p.FilterToExcluded([]string{"jobs.foo"}, nil))
	assert.NotContains(t, p.Plan, "resources.jobs.foo")
	assert.Contains(t, p.Plan, "resources.jobs.bar")
}

func TestFilterToExcluded_AllowsRecreatedImmutableSnapshot(t *testing.T) {
	p := deployplan.NewPlanDirect()
	p.Plan["resources.internal_immutable_snapshots.immutable"] = &deployplan.PlanEntry{Action: deployplan.Recreate}
	p.Plan["resources.jobs.deferred"] = &deployplan.PlanEntry{Action: deployplan.Update}
	p.Plan["resources.jobs.active"] = &deployplan.PlanEntry{
		Action:    deployplan.Update,
		DependsOn: []deployplan.DependsOnEntry{{Node: "resources.internal_immutable_snapshots.immutable"}},
	}

	require.NoError(t, p.FilterToExcluded([]string{"jobs.deferred"}, nil))
	assert.Contains(t, p.Plan, "resources.internal_immutable_snapshots.immutable")
	assert.NotContains(t, p.Plan, "resources.jobs.deferred")
}

func TestFilterToExcluded_PrunesUnusedInternalResources(t *testing.T) {
	for _, action := range []deployplan.ActionType{deployplan.Create, deployplan.Recreate, deployplan.Delete} {
		t.Run(string(action), func(t *testing.T) {
			p := deployplan.NewPlanDirect()
			p.Plan["resources.jobs.deferred"] = &deployplan.PlanEntry{
				DependsOn: []deployplan.DependsOnEntry{{Node: "resources.internal_snapshots.current"}},
			}
			p.Plan["resources.internal_snapshots.current"] = &deployplan.PlanEntry{Action: action}
			require.NoError(t, p.FilterToExcluded([]string{"jobs.deferred"}, nil))
			if action == deployplan.Delete {
				assert.Contains(t, p.Plan, "resources.internal_snapshots.current")
				assert.Equal(t, 1, p.NotSelected)
			} else {
				assert.Empty(t, p.Plan)
				assert.Equal(t, 2, p.NotSelected)
			}
		})
	}
}

func TestFilterToExcluded_DiagnosticSuggestsSelectableParent(t *testing.T) {
	p := deployplan.NewPlanDirect()
	p.Plan["resources.apps.x"] = &deployplan.PlanEntry{}
	p.Plan["resources.jobs.r"] = &deployplan.PlanEntry{}
	p.Plan["resources.jobs.r.permissions"] = &deployplan.PlanEntry{
		DependsOn: []deployplan.DependsOnEntry{{Node: "resources.apps.x"}},
	}
	err := p.FilterToExcluded([]string{"apps.x"}, nil)
	require.EqualError(t, err, "cannot exclude apps.x: jobs.r depends on it; also exclude jobs.r or remove the dependency")
	_, err = deployplan.ResolveSelectors(slices.Values([]string{"resources.apps.x", "resources.jobs.r"}), []string{"jobs.r"})
	require.NoError(t, err)
}

func TestFilterToExcluded_AllowsChangingOrderingDependency(t *testing.T) {
	for _, action := range []deployplan.ActionType{deployplan.Delete, deployplan.Recreate, deployplan.UpdateWithID} {
		t.Run(string(action), func(t *testing.T) {
			p := deployplan.NewPlanDirect()
			p.Plan["resources.jobs.prerequisite"] = &deployplan.PlanEntry{Action: action}
			p.Plan["resources.genie_spaces.deferred"] = &deployplan.PlanEntry{Action: deployplan.Skip}
			existingDependencies := map[string][]deployplan.DependsOnEntry{
				"resources.genie_spaces.deferred": {{Node: "resources.jobs.prerequisite", Label: deployplan.LifecycleDependsOnLabel}},
			}

			require.NoError(t, p.FilterToExcluded([]string{"genie_spaces.deferred"}, existingDependencies))
			assert.Contains(t, p.Plan, "resources.jobs.prerequisite")
			assert.NotContains(t, p.Plan, "resources.genie_spaces.deferred")
			assert.Equal(t, 1, p.NotSelected)
		})
	}
}

func TestFilterToExcluded_AllowsDeletingDependentOfExcludedResource(t *testing.T) {
	p := deployplan.NewPlanDirect()
	p.Plan["resources.jobs.bar"] = &deployplan.PlanEntry{Action: deployplan.Skip}
	p.Plan["resources.jobs.foo"] = &deployplan.PlanEntry{
		Action:    deployplan.Delete,
		DependsOn: []deployplan.DependsOnEntry{{Node: "resources.jobs.bar"}},
	}
	require.NoError(t, p.FilterToExcluded([]string{"jobs.bar"}, nil))
	assert.NotContains(t, p.Plan, "resources.jobs.bar")
	assert.Equal(t, deployplan.Delete, p.Plan["resources.jobs.foo"].Action)
}
