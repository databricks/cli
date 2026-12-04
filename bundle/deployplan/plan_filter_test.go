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

// A Delete entry is a resource only in the state, so its "*" key neither makes "jobs.*"
// literal nor refuses the pattern: the pattern selects every job, the delete included.
func TestFilterToSelected_StarKeyBeingDeletedIsNotLiteral(t *testing.T) {
	p := deployplan.NewPlanDirect()
	p.Plan["resources.jobs.*"] = &deployplan.PlanEntry{Action: deployplan.Delete}
	p.Plan["resources.jobs.star"] = &deployplan.PlanEntry{Action: deployplan.Create}
	p.Plan["resources.pipelines.p"] = &deployplan.PlanEntry{Action: deployplan.Create}

	require.NoError(t, p.FilterToSelected(t.Context(), []string{"jobs.*"}))
	assert.Contains(t, p.Plan, "resources.jobs.*")
	assert.Contains(t, p.Plan, "resources.jobs.star")
	assert.NotContains(t, p.Plan, "resources.pipelines.p")
	assert.Equal(t, 1, p.NotSelected)
}

// A resource present in both config and state (any redeploy) appears as a duplicate
// key; ResolveSelectors collapses it so an unqualified selector is not falsely
// ambiguous against itself.
func TestResolveSelectors_DeduplicatesKeys(t *testing.T) {
	keys := []string{"resources.jobs.foo"}
	resolved, err := deployplan.ResolveSelectors(slices.Values(keys), slices.Values(keys), []string{"foo"})
	require.NoError(t, err)
	assert.Equal(t, []string{"resources.jobs.foo"}, resolved)
}

// noState is the stateKeys of ResolveSelectors calls with every resource in the config.
var noState = slices.Values([]string(nil))

// Internal resource types (internal_immutable_snapshots) are not --select-addressable
// and must not resolve a selector, make an unqualified name ambiguous, or leak into an
// error — even when a user resource shares the internal resource's name.
func TestResolveSelectors_IgnoresInternalTypes(t *testing.T) {
	keys := []string{"resources.jobs.immutable", "resources.internal_immutable_snapshots.immutable"}

	// Unqualified: resolves to the user resource, not ambiguous.
	resolved, err := deployplan.ResolveSelectors(slices.Values(keys), noState, []string{"immutable"})
	require.NoError(t, err)
	assert.Equal(t, []string{"resources.jobs.immutable"}, resolved)

	// Qualified internal type: not selectable.
	_, err = deployplan.ResolveSelectors(slices.Values(keys), noState, []string{"internal_immutable_snapshots.immutable"})
	assert.ErrorContains(t, err, "no such resource")

	// Ambiguity error must not mention the internal type.
	keys2 := []string{"resources.jobs.immutable", "resources.pipelines.immutable", "resources.internal_immutable_snapshots.immutable"}
	_, err = deployplan.ResolveSelectors(slices.Values(keys2), noState, []string{"immutable"})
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
			resolved, err := deployplan.ResolveSelectors(slices.Values(keys), noState, []string{tt.selector})
			require.NoError(t, err)
			assert.Equal(t, tt.want, resolved)
		})
	}
}

// Patterns and names mix; selector order is preserved, each pattern's matches sorted,
// and a key selected twice is listed once.
func TestResolveSelectors_PatternMixedWithNames(t *testing.T) {
	keys := []string{"resources.jobs.b", "resources.jobs.a", "resources.pipelines.p"}
	resolved, err := deployplan.ResolveSelectors(slices.Values(keys), noState, []string{"pipelines.*", "a", "jobs.*"})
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
		_, err := deployplan.ResolveSelectors(slices.Values(keys), noState, []string{s})
		assert.EqualError(t, err, "no resources match "+s)
	}
}

// A selector that names a resource exactly is not a pattern, so a resource keyed "*"
// (or "my*job") is selected by its own name, qualified or not.
func TestResolveSelectors_ExactMatchWinsOverPattern(t *testing.T) {
	keys := []string{"resources.jobs.*", "resources.jobs.my*job", "resources.jobs.foo"}
	tests := []struct {
		selector string
		want     []string
	}{
		{
			selector: "*",
			want:     []string{"resources.jobs.*"},
		},
		{
			selector: "jobs.*",
			want:     []string{"resources.jobs.*"},
		},
		{
			selector: "my*job",
			want:     []string{"resources.jobs.my*job"},
		},
		{
			selector: "jobs.my*job",
			want:     []string{"resources.jobs.my*job"},
		},
		{
			selector: "foo",
			want:     []string{"resources.jobs.foo"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.selector, func(t *testing.T) {
			resolved, err := deployplan.ResolveSelectors(slices.Values(keys), noState, []string{tt.selector})
			require.NoError(t, err)
			assert.Equal(t, tt.want, resolved)
		})
	}
}

// An exact "*" that exists under several types is ambiguous like any other name.
func TestResolveSelectors_StarKeyAmbiguous(t *testing.T) {
	keys := []string{"resources.jobs.*", "resources.pipelines.*"}
	_, err := deployplan.ResolveSelectors(slices.Values(keys), noState, []string{"*"})
	assert.EqualError(t, err, "ambiguous resource: * (can resolve to jobs.*, pipelines.*); use a qualified name to disambiguate")
}

// While a key in the config contains "*", a selector that is not an exact name is
// refused as a pattern, whether or not it would match the "*" key.
func TestResolveSelectors_PatternRefusedWithStarKey(t *testing.T) {
	keys := []string{"resources.jobs.foo", "resources.pipelines.p", "resources.pipelines.a*b"}
	for _, s := range []string{"jobs.*", "*", "f*", "p*.*", "*.p"} {
		_, err := deployplan.ResolveSelectors(slices.Values(keys), noState, []string{s})
		assert.EqualError(t, err, "cannot use pattern "+s+`: resource key pipelines.a*b contains "*"; rename it to use patterns (renaming a resource key recreates the resource)`)
	}

	// Exact names still work.
	resolved, err := deployplan.ResolveSelectors(slices.Values(keys), noState, []string{"foo", "pipelines.a*b"})
	require.NoError(t, err)
	assert.Equal(t, []string{"resources.jobs.foo", "resources.pipelines.a*b"}, resolved)
}

// A "*" key only in the state (renamed or removed in the config, not yet deleted)
// neither refuses patterns nor makes a selector literal: "jobs.*" is a pattern before
// and after the deploy that deletes it, so rerunning the same command selects the same
// resources.
func TestResolveSelectors_StarKeyOnlyInState(t *testing.T) {
	configKeys := []string{"resources.jobs.foo", "resources.jobs.star"}
	stateKeys := []string{"resources.jobs.*", "resources.jobs.foo", "resources.jobs.retired"}
	tests := []struct {
		selector string
		want     []string
	}{
		{
			selector: "jobs.*",
			want: []string{
				"resources.jobs.*",
				"resources.jobs.foo",
				"resources.jobs.retired",
				"resources.jobs.star",
			},
		},
		{
			selector: "*",
			want: []string{
				"resources.jobs.*",
				"resources.jobs.foo",
				"resources.jobs.retired",
				"resources.jobs.star",
			},
		},
		{
			selector: "jobs.f*",
			want:     []string{"resources.jobs.foo"},
		},
		// Names without "*" select state-only resources exactly, as before.
		{
			selector: "retired",
			want:     []string{"resources.jobs.retired"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.selector, func(t *testing.T) {
			resolved, err := deployplan.ResolveSelectors(slices.Values(configKeys), slices.Values(stateKeys), []string{tt.selector})
			require.NoError(t, err)
			assert.Equal(t, tt.want, resolved)
		})
	}
}

// Accepted residual: a state-only key containing "*" can't be selected alone by its
// name, since that name is a pattern. "jobs.my*job" also matches jobs.my_big_job, and
// is refused while a key in the config contains "*". A deploy without --select deletes
// it.
func TestResolveSelectors_StarKeyOnlyInStateIsPattern(t *testing.T) {
	stateKeys := []string{"resources.jobs.my*job"}

	resolved, err := deployplan.ResolveSelectors(slices.Values([]string{"resources.jobs.my_big_job"}), slices.Values(stateKeys), []string{"jobs.my*job"})
	require.NoError(t, err)
	assert.Equal(t, []string{"resources.jobs.my*job", "resources.jobs.my_big_job"}, resolved)

	_, err = deployplan.ResolveSelectors(slices.Values([]string{"resources.jobs.*"}), slices.Values(stateKeys), []string{"jobs.my*job"})
	assert.EqualError(t, err, `cannot use pattern jobs.my*job: resource key jobs.* contains "*"; rename it to use patterns (renaming a resource key recreates the resource)`)
}

// A "*" name that is in the config under one type and only in the state under another
// is ambiguous, like any other name in both.
func TestResolveSelectors_StarKeyAmbiguousAcrossConfigAndState(t *testing.T) {
	_, err := deployplan.ResolveSelectors(slices.Values([]string{"resources.jobs.*"}), slices.Values([]string{"resources.pipelines.*"}), []string{"*"})
	assert.EqualError(t, err, "ambiguous resource: * (can resolve to jobs.*, pipelines.*); use a qualified name to disambiguate")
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
