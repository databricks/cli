package dresources

import (
	"errors"
	"testing"

	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/service/ml"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// operationStub stands in for a generated operation interface. The three verbs' interfaces differ
// only in what Wait returns, which materializationSetOperationTarget never calls.
type operationStub struct {
	name     string
	metadata *ml.MaterializationSetOperationMetadata
	err      error
}

func (s operationStub) Name() string { return s.name }

func (s operationStub) Metadata() (*ml.MaterializationSetOperationMetadata, error) {
	return s.metadata, s.err
}

// The set id names what a failed create, update or delete was changing. The server assigns it
// before reserving the operation record, so the fallback to the operation name covers the cases
// where the metadata is unreadable rather than a set that has no id.
func TestMaterializationSetOperationTarget(t *testing.T) {
	assert.Equal(t, "materialization set set-1", materializationSetOperationTarget(operationStub{
		name:     "operations/abc",
		metadata: &ml.MaterializationSetOperationMetadata{MaterializationSetId: "set-1"},
	}))

	assert.Equal(t, "operation operations/abc", materializationSetOperationTarget(operationStub{
		name:     "operations/abc",
		metadata: &ml.MaterializationSetOperationMetadata{},
	}))

	assert.Equal(t, "operation operations/abc", materializationSetOperationTarget(operationStub{
		name: "operations/abc",
	}))

	assert.Equal(t, "operation operations/abc", materializationSetOperationTarget(operationStub{
		name: "operations/abc",
		err:  errors.New("metadata is not a MaterializationSetOperationMetadata"),
	}))
}

func TestMaterializationSetChangeFailuresFromUpdateProgress(t *testing.T) {
	failures := materializationSetChangeFailures(&ml.MaterializationSetOperationMetadata{
		UpdateProgress: &ml.MaterializationSetUpdateProgress{
			DeletedMaterializedFeatureIds: []string{"mf-gone"},
			FailedMaterializedFeatures: []ml.MaterializedFeatureChangeFailure{
				{
					MaterializedFeatureId: "mf-kept",
					ErrorCode:             "PERMISSION_DENIED",
					Message:               "no permission on the online table",
				},
			},
		},
	})

	assert.Equal(t, []string{"mf-kept (PERMISSION_DENIED): no permission on the online table"}, failures)
}

func TestMaterializationSetChangeFailuresFromDeletionProgress(t *testing.T) {
	failures := materializationSetChangeFailures(&ml.MaterializationSetOperationMetadata{
		DeletionProgress: &ml.MaterializationSetDeletionProgress{
			FailedMaterializedFeatures: []ml.MaterializedFeatureChangeFailure{
				{MaterializedFeatureId: "mf-1", ErrorCode: "INTERNAL_ERROR", Message: "pipeline stuck"},
				{MaterializedFeatureId: "mf-2", ErrorCode: "RESOURCE_CONFLICT", Message: "in use"},
			},
		},
	})

	assert.Equal(t, []string{
		"mf-1 (INTERNAL_ERROR): pipeline stuck",
		"mf-2 (RESOURCE_CONFLICT): in use",
	}, failures)
}

func TestMaterializationSetChangeFailuresWithoutFailedMembers(t *testing.T) {
	// A creation carries no progress arm at all, and a change that fully applied carries one
	// naming no failure; neither has a member to report.
	assert.Empty(t, materializationSetChangeFailures(&ml.MaterializationSetOperationMetadata{}))
	assert.Empty(t, materializationSetChangeFailures(&ml.MaterializationSetOperationMetadata{
		DeletionProgress: &ml.MaterializationSetDeletionProgress{
			DeletedMaterializedFeatureIds: []string{"mf-1"},
		},
	}))
	assert.Empty(t, materializationSetChangeFailures(nil))
}

func TestMaterializationSetOperationFailureNamesMembersLeftUnchanged(t *testing.T) {
	waitErr := errors.New("operation failed: [INTERNAL_ERROR] Changed 0 of 1 materialized features")
	err := materializationSetOperationFailure(operationStub{
		name: "operations/abc",
		metadata: &ml.MaterializationSetOperationMetadata{
			MaterializationSetId: "set-1",
			UpdateProgress: &ml.MaterializationSetUpdateProgress{
				FailedMaterializedFeatures: []ml.MaterializedFeatureChangeFailure{
					{MaterializedFeatureId: "mf-1", ErrorCode: "INTERNAL_ERROR", Message: "pipeline stuck"},
				},
			},
		},
	}, waitErr)

	assert.EqualError(t, err, "materialization set set-1: operation failed: [INTERNAL_ERROR] Changed 0 of 1 "+
		"materialized features; members left unchanged: mf-1 (INTERNAL_ERROR): pipeline stuck")
	assert.ErrorIs(t, err, waitErr)
	_, isAPIError := errors.AsType[*apierr.APIError](err)
	assert.False(t, isAPIError)
}

func TestMaterializationSetOperationFailureWithoutFailedMembers(t *testing.T) {
	waitErr := errors.New("operation failed: [INVALID_PARAMETER_VALUE] Batch and streaming features cannot be mixed")
	err := materializationSetOperationFailure(operationStub{
		name:     "operations/abc",
		metadata: &ml.MaterializationSetOperationMetadata{MaterializationSetId: "set-1"},
	}, waitErr)

	assert.EqualError(t, err, "materialization set set-1: operation failed: [INVALID_PARAMETER_VALUE] Batch and "+
		"streaming features cannot be mixed")
	assert.ErrorIs(t, err, waitErr)
}

// TestMaterializationSetMembershipChangeAction enumerates every path shape the planner hands this
// resource: a whole member and the whole member list are an update unless they hold a member the
// deployed set lacks, a member's feature name is skipped, and every other path keeps the action the
// rules gave it.
func TestMaterializationSetMembershipChangeAction(t *testing.T) {
	const member = "materialized_features[member='feature_name=main.ns.feat|online_store_name=store|is_streaming_mode=false']"
	const streamingMember = "materialized_features[member='feature_name=main.ns.feat|online_store_name=store|is_streaming_mode=true']"
	const movedStoreMember = "materialized_features[member='feature_name=main.ns.feat|online_store_name=other|is_streaming_mode=false']"
	const addedMember = "materialized_features[member='feature_name=main.ns.other|is_streaming_mode=false']"

	deployed := ml.MaterializedFeature{
		FeatureName:       "main.ns.feat",
		OnlineStoreConfig: &ml.OnlineStoreConfig{OnlineStoreName: "store"},
	}
	added := ml.MaterializedFeature{FeatureName: "main.ns.other"}
	turnedStreaming := deployed
	turnedStreaming.StreamingMode = &ml.StreamingMode{}
	movedStore := deployed
	movedStore.OnlineStoreConfig = &ml.OnlineStoreConfig{OnlineStoreName: "other"}
	mixedCase := deployed
	mixedCase.FeatureName = "main.NS.Feat"
	remote := &ml.MaterializationSet{MaterializedFeatures: []ml.MaterializedFeature{deployed}}

	for _, test := range []struct {
		name   string
		path   string
		new    any
		remote *ml.MaterializationSet
		action deployplan.ActionType
		reason string
	}{
		{
			name:   "member the deployed set lacks",
			path:   addedMember,
			new:    added,
			remote: remote,
			action: deployplan.Recreate,
			reason: reasonMemberAdded,
		},
		{
			name:   "member whose trigger turned streaming",
			path:   streamingMember,
			new:    turnedStreaming,
			remote: remote,
			action: deployplan.Recreate,
			reason: reasonMemberAdded,
		},
		{
			name:   "member whose online store changed",
			path:   movedStoreMember,
			new:    movedStore,
			remote: remote,
			action: deployplan.Recreate,
			reason: reasonMemberAdded,
		},
		{
			name:   "member the deployed set has",
			path:   member,
			new:    deployed,
			remote: remote,
			action: deployplan.Update,
			reason: "immutable",
		},
		{
			name:   "member the deployed set has, naming its feature in other case",
			path:   member,
			new:    mixedCase,
			remote: remote,
			action: deployplan.Update,
			reason: "immutable",
		},
		{
			name:   "member removed",
			path:   member,
			remote: remote,
			action: deployplan.Update,
			reason: "immutable",
		},
		{
			name:   "list holding a member the deployed set lacks",
			path:   "materialized_features",
			new:    []ml.MaterializedFeature{deployed, added},
			remote: remote,
			action: deployplan.Recreate,
			reason: reasonMemberAdded,
		},
		{
			name:   "list the deployed set has",
			path:   "materialized_features",
			new:    []ml.MaterializedFeature{deployed},
			remote: remote,
			action: deployplan.Update,
			reason: "immutable",
		},
		{
			name:   "list emptied",
			path:   "materialized_features",
			remote: remote,
			action: deployplan.Update,
			reason: "immutable",
		},
		{
			name:   "set missing remotely",
			path:   addedMember,
			new:    added,
			action: deployplan.Update,
			reason: "immutable",
		},
		{
			name:   "feature name field",
			path:   member + ".feature_name",
			new:    "main.NS.Feat",
			remote: remote,
			action: deployplan.Skip,
			reason: reasonFeatureNameCaseOnly,
		},
		{
			name:   "trigger field",
			path:   member + ".cron_schedule_trigger",
			remote: remote,
			action: deployplan.Recreate,
			reason: "immutable",
		},
		{
			name:   "cron expression field",
			path:   member + ".cron_schedule_trigger.cron_expression",
			new:    "0 1 * * * ?",
			remote: remote,
			action: deployplan.Recreate,
			reason: "immutable",
		},
		{
			name:   "destination field",
			path:   member + ".online_store_config.table_name_prefix",
			remote: remote,
			action: deployplan.Recreate,
			reason: "immutable",
		},
		{
			name:   "set id",
			path:   "materialization_set_id",
			remote: remote,
			action: deployplan.Recreate,
			reason: "immutable",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			path, err := structpath.ParsePath(test.path)
			require.NoError(t, err)

			change := &ChangeDesc{Action: deployplan.Recreate, Reason: "immutable", New: test.new}
			require.NoError(t, (&ResourceMaterializationSet{}).OverrideChangeDesc(
				t.Context(), path, change, test.remote))
			assert.Equal(t, test.action, change.Action)
			assert.Equal(t, test.reason, change.Reason)
		})
	}
}

func TestMaterializationSetPauseOverrideUsesEffectiveValue(t *testing.T) {
	memberKey := "feature_name=main.ns.feat|is_streaming_mode=false"

	for _, test := range []struct {
		name       string
		path       string
		configured any
		remote     ml.MaterializedFeature
		action     deployplan.ActionType
		reason     string
	}{
		{
			name:       "explicit pause differs",
			path:       "cron_schedule_trigger.paused",
			configured: true,
			remote: ml.MaterializedFeature{
				FeatureName:         "main.ns.feat",
				CronScheduleTrigger: &ml.CronSchedule{Paused: false},
			},
			action: deployplan.Update,
			reason: reasonMaterializationSetPause,
		},
		{
			name: "omitted pause resumes out-of-band pause",
			path: "cron_schedule_trigger.paused",
			remote: ml.MaterializedFeature{
				FeatureName:         "main.ns.feat",
				CronScheduleTrigger: &ml.CronSchedule{Paused: true},
			},
			action: deployplan.Update,
			reason: reasonMaterializationSetPause,
		},
		{
			name: "omitted pause already resumed",
			path: "cron_schedule_trigger.paused",
			remote: ml.MaterializedFeature{
				FeatureName:         "main.ns.feat",
				CronScheduleTrigger: &ml.CronSchedule{Paused: false},
			},
			action: deployplan.Skip,
			reason: deployplan.ReasonRemoteAlreadySet,
		},
		{
			name:       "explicit pause already set",
			path:       "cron_schedule_trigger.paused",
			configured: true,
			remote: ml.MaterializedFeature{
				FeatureName:         "main.ns.feat",
				CronScheduleTrigger: &ml.CronSchedule{Paused: true},
			},
			action: deployplan.Skip,
			reason: deployplan.ReasonRemoteAlreadySet,
		},
		{
			name:       "table pause differs",
			path:       "table_trigger.paused",
			configured: true,
			remote: ml.MaterializedFeature{
				FeatureName:  "main.ns.feat",
				TableTrigger: &ml.TableTrigger{Paused: false},
			},
			action: deployplan.Update,
			reason: reasonMaterializationSetPause,
		},
		{
			name:       "batch derived schedule can be paused",
			path:       "cron_schedule_trigger.paused",
			configured: true,
			remote: ml.MaterializedFeature{
				FeatureName: "main.ns.feat",
				CronScheduleTrigger: &ml.CronSchedule{
					Mode:   ml.CronScheduleModeDerived,
					Paused: false,
				},
			},
			action: deployplan.Update,
			reason: reasonMaterializationSetPause,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			path := structpath.MustParsePath(
				"materialized_features[member='" + memberKey + "']." + test.path)
			change := &ChangeDesc{Action: deployplan.Recreate, Reason: "immutable", New: test.configured}
			remote := &ml.MaterializationSet{MaterializedFeatures: []ml.MaterializedFeature{test.remote}}

			require.NoError(t, (&ResourceMaterializationSet{}).OverrideChangeDesc(
				t.Context(), path, change, remote))

			assert.Equal(t, test.action, change.Action)
			assert.Equal(t, test.reason, change.Reason)
		})
	}
}

// TestMaterializationSetDestinationSuppressionStillReachesMemberFields keeps the two blocks of
// OverrideChangeDesc disjoint: widening the membership carve-out to one segment must not shadow the
// input-only suppression, which only ever sees a member's destination three segments down.
func TestMaterializationSetDestinationSuppressionStillReachesMemberFields(t *testing.T) {
	path, err := structpath.ParsePath(
		"materialized_features[member='feature_name=main.ns.feat|is_streaming_mode=false'].offline_store_config")
	require.NoError(t, err)

	change := &ChangeDesc{Action: deployplan.Recreate, Reason: "spec:immutable", New: "declared"}
	require.NoError(t, (&ResourceMaterializationSet{}).OverrideChangeDesc(
		t.Context(), path, change, nil))

	assert.Equal(t, deployplan.Skip, change.Action)
	assert.Equal(t, "input_only_not_returned", change.Reason)
}

func TestWithLowercaseFeatureNamesCopiesTheSet(t *testing.T) {
	config := ml.MaterializationSet{MaterializedFeatures: []ml.MaterializedFeature{
		{FeatureName: "main.MySchema.Feat"},
		{FeatureName: "main.myschema.other"},
	}}

	sent := withLowercaseFeatureNames(config)

	assert.Equal(t, "main.myschema.feat", sent.MaterializedFeatures[0].FeatureName)
	assert.Equal(t, "main.myschema.other", sent.MaterializedFeatures[1].FeatureName)
	assert.Equal(t, "main.MySchema.Feat", config.MaterializedFeatures[0].FeatureName)
}
