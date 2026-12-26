package configsync

import (
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/libs/dyn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCollectChangeStats(t *testing.T) {
	changes := Changes{
		"resources.jobs.foo": {
			"name":                   {Operation: OperationReplace, Value: "new name"},
			"tasks[0].notebook_task": {Operation: OperationAdd, Value: map[string]any{"base_parameters": map[string]any{"p": "x"}}},
			"timeout_seconds":        {Operation: OperationRemove},
		},
		"resources.jobs.bar": {
			"name": {Operation: OperationReplace, Value: "other"},
		},
		"resources.dashboards.dash": {
			"etag": {Operation: OperationAdd, Value: "123456"},
		},
		// pipelines.storage is recreate_on_changes (immutable); also mark it as
		// overwriting a local edit.
		"resources.pipelines.pipe": {
			"storage": {Operation: OperationReplace, Value: "s3://new", LocalEdit: true},
		},
	}

	var stats Stats
	stats.CollectChangeStats(t.Context(), changes)

	assert.Equal(t, int64(6), stats.ChangesTotal)
	assert.Equal(t, int64(2), stats.AddCount)
	assert.Equal(t, int64(3), stats.ReplaceCount)
	assert.Equal(t, int64(1), stats.RemoveCount)
	assert.Equal(t, int64(1), stats.RecreateForcingChanges)
	assert.Equal(t, int64(1), stats.OverwrittenLocalEdits)

	jobs := stats.PerResourceType["jobs"]
	assert.Equal(t, int64(4), jobs.ChangesCount)
	assert.Equal(t, int64(1), jobs.AddCount)
	assert.Equal(t, int64(2), jobs.ReplaceCount)
	assert.Equal(t, int64(1), jobs.RemoveCount)

	dashboards := stats.PerResourceType["dashboards"]
	assert.Equal(t, int64(1), dashboards.ChangesCount)
	assert.Equal(t, int64(1), dashboards.AddCount)
}

func TestIsRecreateForcing(t *testing.T) {
	assert.True(t, isRecreateForcing("pipelines", "storage"))
	assert.False(t, isRecreateForcing("pipelines", "configuration"))
	assert.False(t, isRecreateForcing("jobs", "name"))
	assert.False(t, isRecreateForcing("unknown", "storage"))
}

func TestResourceTypeFromKey(t *testing.T) {
	assert.Equal(t, "jobs", resourceTypeFromKey("resources.jobs.foo"))
	assert.Equal(t, "dashboards", resourceTypeFromKey("resources.dashboards.a.b"))
	assert.Equal(t, "unknown", resourceTypeFromKey("variables.foo"))
	assert.Equal(t, "unknown", resourceTypeFromKey("resources"))
}

func TestRestoreStatsCounters(t *testing.T) {
	resolved := dyn.V(map[string]dyn.Value{
		"variables": dyn.V(map[string]dyn.Value{
			"region": dyn.V(map[string]dyn.Value{"value": dyn.V("us-east-1")}),
			"other":  dyn.V(map[string]dyn.Value{"value": dyn.V("eu-west-1")}),
		}),
	})

	// Original pure ref still matching: restored but not counted (safe path).
	var kept RestoreStats
	result := restoreOriginalRefs("us-east-1", dyn.V("${var.region}"), resolved, &kept)
	assert.Equal(t, "${var.region}", result)
	assert.Equal(t, RestoreStats{}, kept)

	// Pure ref whose value changed to another variable's value: re-targeted.
	var retargeted RestoreStats
	result = restoreOriginalRefs("eu-west-1", dyn.V("${var.region}"), resolved, &retargeted)
	assert.Equal(t, "${var.other}", result)
	assert.Equal(t, RestoreStats{Retargeted: 1}, retargeted)

	// Pure ref whose new value matches no variable: the literal replaces it.
	var literal RestoreStats
	result = restoreOriginalRefs("ap-south-1", dyn.V("${var.region}"), resolved, &literal)
	assert.Equal(t, "ap-south-1", result)
	assert.Equal(t, RestoreStats{ReplacedWithLiteral: 1}, literal)

	// Pure ref whose new value matches two other variables: ambiguous, so the literal stays.
	var ambiguous RestoreStats
	result = restoreOriginalRefs("x", dyn.V("${var.region}"), dyn.V(map[string]dyn.Value{
		"variables": dyn.V(map[string]dyn.Value{
			"region": dyn.V(map[string]dyn.Value{"value": dyn.V("us-east-1")}),
			"a":      dyn.V(map[string]dyn.Value{"value": dyn.V("x")}),
			"b":      dyn.V(map[string]dyn.Value{"value": dyn.V("x")}),
		}),
	}), &ambiguous)
	assert.Equal(t, "x", result)
	assert.Equal(t, RestoreStats{ReplacedWithLiteral: 1}, ambiguous)

	// A complex variable takes the remote list whole.
	var complexVar RestoreStats
	restoreOriginalRefs([]any{"a", "b"}, dyn.V("${var.deps}"), resolved, &complexVar)
	assert.Equal(t, RestoreStats{ReplacedWithLiteral: 1}, complexVar)

	// And the remote map whole.
	var complexMap RestoreStats
	result = restoreOriginalRefs(map[string]any{"num_workers": int64(2)}, dyn.V("${var.cluster}"), resolved, &complexMap)
	assert.Equal(t, map[string]any{"num_workers": int64(2)}, result)
	assert.Equal(t, RestoreStats{ReplacedWithLiteral: 1}, complexMap)

	// Floats are never restored, so their pure refs are replaced too.
	var floatLiteral RestoreStats
	result = restoreOriginalRefs(0.7, dyn.V("${var.bid}"), resolved, &floatLiteral)
	assert.InDelta(t, 0.7, result, 1e-9)
	assert.Equal(t, RestoreStats{ReplacedWithLiteral: 1}, floatLiteral)

	// New sequence element leaf restored from a sibling reference.
	siblings := []dyn.Value{
		dyn.V(map[string]dyn.Value{"region": dyn.V("${var.region}")}),
	}
	var fromSiblings RestoreStats
	resultMap := restoreFromSiblings(map[string]any{"region": "us-east-1"}, siblings, resolved, &fromSiblings).(map[string]any)
	assert.Equal(t, "${var.region}", resultMap["region"])
	assert.Equal(t, RestoreStats{FromSiblings: 1}, fromSiblings)

	// Hardcoded value: nothing restored, nothing counted.
	var none RestoreStats
	result = restoreOriginalRefs("hardcoded", dyn.V("hardcoded"), resolved, &none)
	assert.Equal(t, "hardcoded", result)
	assert.Equal(t, RestoreStats{}, none)
}

func TestRestoreStatsCountReplacedSplitElementOnce(t *testing.T) {
	b := &bundle.Bundle{}
	require.NoError(t, b.Config.Mutate(func(dyn.Value) (dyn.Value, error) {
		return dyn.V(map[string]dyn.Value{
			"variables": dyn.V(map[string]dyn.Value{
				"region": dyn.V(map[string]dyn.Value{"value": dyn.V("us-east-1")}),
				"other":  dyn.V(map[string]dyn.Value{"value": dyn.V("eu-west-1")}),
			}),
		}), nil
	}))
	preResolved := dyn.V(map[string]dyn.Value{
		"resources": dyn.V(map[string]dyn.Value{
			"jobs": dyn.V(map[string]dyn.Value{
				"my_job": dyn.V(map[string]dyn.Value{
					"tasks": dyn.V([]dyn.Value{dyn.V(map[string]dyn.Value{
						"task_key": dyn.V("main"),
						"region":   dyn.V("${var.region}"),
						"backup":   dyn.V("${var.region}"),
					})}),
				}),
			}),
		}),
	})

	// The element is split between the top-level config and a target override, so its
	// replacement is written to both blocks on the same merged path, sharing one value map as
	// ResolveChanges does.
	value := map[string]any{"task_key": "main", "region": "ap-south-1", "backup": "eu-west-1"}
	var fieldChanges []FieldChange
	for _, writePath := range []string{"resources.jobs.my_job.tasks[0]", "targets.dev.resources.jobs.my_job.tasks[0]"} {
		fieldChanges = append(fieldChanges, FieldChange{
			Change: &ConfigChangeDesc{
				Operation: OperationReplace,
				Value:     value,
			},
			WritePath:    writePath,
			originalPath: "resources.jobs.my_job.tasks[0]",
		})
	}

	var stats RestoreStats
	require.NoError(t, RestoreVariableReferences(t.Context(), b, fieldChanges, preResolved, dyn.InvalidValue, &stats))
	assert.Equal(t, RestoreStats{Retargeted: 1, ReplacedWithLiteral: 1}, stats)
	for _, fc := range fieldChanges {
		assert.Equal(t, map[string]any{"task_key": "main", "region": "ap-south-1", "backup": "${var.other}"}, fc.Change.Value)
	}
}

func TestRestoreStatsCountersNilSafe(t *testing.T) {
	// Telemetry must never panic the command: counting on a nil pointer is a no-op.
	var s *RestoreStats
	assert.NotPanics(t, func() {
		s.incRetargeted()
		s.incFromSiblings()
		s.incReplacedWithLiteral()
	})
}

func TestCollectSkippedResources(t *testing.T) {
	var stats Stats
	stats.CollectSkippedResources([]SkippedChange{
		{ResourceKey: "resources.jobs.a", Reason: SkipReasonClusterPolicyNotFound, PolicyID: "p1"},
		{ResourceKey: "resources.jobs.b", Reason: SkipReasonClusterPolicyNotFound, PolicyID: "p1"},
		{ResourceKey: "resources.jobs.c", Reason: SkipReasonClusterPolicyPermissionDenied, PolicyID: "p2", Error: "denied"},
		{ResourceKey: "resources.clusters.d", Reason: SkipReasonClusterPolicyReadFailed, PolicyID: "p3", Error: "boom"},
	})
	assert.Equal(t, Stats{
		ClusterPolicyNotFoundCount:         2,
		ClusterPolicyPermissionDeniedCount: 1,
		ClusterPolicyReadFailedCount:       1,
	}, stats)
}
