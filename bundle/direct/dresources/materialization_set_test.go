package dresources

import (
	"errors"
	"testing"

	"github.com/databricks/cli/bundle/config/resources"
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
		{"member the deployed set lacks", addedMember, added, remote, deployplan.Recreate, reasonMemberAdded},
		{"member whose trigger turned streaming", streamingMember, turnedStreaming, remote, deployplan.Recreate, reasonMemberAdded},
		{"member whose online store changed", movedStoreMember, movedStore, remote, deployplan.Recreate, reasonMemberAdded},
		{"member the deployed set has", member, deployed, remote, deployplan.Update, "immutable"},
		{"member the deployed set has, naming its feature in other case", member, mixedCase, remote, deployplan.Update, "immutable"},
		{"member removed", member, nil, remote, deployplan.Update, "immutable"},
		{"list holding a member the deployed set lacks", "materialized_features", []ml.MaterializedFeature{deployed, added}, remote, deployplan.Recreate, reasonMemberAdded},
		{"list the deployed set has", "materialized_features", []ml.MaterializedFeature{deployed}, remote, deployplan.Update, "immutable"},
		{"list emptied", "materialized_features", nil, remote, deployplan.Update, "immutable"},
		{"set missing remotely", addedMember, added, nil, deployplan.Update, "immutable"},
		{"feature name field", member + ".feature_name", "main.NS.Feat", remote, deployplan.Skip, reasonFeatureNameCaseOnly},
		{"cron pause field", member + ".cron_schedule_trigger.paused", true, remote, deployplan.Update, ""},
		{"table pause field", member + ".table_trigger.paused", true, remote, deployplan.Update, ""},
		{"trigger field", member + ".cron_schedule_trigger", nil, remote, deployplan.Recreate, "immutable"},
		{"cron expression field", member + ".cron_schedule_trigger.cron_expression", "0 1 * * * ?", remote, deployplan.Recreate, "immutable"},
		{"destination field", member + ".online_store_config.table_name_prefix", nil, remote, deployplan.Recreate, "immutable"},
		{"set id", "materialization_set_id", nil, remote, deployplan.Recreate, "immutable"},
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

func materializationSetMemberPath(member ml.MaterializedFeature, suffix string) string {
	keyName, key := resources.MaterializedFeatureMemberKey(member)
	return "materialized_features[" + keyName + "=" + structpath.EncodeMapKey(key) + "]." + suffix
}

func TestMaterializationSetPauseUpdateUsesSparseMembersAndNarrowMasks(t *testing.T) {
	cronMember := ml.MaterializedFeature{
		FeatureName: "main.MySchema.cron_feat",
		OfflineStoreConfig: &ml.OfflineStoreConfig{
			CatalogName:     "main",
			SchemaName:      "myschema",
			TableNamePrefix: "cron",
		},
		CronScheduleTrigger: &ml.CronSchedule{
			Mode:           ml.CronScheduleModeManual,
			CronExpression: "0 0 * * * ?",
			Paused:         true,
		},
	}
	tableMember := ml.MaterializedFeature{
		FeatureName: "main.myschema.table_feat",
		OnlineStoreConfig: &ml.OnlineStoreConfig{
			OnlineStoreName: "store",
			CatalogName:     "main",
			SchemaName:      "myschema",
			TableNamePrefix: "table",
		},
		TableTrigger: &ml.TableTrigger{
			Condition: ml.TableTriggerTableTriggerConditionTableTriggerConditionAnyUpdated,
			Paused:    false,
		},
	}
	unchangedMember := ml.MaterializedFeature{
		FeatureName:         "main.myschema.unchanged",
		CronScheduleTrigger: &ml.CronSchedule{Paused: true},
	}
	config := ml.MaterializationSet{MaterializedFeatures: []ml.MaterializedFeature{
		cronMember,
		tableMember,
		unchangedMember,
	}}
	changes := Changes{
		materializationSetMemberPath(cronMember, "cron_schedule_trigger.paused"): {
			Action: deployplan.Update,
			New:    true,
		},
		materializationSetMemberPath(tableMember, "table_trigger.paused"): {
			Action: deployplan.Update,
			Old:    true,
			New:    nil,
		},
	}

	update, masks, err := materializationSetUpdate(config, changes)
	require.NoError(t, err)
	assert.Equal(t, []string{
		materializationSetCronPausedMask,
		materializationSetTablePausedMask,
	}, masks)
	require.Len(t, update.MaterializedFeatures, 2)

	assert.Equal(t, ml.MaterializedFeature{
		FeatureName: "main.MySchema.cron_feat",
		CronScheduleTrigger: &ml.CronSchedule{
			Paused:          true,
			ForceSendFields: []string{"Paused"},
		},
	}, update.MaterializedFeatures[0])
	assert.Equal(t, ml.MaterializedFeature{
		FeatureName: "main.myschema.table_feat",
		OnlineStoreConfig: &ml.OnlineStoreConfig{
			OnlineStoreName: "store",
		},
		TableTrigger: &ml.TableTrigger{
			Paused:          false,
			ForceSendFields: []string{"Paused"},
		},
	}, update.MaterializedFeatures[1])
}

func TestMaterializationSetPauseUpdateKeepsBroadSemanticsForCombinedChanges(t *testing.T) {
	member := ml.MaterializedFeature{
		FeatureName:         "main.myschema.feat",
		CronScheduleTrigger: &ml.CronSchedule{Paused: true},
	}
	config := ml.MaterializationSet{MaterializedFeatures: []ml.MaterializedFeature{member}}
	changes := Changes{
		materializationSetMemberPath(member, "cron_schedule_trigger.paused"): {
			Action: deployplan.Update,
		},
		"materialized_features": {
			Action: deployplan.Update,
		},
	}

	update, masks, err := materializationSetUpdate(config, changes)
	require.NoError(t, err)
	assert.Equal(t, []string{"*"}, masks)
	assert.Equal(t, config, update)
}

func TestMaterializationSetPauseUpdateIgnoresSuppressedChanges(t *testing.T) {
	member := ml.MaterializedFeature{
		FeatureName:         "main.myschema.feat",
		CronScheduleTrigger: &ml.CronSchedule{Paused: false},
	}
	changes := Changes{
		materializationSetMemberPath(member, "cron_schedule_trigger.paused"): {
			Action: deployplan.Update,
		},
		"materialization_set_id": {
			Action: deployplan.Skip,
		},
	}

	update, masks, err := materializationSetUpdate(
		ml.MaterializationSet{MaterializedFeatures: []ml.MaterializedFeature{member}},
		changes,
	)
	require.NoError(t, err)
	assert.Equal(t, []string{materializationSetCronPausedMask}, masks)
	require.Len(t, update.MaterializedFeatures, 1)
	assert.Contains(t, update.MaterializedFeatures[0].CronScheduleTrigger.ForceSendFields, "Paused")
}
