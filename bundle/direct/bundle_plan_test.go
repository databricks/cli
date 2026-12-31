package direct

import (
	"bytes"
	"path/filepath"
	"slices"
	"testing"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/bundle/direct/dstate"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/yamlloader"
	"github.com/databricks/cli/libs/structs/structdiff"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structvar"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/databricks/databricks-sdk-go/service/compute"
	"github.com/databricks/databricks-sdk-go/service/dataquality"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/databricks/databricks-sdk-go/service/ml"
	"github.com/databricks/databricks-sdk-go/service/pipelines"
	"github.com/databricks/databricks-sdk-go/service/serving"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAdoptionProvenanceSavedPlanValidation(test *testing.T) {
	db := &dstate.DeploymentState{}
	data := dstate.NewDatabase("lineage", 3)
	data.Features = map[string]struct{}{dstate.FeatureDeploymentHistoryShadow: {}}
	db.OpenWithData(filepath.Join(test.TempDir(), "resources.json"), data)
	plan := &deployplan.Plan{Lineage: "lineage", Serial: 3, Features: db.StateFeatures()}
	require.NoError(test, ValidatePlanAgainstState(db, plan))
	db.EnableAdoptionProvenance()
	assert.ErrorContains(test, ValidatePlanAgainstState(db, plan), "different set of state features")
	plan.Features = db.StateFeatures()
	require.NoError(test, ValidatePlanAgainstState(db, plan))
	plan.Lineage = "older-lineage"
	assert.ErrorContains(test, ValidatePlanAgainstState(db, plan), "plan lineage")
	plan.Lineage = "lineage"
	plan.Serial = 2
	assert.ErrorContains(test, ValidatePlanAgainstState(db, plan), "plan serial 2 does not match state serial 3")
}

func TestDynPathToStructPath(t *testing.T) {
	tests := []struct {
		path     dyn.Path
		expected string
	}{
		{
			path:     dyn.NewPath(dyn.Key("foo"), dyn.Key("bar")),
			expected: "foo.bar",
		},
		{
			path:     dyn.NewPath(dyn.Key("foo"), dyn.Index(1), dyn.Key("bar")),
			expected: "foo[1].bar",
		},
		{
			path:     dyn.NewPath(dyn.Key("configuration"), dyn.Key("europris.swipe.egress_streaming_schema")),
			expected: "configuration['europris.swipe.egress_streaming_schema']",
		},
		{
			path:     dyn.NewPath(dyn.Key("tags"), dyn.Key("it's.here")),
			expected: "tags['it''s.here']",
		},
	}

	for _, tc := range tests {
		node := dynPathToStructPath(tc.path)
		assert.Equal(t, tc.expected, node.String())
	}
}

// extractReferences gates references on the state type: a reference in an input-only field
// (e.g. a bundle:"readonly" field like volumes' volume_path) must not become a dependency,
// while references in state fields (e.g. comment) are still extracted.
func TestExtractReferences_ExcludesReadonlyFields(t *testing.T) {
	adapters, err := dresources.InitAll(nil)
	require.NoError(t, err)
	// The volume state type is VolumeState, which has comment but not
	// volume_path.
	stateType := adapters["volumes"].StateType()

	const yml = `
resources:
  volumes:
    v:
      catalog_name: main
      schema_name: myschema
      name: myvol
      comment: "${resources.schemas.kept.name}"
      volume_path: "/Volumes/main/${resources.schemas.dropped.name}/myvol"
`
	root, err := yamlloader.LoadYAML("test", bytes.NewBufferString(yml))
	require.NoError(t, err)

	refs, err := extractReferences(root, "resources.volumes.v", stateType)
	require.NoError(t, err)

	assert.Equal(t, map[string]string{
		"comment": "${resources.schemas.kept.name}",
	}, refs)
}

func TestShouldSkipBackendDefault_ManagedPropertiesOnly(t *testing.T) {
	// Rules mirror the schemas backend_defaults in schemas.yml, but the test is
	// deliberately self-contained so that edits to schemas.yml don't break it.
	// The real wiring is covered by acceptance/bundle/resources/schemas/drift.
	managedDefaults, err := structpath.ParsePattern("properties['unity.catalog.managed.*.defaults.*']")
	require.NoError(t, err)
	cfg := &dresources.ResourceLifecycleConfig{
		BackendDefaults: []dresources.BackendDefaultRule{
			{Field: managedDefaults},
		},
	}

	tests := []struct {
		name     string
		path     string
		remote   any
		expected bool
	}{
		{
			name:     "managed delta row tracking property",
			path:     "properties['unity.catalog.managed.delta.defaults.delta.enableRowTracking']",
			remote:   "true",
			expected: true,
		},
		{
			name:     "managed iceberg catalog property",
			path:     "properties['unity.catalog.managed.iceberg.defaults.delta.feature.catalogManaged']",
			remote:   "true",
			expected: true,
		},
		{
			name:     "managed delta cluster by auto property",
			path:     "properties['unity.catalog.managed.delta.defaults.defaultClusterByAuto']",
			remote:   "true",
			expected: true,
		},
		{
			name:     "managed delta checkpoint policy property",
			path:     "properties['unity.catalog.managed.delta.defaults.delta.checkpointPolicy']",
			remote:   "v2",
			expected: true,
		},
		{
			name:     "managed delta feature catalogManaged property",
			path:     "properties['unity.catalog.managed.delta.defaults.delta.feature.catalogManaged']",
			remote:   "supported",
			expected: true,
		},
		{
			name:     "unmanaged remote-only property is not skipped",
			path:     "properties['custom.remote_only']",
			remote:   "true",
			expected: false,
		},
		{
			name:     "managed prefix without defaults segment is not skipped",
			path:     "properties['unity.catalog.managed.delta.other.delta.enableRowTracking']",
			remote:   "true",
			expected: false,
		},
		{
			name:     "managed-only parent properties map is skipped",
			path:     "properties",
			remote:   map[string]string{"unity.catalog.managed.delta.defaults.delta.enableRowTracking": "true"},
			expected: true,
		},
		{
			name:     "mixed parent properties map is not skipped",
			path:     "properties",
			remote:   map[string]string{"unity.catalog.managed.delta.defaults.delta.enableRowTracking": "true", "custom.remote_only": "true"},
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path, err := structpath.ParsePath(tt.path)
			require.NoError(t, err)

			reason, ok := shouldSkipBackendDefault(cfg, path, &deployplan.ChangeDesc{
				Old:    nil,
				New:    nil,
				Remote: tt.remote,
			})

			assert.Equal(t, tt.expected, ok)
			if tt.expected {
				assert.Equal(t, deployplan.ReasonBackendDefault, reason)
			} else {
				assert.Empty(t, reason)
			}
		})
	}
}

// A schema created with SQL carries properties.owner = "root" that no config declares (#6986).
// Unlike the test above this reads the real schemas.yml: the rule's key and pinned value are
// the fix. Only that remote-only value is a backend default; an owner the config declares or
// stops declaring, another value and any other undeclared key still plan an update.
func TestSchemaOwnerPropertyBackendDefault(t *testing.T) {
	adapter, err := dresources.NewAdapter(dresources.SupportedResources["schemas"], "schemas", nil)
	require.NoError(t, err)

	tests := []struct {
		name     string
		field    string
		ch       *deployplan.ChangeDesc
		expected deployplan.ActionType
	}{
		{
			// No properties in the config: structdiff reports the whole remote map.
			name:     "undeclared owner alone",
			field:    "properties",
			ch:       &deployplan.ChangeDesc{Remote: map[string]string{"owner": "root"}},
			expected: deployplan.Skip,
		},
		{
			name:  "undeclared owner next to managed defaults",
			field: "properties",
			ch: &deployplan.ChangeDesc{Remote: map[string]string{
				"owner": "root",
				"unity.catalog.managed.delta.defaults.delta.enableRowTracking": "true",
			}},
			expected: deployplan.Skip,
		},
		{
			// The config declares other properties: structdiff reports each key.
			name:     "undeclared owner next to declared properties",
			field:    "properties['owner']",
			ch:       &deployplan.ChangeDesc{Remote: "root"},
			expected: deployplan.Skip,
		},
		{
			name:     "undeclared owner with another value",
			field:    "properties['owner']",
			ch:       &deployplan.ChangeDesc{Remote: "alice"},
			expected: deployplan.Update,
		},
		{
			name:     "undeclared owner next to another undeclared property",
			field:    "properties",
			ch:       &deployplan.ChangeDesc{Remote: map[string]string{"owner": "root", "team": "data"}},
			expected: deployplan.Update,
		},
		{
			name:     "declared owner differs from remote",
			field:    "properties['owner']",
			ch:       &deployplan.ChangeDesc{Old: "dabs", New: "dabs", Remote: "root"},
			expected: deployplan.Update,
		},
		{
			name:     "declared owner removed from config",
			field:    "properties['owner']",
			ch:       &deployplan.ChangeDesc{Old: "root", New: nil, Remote: "root"},
			expected: deployplan.Update,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			changes := deployplan.Changes{tt.field: tt.ch}
			require.NoError(t, addPerFieldActions(t.Context(), adapter, nil, changes, nil, nil, nil))
			assert.Equal(t, tt.expected, tt.ch.Action)
			if tt.expected == deployplan.Skip {
				assert.Equal(t, deployplan.ReasonBackendDefault, tt.ch.Reason)
			}
		})
	}
}

// A field present in StateType but absent from RemoteType (input-only, e.g. external
// locations' skip_validation) reads back nil, so a coincidental new == remote must NOT
// trip RemoteAlreadySet — that would skip a real local change. A field present in RemoteType
// (jobs' max_concurrent_runs) is not affected.
func TestIsFieldMissingInRemote(t *testing.T) {
	adapters, err := dresources.InitAll(nil)
	require.NoError(t, err)

	tests := []struct {
		resource string
		path     string
		expected bool
	}{
		{"external_locations", "skip_validation", true},
		{"jobs", "max_concurrent_runs", false},
		{"jobs", "name", false},
	}

	for _, tt := range tests {
		t.Run(tt.resource+"."+tt.path, func(t *testing.T) {
			adapter, ok := adapters[tt.resource]
			require.True(t, ok)
			path, err := structpath.ParsePath(tt.path)
			require.NoError(t, err)
			assert.Equal(t, tt.expected, isFieldMissingInRemote(adapter, path))
		})
	}
}

// TestRemoteAlreadySetGuards drives addPerFieldActions directly to pin the two guards that
// keep the RemoteAlreadySet shortcut from swallowing a real local change when the remote
// value is fabricated (read back as a fixed nil/zero rather than the true remote value):
//   - a field declared ignore_remote_changes (present in RemoteType, e.g. pipelines' run_as)
//   - a field absent from RemoteType (missing_in_remote, e.g. external_locations' skip_validation)
//
// In both cases a genuine local change (old != new) that coincidentally makes new == remote
// must still classify as Update, not Skip/remote_already_set.
func TestRemoteAlreadySetGuards(t *testing.T) {
	adapters, err := dresources.InitAll(nil)
	require.NoError(t, err)

	runAs := &pipelines.RunAs{UserName: "someone@example.test"}

	tests := []struct {
		name           string
		resource       string
		field          string
		ch             *deployplan.ChangeDesc
		expectedAction deployplan.ActionType
		expectedReason string
	}{
		{
			// ignore_remote_changes guard: run_as read back nil, config changed A -> B.
			name:           "ignore_remote_changes real local change",
			resource:       "pipelines",
			field:          "run_as",
			ch:             &deployplan.ChangeDesc{Old: runAs, New: nil, Remote: nil},
			expectedAction: deployplan.Update,
		},
		{
			// missing_in_remote guard: skip_validation absent from RemoteType (remote nil),
			// config unset the field it previously had.
			name:           "missing_in_remote real local change",
			resource:       "external_locations",
			field:          "skip_validation",
			ch:             &deployplan.ChangeDesc{Old: true, New: nil, Remote: nil},
			expectedAction: deployplan.Update,
		},
		{
			// Control: a real remote value that matches config is correctly skipped.
			name:           "genuine remote_already_set is a state-only update",
			resource:       "jobs",
			field:          "max_concurrent_runs",
			ch:             &deployplan.ChangeDesc{Old: 1, New: 2, Remote: 2},
			expectedAction: deployplan.Update,
			expectedReason: deployplan.ReasonRemoteAlreadySet,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			adapter, ok := adapters[tt.resource]
			require.True(t, ok)
			changes := deployplan.Changes{tt.field: tt.ch}
			err := addPerFieldActions(t.Context(), adapter, nil, changes, nil, nil, nil)
			require.NoError(t, err)
			assert.Equal(t, tt.expectedAction, tt.ch.Action)
			assert.Equal(t, tt.expectedReason == deployplan.ReasonRemoteAlreadySet, tt.ch.StateOnly)
			if tt.expectedReason != "" {
				assert.Equal(t, tt.expectedReason, tt.ch.Reason)
			} else {
				assert.NotEqual(t, deployplan.ReasonRemoteAlreadySet, tt.ch.Reason, "a real local change must not be skipped as remote_already_set")
			}
		})
	}
}

// TestFollowsParentRename pins when an ID field that references a renamed parent is
// re-keyed (an update that changes the ID) instead of recreated: only a provided_id_field that is also one of the
// resource's parent_id_fields, of a resource with DoUpdateWithID, and only if it was under that
// parent before the rename.
func TestFollowsParentRename(t *testing.T) {
	adapters, err := dresources.InitAll(nil)
	require.NoError(t, err)

	tests := []struct {
		name           string
		resource       string
		field          string
		old            string
		expectedAction deployplan.ActionType
		changesID      bool
	}{
		{
			name:           "child of the renamed parent follows it",
			resource:       "volumes",
			field:          "schema_name",
			old:            "s_old",
			expectedAction: deployplan.Update,
			changesID:      true,
		},
		{
			name:           "child moved from another parent is recreated",
			resource:       "volumes",
			field:          "schema_name",
			old:            "other",
			expectedAction: deployplan.Recreate,
		},
		{
			name:           "own name referencing the renamed parent is recreated",
			resource:       "secrets",
			field:          "name",
			old:            "s_old",
			expectedAction: deployplan.Recreate,
		},
		{
			name:           "recreate_on_changes field is recreated",
			resource:       "volumes",
			field:          "storage_location",
			old:            "s_old",
			expectedAction: deployplan.Recreate,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			adapter, ok := adapters[tt.resource]
			require.True(t, ok)
			ch := &deployplan.ChangeDesc{Old: tt.old, New: "s_new", Remote: tt.old}
			parentRenames := map[string]*deployplan.ChangeDesc{
				tt.field: {Action: deployplan.Update, ChangesID: true, Reason: "id_changes", Old: "s_old", New: "s_new", Remote: "s_old"},
			}
			require.NoError(t, addPerFieldActions(t.Context(), adapter, nil, deployplan.Changes{tt.field: ch}, nil, nil, parentRenames))
			assert.Equal(t, tt.expectedAction, ch.Action)
			assert.Equal(t, tt.changesID, ch.ChangesID)
		})
	}
}

// TestRecreateBackendDefault pins the implicit backend-default behavior for
// recreate_on_changes fields (recreateOrBackendDefault): an immutable field the
// config never set (old and new nil) but the backend populated (remote set) is left
// in place instead of recreating, without any explicit backend_defaults entry. A
// genuine local change to the same field still recreates. This is what generalizes
// the trace_location fix to every optional immutable field.
func TestRecreateBackendDefault(t *testing.T) {
	adapters, err := dresources.InitAll(nil)
	require.NoError(t, err)

	tests := []struct {
		name           string
		resource       string
		field          string
		ch             *deployplan.ChangeDesc
		expectedAction deployplan.ActionType
		expectedReason string
	}{
		{
			// artifact_location is recreate_on_changes with no backend_defaults entry.
			name:           "config-absent immutable field the backend set is left in place",
			resource:       "experiments",
			field:          "artifact_location",
			ch:             &deployplan.ChangeDesc{Old: nil, New: nil, Remote: "dbfs:/databricks/mlflow-tracking/123"},
			expectedAction: deployplan.Skip,
			expectedReason: deployplan.ReasonImmutableBackendValue,
		},
		{
			// A real change to the immutable field still recreates.
			name:           "changed immutable field recreates",
			resource:       "experiments",
			field:          "artifact_location",
			ch:             &deployplan.ChangeDesc{Old: "s3://a", New: "s3://b", Remote: "s3://a"},
			expectedAction: deployplan.Recreate,
		},
		{
			// volumes.storage_location: same shape, different resource.
			name:           "managed volume storage_location left in place",
			resource:       "volumes",
			field:          "storage_location",
			ch:             &deployplan.ChangeDesc{Old: nil, New: nil, Remote: "s3://bucket/vol"},
			expectedAction: deployplan.Skip,
			expectedReason: deployplan.ReasonImmutableBackendValue,
		},
		{
			name:     "explicit empty immutable message recreates",
			resource: "materialization_sets",
			field: "materialized_features[member='feature_name=main.ns.feat|" +
				"is_streaming_mode=false'].external_trigger",
			ch:             &deployplan.ChangeDesc{New: ml.ExternalTrigger{}},
			expectedAction: deployplan.Recreate,
			expectedReason: "immutable",
		},
		{
			name:     "removing an empty immutable message recreates",
			resource: "materialization_sets",
			field: "materialized_features[member='feature_name=main.ns.feat|" +
				"is_streaming_mode=false'].external_trigger",
			ch: &deployplan.ChangeDesc{
				Old: ml.ExternalTrigger{}, Remote: ml.ExternalTrigger{},
			},
			expectedAction: deployplan.Recreate,
			expectedReason: "immutable",
		},
		{
			name:     "unchanged managed empty immutable message is skipped",
			resource: "materialization_sets",
			field: "materialized_features[member='feature_name=main.ns.feat|" +
				"is_streaming_mode=false'].external_trigger",
			ch: &deployplan.ChangeDesc{
				Old: ml.ExternalTrigger{}, New: ml.ExternalTrigger{},
			},
			expectedAction: deployplan.Skip,
			expectedReason: deployplan.ReasonEmpty,
		},
		{
			name:     "undeclared empty immutable message is left in place",
			resource: "materialization_sets",
			field: "materialized_features[member='feature_name=main.ns.feat|" +
				"is_streaming_mode=false'].external_trigger",
			ch:             &deployplan.ChangeDesc{Remote: ml.ExternalTrigger{}},
			expectedAction: deployplan.Skip,
			expectedReason: deployplan.ReasonEmpty,
		},
		{
			name:     "explicit empty backend default stays skipped",
			resource: "materialization_sets",
			field: "materialized_features[member='feature_name=main.ns.feat|" +
				"is_streaming_mode=false'].table_trigger",
			ch:             &deployplan.ChangeDesc{New: ml.TableTrigger{}},
			expectedAction: deployplan.Skip,
			expectedReason: deployplan.ReasonEmpty,
		},
		{
			name:     "empty immutable list omitted by state stays skipped",
			resource: "instance_pools",
			field:    "preloaded_spark_versions",
			ch: &deployplan.ChangeDesc{
				Old: []string(nil), New: []string{}, Remote: []string(nil),
			},
			expectedAction: deployplan.Skip,
			expectedReason: deployplan.ReasonEmpty,
		},
		{
			name:     "empty immutable map omitted by state stays skipped",
			resource: "materialization_sets",
			field: "materialized_features[member='feature_name=main.ns.feat|" +
				"is_streaming_mode=false'].tags",
			ch: &deployplan.ChangeDesc{
				Old: map[string]string(nil), New: map[string]string{}, Remote: map[string]string(nil),
			},
			expectedAction: deployplan.Skip,
			expectedReason: deployplan.ReasonEmpty,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			adapter, ok := adapters[tt.resource]
			require.True(t, ok)
			changes := deployplan.Changes{tt.field: tt.ch}
			require.NoError(t, addPerFieldActions(t.Context(), adapter, nil, changes, nil, nil, nil))
			assert.Equal(t, tt.expectedAction, tt.ch.Action)
			if tt.expectedReason != "" {
				assert.Equal(t, tt.expectedReason, tt.ch.Reason)
			}
		})
	}
}

// TestScalarZeroChange pins the handling of a zero integer in addPerFieldActions:
// an explicit config zero is a real, force-sent value and must update, while a
// zero the backend echoes for a field nobody set stays a no-op. gcp_attributes.local_ssd_count
// is the motivating field (GCP does not reliably echo it, so it never converged before).
func TestScalarZeroChange(t *testing.T) {
	adapters, err := dresources.InitAll(nil)
	require.NoError(t, err)

	tests := []struct {
		name           string
		field          string
		ch             *deployplan.ChangeDesc
		expectedAction deployplan.ActionType
		expectedReason string
	}{
		{
			// The fix: config sets the field to 0 for the first time (remote lacks it).
			name:           "explicit config zero is an update",
			field:          "gcp_attributes.local_ssd_count",
			ch:             &deployplan.ChangeDesc{Old: nil, New: 0, Remote: nil},
			expectedAction: deployplan.Update,
		},
		{
			// Config never set it, the backend just echoed a zero: not a change.
			name:           "backend-echoed zero is a no-op",
			field:          "gcp_attributes.local_ssd_count",
			ch:             &deployplan.ChangeDesc{Old: nil, New: nil, Remote: 0},
			expectedAction: deployplan.Skip,
			expectedReason: deployplan.ReasonEmpty,
		},
		{
			// Control: nothing set anywhere.
			name:           "all empty is a no-op",
			field:          "gcp_attributes.local_ssd_count",
			ch:             &deployplan.ChangeDesc{Old: nil, New: nil, Remote: nil},
			expectedAction: deployplan.Skip,
			expectedReason: deployplan.ReasonEmpty,
		},
		{
			// gcp_attributes is ignore_remote_changes: managed, so the remote value is not
			// authoritative and the remote_already_set shortcut is disabled. An explicit
			// config zero (New) the prior state lacked (Old) is a real local change, so it
			// updates even though the remote already reports 0 — before the fix it was
			// wrongly skipped as empty.
			name:           "explicit zero on a managed field updates even when remote reports zero",
			field:          "gcp_attributes.local_ssd_count",
			ch:             &deployplan.ChangeDesc{Old: nil, New: 0, Remote: 0},
			expectedAction: deployplan.Update,
		},
		{
			// Mirror of the fix: config removes a field it previously set to 0. That is a
			// genuine local change (Old 0, New nil differ), symmetric with setting it, so it
			// updates rather than being dismissed as empty.
			name:           "clearing an integer zero is an update",
			field:          "gcp_attributes.local_ssd_count",
			ch:             &deployplan.ChangeDesc{Old: 0, New: nil, Remote: 0},
			expectedAction: deployplan.Update,
		},
		{
			// Same treatment for a bool: an explicit false the prior state lacked is a real
			// change on a managed field (use_preemptible_executors), not an empty no-op.
			name:           "explicit bool false is an update",
			field:          "gcp_attributes.use_preemptible_executors",
			ch:             &deployplan.ChangeDesc{Old: nil, New: false, Remote: false},
			expectedAction: deployplan.Update,
		},
		{
			// But a false the backend echoes for a bool the config never set stays a no-op.
			name:           "backend-echoed bool false is a no-op",
			field:          "gcp_attributes.use_preemptible_executors",
			ch:             &deployplan.ChangeDesc{Old: nil, New: nil, Remote: false},
			expectedAction: deployplan.Skip,
			expectedReason: deployplan.ReasonEmpty,
		},
		{
			// Clearing a bool the config previously set to false is symmetric with setting it.
			name:           "clearing a bool false is an update",
			field:          "gcp_attributes.use_preemptible_executors",
			ch:             &deployplan.ChangeDesc{Old: false, New: nil, Remote: false},
			expectedAction: deployplan.Update,
		},
		{
			// And for a float: an explicit 0.0 the prior state lacked is a real change.
			name:           "explicit float zero is an update",
			field:          "azure_attributes.spot_bid_max_price",
			ch:             &deployplan.ChangeDesc{Old: nil, New: 0.0, Remote: 0.0},
			expectedAction: deployplan.Update,
		},
		{
			// Clearing a float the config previously set to 0.0 is symmetric with setting it.
			name:           "clearing a float zero is an update",
			field:          "azure_attributes.spot_bid_max_price",
			ch:             &deployplan.ChangeDesc{Old: 0.0, New: nil, Remote: 0.0},
			expectedAction: deployplan.Update,
		},
		{
			// Unlike an explicit 0/false, an explicit "" in New is left as a no-op: strings are
			// not in isZeroScalar. (In practice DropEmptyStrings strips "" upstream, so New is
			// never "" from real config; this pins the classifier and fails if reflect.String
			// is ever added to isZeroScalar.)
			name:           "explicit empty string is a no-op",
			field:          "gcp_attributes.google_service_account",
			ch:             &deployplan.ChangeDesc{Old: nil, New: "", Remote: ""},
			expectedAction: deployplan.Skip,
			expectedReason: deployplan.ReasonEmpty,
		},
		{
			// A backend-echoed "" (config and state nil) is empty on every side and stays a
			// no-op. isZeroScalar is never called on Remote, so this is generic empty handling.
			name:           "backend-echoed empty string is a no-op",
			field:          "gcp_attributes.google_service_account",
			ch:             &deployplan.ChangeDesc{Old: nil, New: nil, Remote: ""},
			expectedAction: deployplan.Skip,
			expectedReason: deployplan.ReasonEmpty,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			adapter, ok := adapters["clusters"]
			require.True(t, ok)
			changes := deployplan.Changes{tt.field: tt.ch}
			require.NoError(t, addPerFieldActions(t.Context(), adapter, nil, changes, nil, nil, nil))
			assert.Equal(t, tt.expectedAction, tt.ch.Action)
			if tt.expectedReason != "" {
				assert.Equal(t, tt.expectedReason, tt.ch.Reason)
			}
		})
	}
}

// Map drift handling synthesizes child paths to match against rules. structdiff
// always emits map keys in bracket notation, so synthetic child paths must too;
// otherwise rules wouldn't match for identifier-like keys.
func TestShouldSkipBackendDefault_MapDriftUsesBracketKeys(t *testing.T) {
	field, err := structpath.ParsePattern("properties['simple']")
	require.NoError(t, err)
	cfg := &dresources.ResourceLifecycleConfig{
		BackendDefaults: []dresources.BackendDefaultRule{{Field: field}},
	}

	path, err := structpath.ParsePath("properties")
	require.NoError(t, err)

	reason, ok := shouldSkipBackendDefault(cfg, path, &deployplan.ChangeDesc{
		Remote: map[string]string{"simple": "v"},
	})
	assert.True(t, ok)
	assert.Equal(t, deployplan.ReasonBackendDefault, reason)
}

const jobRunKey = "resources.job_runs.my_run"

// The plan skips only a run that reached the required SUCCESS, so a reference
// served from the remote state cache reads a finished run.
func TestLookupReferencePreDeploy_FinishedJobRun(t *testing.T) {
	b := bundleWithSkippedJobRun(t, &dresources.JobRunRemote{
		RunId:       123,
		ResultState: jobs.RunResultStateSuccess,
		State: &jobs.RunState{
			LifeCycleState: jobs.RunLifeCycleStateTerminated,
			ResultState:    jobs.RunResultStateSuccess,
		},
	})

	value, err := b.LookupReferencePreDeploy(t.Context(), structpath.MustParsePath(jobRunKey+".state.result_state"))

	require.NoError(t, err)
	assert.Equal(t, jobs.RunResultStateSuccess, value)
}

func TestLookupReferencePreDeploy_ImportedID(t *testing.T) {
	tests := []struct {
		name      string
		stateOnly bool
	}{
		{
			name:      "matching",
			stateOnly: true,
		},
		{
			name: "differing",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			const resourceKey = "resources.schemas.foo.grants"
			const importedID = "schema/main.foo"
			plan := deployplan.NewPlanDirect()
			plan.Plan[resourceKey] = &deployplan.PlanEntry{
				Action:    deployplan.Update,
				ID:        importedID,
				Import:    true,
				StateOnly: tt.stateOnly,
			}
			deployment := &DeploymentBundle{Plan: plan}

			value, err := deployment.LookupReferencePreDeploy(t.Context(), structpath.MustParsePath(resourceKey+".id"))

			require.NoError(t, err)
			assert.Equal(t, importedID, value)
		})
	}
}

// The plan and validate (checkReference) reject a reference to a missing field with the same
// error.
func TestLookupReferencePreDeploy_UnknownField(t *testing.T) {
	b := bundleWithSkippedJobRun(t, &dresources.JobRunRemote{RunId: 123})
	ref := jobRunKey + ".non_existent"

	_, err := b.LookupReferencePreDeploy(t.Context(), structpath.MustParsePath(ref))

	require.EqualError(t, err, `resource type "job_runs" has no field "non_existent"`)
	assert.Equal(t, err, checkReference(b.Adapters, map[string]bool{jobRunKey: true}, ref))
}

// jobRunResultStateAction classifies the result_state drift of a run in the given
// state. Old == New because a deploy records the outcome it asked for, and only
// the remote says whether the run reached it.
func jobRunResultStateAction(t *testing.T, state *jobs.RunState) *deployplan.ChangeDesc {
	t.Helper()
	adapters, err := dresources.InitAll(nil)
	require.NoError(t, err)

	remote := &dresources.JobRunRemote{RunId: 123, ResultState: state.ResultState, State: state}
	changes := deployplan.Changes{"result_state": &deployplan.ChangeDesc{
		Old:    jobs.RunResultStateSuccess,
		New:    jobs.RunResultStateSuccess,
		Remote: state.ResultState,
	}}

	require.NoError(t, addPerFieldActions(t.Context(), adapters["job_runs"], nil, changes, nil, remote, nil))
	return changes["result_state"]
}

// References are served from the remote state cache only for a run the plan
// skips, so a run that stopped without succeeding has to be re-triggered.
func TestJobRunFinishedWithoutSuccessIsRecreate(t *testing.T) {
	for name, state := range map[string]*jobs.RunState{
		"FAILED": {
			LifeCycleState: jobs.RunLifeCycleStateTerminated,
			ResultState:    jobs.RunResultStateFailed,
		},
		"CANCELED": {
			LifeCycleState: jobs.RunLifeCycleStateTerminated,
			ResultState:    jobs.RunResultStateCanceled,
		},
		"TIMEDOUT": {
			LifeCycleState: jobs.RunLifeCycleStateTerminated,
			ResultState:    jobs.RunResultStateTimedout,
		},
		// A skipped run never ran, so it reports no result_state at all — the same
		// as a run still going. Only the lifecycle state tells the two apart.
		"SKIPPED": {LifeCycleState: jobs.RunLifeCycleStateSkipped},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, deployplan.Recreate, jobRunResultStateAction(t, state).Action)
		})
	}
}

// A run that has not stopped yet may still succeed, so the plan leaves it
// alone rather than recreating it. Skip does not resume an abandoned wait.
func TestJobRunInProgressIsSkip(t *testing.T) {
	for _, lifeCycleState := range []jobs.RunLifeCycleState{
		jobs.RunLifeCycleStatePending,
		jobs.RunLifeCycleStateRunning,
		jobs.RunLifeCycleStateTerminating,
	} {
		t.Run(string(lifeCycleState), func(t *testing.T) {
			change := jobRunResultStateAction(t, &jobs.RunState{LifeCycleState: lifeCycleState})

			assert.Equal(t, deployplan.Skip, change.Action)
			assert.Equal(t, "run in progress", change.Reason)
		})
	}
}

// The run reached the required outcome, so the plan can skip it.
func TestJobRunSucceededOutcomeIsNotDrift(t *testing.T) {
	change := jobRunResultStateAction(t, &jobs.RunState{
		LifeCycleState: jobs.RunLifeCycleStateTerminated,
		ResultState:    jobs.RunResultStateSuccess,
	})

	assert.Equal(t, deployplan.Skip, change.Action)
}

// bundleWithSkippedJobRun sets up a deploy whose plan skips the run, so
// references to it resolve from the remote state cache. The state cache holds
// PrepareState's output, as a real plan does.
func bundleWithSkippedJobRun(t *testing.T, remote *dresources.JobRunRemote) *DeploymentBundle {
	t.Helper()

	adapters, err := dresources.InitAll(nil)
	require.NoError(t, err)

	plan := deployplan.NewPlanDirect()
	plan.Plan[jobRunKey] = &deployplan.PlanEntry{
		Action:   deployplan.Skip,
		NewState: &structvar.StructVarJSON{},
	}

	b := &DeploymentBundle{Adapters: adapters, Plan: plan}
	state := (&dresources.ResourceJobRun{}).PrepareState(&resources.JobRun{})
	b.StateCache.Store(jobRunKey, structvar.NewStructVar(state, nil))
	b.RemoteStateCache.Store(jobRunKey, remote)
	return b
}

func TestFindRemoteAdditionGate(t *testing.T) {
	// Rules mirror clusters/jobs ignore_remote_additions in clusters.yml and jobs.yml, but the
	// test is deliberately self-contained so edits to those files don't break it. The real wiring
	// is covered by acceptance/bundle/resources/cluster_policies/*.
	jobCluster, err := structpath.ParsePattern("job_clusters[*].new_cluster")
	require.NoError(t, err)
	cfg := &dresources.ResourceLifecycleConfig{
		IgnoreRemoteAdditions: []dresources.RemoteAdditionRule{
			{Field: jobCluster, WhenSet: structpath.MustParsePath("policy_id")},
		},
	}

	withPolicy := &jobs.JobSettings{JobClusters: []jobs.JobCluster{{
		JobClusterKey: "small",
		NewCluster:    &compute.ClusterSpec{PolicyId: "p1"},
	}}}
	withoutPolicy := &jobs.JobSettings{JobClusters: []jobs.JobCluster{{
		JobClusterKey: "small",
		NewCluster:    &compute.ClusterSpec{},
	}}}
	// when_set resolves against the concrete object the rule matched, so two clusters in one
	// job are gated independently.
	mixed := &jobs.JobSettings{JobClusters: []jobs.JobCluster{
		{JobClusterKey: "gated", NewCluster: &compute.ClusterSpec{PolicyId: "p1"}},
		{JobClusterKey: "plain", NewCluster: &compute.ClusterSpec{}},
	}}

	const tagPath = "job_clusters[job_cluster_key='small'].new_cluster.custom_tags['CostCenter']"

	tests := []struct {
		name     string
		path     string
		state    *jobs.JobSettings
		change   deployplan.ChangeDesc
		expected bool
	}{
		{
			name:     "policy attached, backend added a tag",
			path:     tagPath,
			state:    withPolicy,
			change:   deployplan.ChangeDesc{Remote: "dev-1234"},
			expected: true,
		},
		{
			name:     "policy attached, whole map added by backend",
			path:     "job_clusters[job_cluster_key='small'].new_cluster.custom_tags",
			state:    withPolicy,
			change:   deployplan.ChangeDesc{Remote: map[string]string{"CostCenter": "dev-1234"}},
			expected: true,
		},
		{
			name:     "no policy attached: an addition is still drift",
			path:     tagPath,
			state:    withoutPolicy,
			change:   deployplan.ChangeDesc{Remote: "dev-1234"},
			expected: false,
		},
		{
			name:     "config disagrees with remote: still an update",
			path:     tagPath,
			state:    withPolicy,
			change:   deployplan.ChangeDesc{New: "mine", Remote: "dev-1234"},
			expected: false,
		},
		{
			name:     "user removed the field from config: still an update",
			path:     tagPath,
			state:    withPolicy,
			change:   deployplan.ChangeDesc{Old: "mine", Remote: "dev-1234"},
			expected: false,
		},
		{
			name:     "remote has nothing: not an addition",
			path:     tagPath,
			state:    withPolicy,
			change:   deployplan.ChangeDesc{},
			expected: false,
		},
		{
			name:     "outside the gated object: not covered",
			path:     "tags['CostCenter']",
			state:    withPolicy,
			change:   deployplan.ChangeDesc{Remote: "dev-1234"},
			expected: false,
		},
		{
			name:     "sibling cluster with a policy does not gate one without",
			path:     "job_clusters[job_cluster_key='plain'].new_cluster.custom_tags['CostCenter']",
			state:    mixed,
			change:   deployplan.ChangeDesc{Remote: "dev-1234"},
			expected: false,
		},
		{
			name:     "the cluster with the policy is gated on its own policy_id",
			path:     "job_clusters[job_cluster_key='gated'].new_cluster.custom_tags['CostCenter']",
			state:    mixed,
			change:   deployplan.ChangeDesc{Remote: "dev-1234"},
			expected: true,
		},
		{
			// The remote grew a whole cluster the config does not declare: there is no
			// policy_id to gate on, so this is real drift rather than a policy addition.
			name:     "gated object absent from config: still drift",
			path:     "job_clusters[job_cluster_key='other'].new_cluster.custom_tags['CostCenter']",
			state:    withPolicy,
			change:   deployplan.ChangeDesc{Remote: "dev-1234"},
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path, err := structpath.ParsePath(tt.path)
			require.NoError(t, err)

			change := tt.change
			_, _, _, ok := findRemoteAdditionGate(cfg, path, &change, tt.state)
			assert.Equal(t, tt.expected, ok)
		})
	}
}

// Types for TestPrepareChangesWholeBlockOverlap: two levels of nesting under an
// optional pointer.
type threeWayInner struct {
	B string `json:"b,omitempty"`
	C string `json:"c,omitempty"`
}

type threeWayMid struct {
	A *threeWayInner `json:"a,omitempty"`
}

type threeWayOuter struct {
	Field *threeWayMid `json:"field,omitempty"`
}

// TestPrepareChangesWholeBlockOverlap documents the "whole block" bug at the
// three-way merge: local (saved-state vs config) and remote (remote vs config)
// diffs cut the tree at different levels when the remote has a nil intermediate,
// so prepareChanges keys them under different paths and emits a coarse parent
// entry alongside the fine child entry instead of merging into leaves.
//
// old:    field.a = {b: "old"}
// new:    field.a = {b: "old", c: "newc"}   (c added locally)
// remote: field.a = nil
//
// The local diff descends to the leaf (field.a.c); the remote diff stops at the
// nil (field.a), so the two never merge. This test asserts the current (buggy)
// key set; leaf-level decomposition must instead yield {field.a.b, field.a.c}.
func TestPrepareChangesWholeBlockOverlap(t *testing.T) {
	old := threeWayOuter{Field: &threeWayMid{A: &threeWayInner{B: "old"}}}
	newState := threeWayOuter{Field: &threeWayMid{A: &threeWayInner{B: "old", C: "newc"}}}
	remote := threeWayOuter{Field: &threeWayMid{A: nil}}

	localDiff, err := structdiff.GetStructDiff(old, newState, nil)
	require.NoError(t, err)
	remoteDiff, err := structdiff.GetStructDiff(remote, newState, nil)
	require.NoError(t, err)

	changes, err := prepareChanges(t.Context(), nil, localDiff, remoteDiff, old, remote)
	require.NoError(t, err)

	keys := make([]string, 0, len(changes))
	for k := range changes {
		keys = append(keys, k)
	}
	slices.Sort(keys)

	// Unexpected: a coarse "field.a" entry overlaps the fine "field.a.c" entry.
	// Probably should be: []string{"field.a.b", "field.a.c"}.
	assert.Equal(t, []string{"field.a", "field.a.c"}, keys)

	// The coarse parent entry carries the whole sub-block rather than a leaf value.
	assert.Equal(t, threeWayInner{B: "old", C: "newc"}, changes["field.a"].New)
}

// TestLadderBackendDefaultBeforeRemoteAddition guards the ladder order in addPerFieldActions.
// The clusters resource has BOTH a root-level ignore_remote_additions rule (when_set: policy_id)
// and backend_defaults (enable_elastic_disk). On a policy-gated cluster a config-absent backend
// default matches both; it must keep reason backend_default, not remote_addition, so that
// config-remote-sync excludes it (it captures remote_addition but filters known defaults).
// Reordering the two classifiers reintroduces #6631.
func TestLadderBackendDefaultBeforeRemoteAddition(t *testing.T) {
	adapter, err := dresources.NewAdapter(dresources.SupportedResources["clusters"], "clusters", nil)
	require.NoError(t, err)

	newState := &dresources.ClusterState{PolicyId: "p1"}
	changes := deployplan.Changes{
		// config-absent (Old==New==nil), present in remote: matches both rules.
		"enable_elastic_disk": &deployplan.ChangeDesc{Remote: true},
	}
	require.NoError(t, addPerFieldActions(t.Context(), adapter, nil, changes, newState, nil, nil))
	assert.Equal(t, deployplan.Skip, changes["enable_elastic_disk"].Action)
	assert.Equal(t, deployplan.ReasonBackendDefault, changes["enable_elastic_disk"].Reason)
}

// TestInternalIDChangesAreSkipped: volume_id and schema_id are recorded in state but never set by
// config, so neither the always-different local value nor a state recorded before them plans an update.
func TestInternalIDChangesAreSkipped(t *testing.T) {
	adapters, err := dresources.InitAll(nil)
	require.NoError(t, err)

	for _, tt := range []struct{ resource, field string }{
		{"volumes", "volume_id"},
		{"schemas", "schema_id"},
	} {
		for name, ch := range map[string]*deployplan.ChangeDesc{
			"recorded":     {Old: "uuid-1", New: nil, Remote: "uuid-1"},
			"not recorded": {Old: nil, New: nil, Remote: "uuid-1"},
		} {
			t.Run(tt.resource+" "+name, func(t *testing.T) {
				changes := deployplan.Changes{tt.field: ch}
				require.NoError(t, addPerFieldActions(t.Context(), adapters[tt.resource], nil, changes, nil, nil, nil))
				assert.Equal(t, deployplan.Skip, changes[tt.field].Action)
			})
		}
	}
}

// TestRecordMissingInternalIDs pins which plan entries a migration takes the internal ID from:
// only a state-only update that keeps the ID. One that changes it only re-keys the state, and its
// remote state predates the parent's rename, so it is left to the deploy.
func TestRecordMissingInternalIDs(t *testing.T) {
	const key = "resources.volumes.v"
	const saved = `{"catalog_name":"main","schema_name":"s","name":"v","volume_type":"MANAGED"}`
	const recorded = `{"catalog_name":"main","schema_name":"s","name":"v","volume_type":"MANAGED","volume_id":"remote-volume-id"}`
	remote := &catalog.VolumeInfo{CatalogName: "main", SchemaName: "s", Name: "v", VolumeType: catalog.VolumeTypeManaged, VolumeId: "remote-volume-id"}

	tests := []struct {
		name  string
		entry deployplan.PlanEntry
		want  string
	}{
		{
			name:  "state-only update records the internal ID",
			entry: deployplan.PlanEntry{Action: deployplan.Update, StateOnly: true, RemoteState: remote},
			want:  recorded,
		},
		{
			name:  "state-only update that changes the ID is left to the deploy",
			entry: deployplan.PlanEntry{Action: deployplan.Update, StateOnly: true, ChangesID: true, RemoteState: remote},
			want:  saved,
		},
		{
			name:  "update that calls the backend is left to the deploy",
			entry: deployplan.PlanEntry{Action: deployplan.Update, RemoteState: remote},
			want:  saved,
		},
		{
			// The plan makes this for a resource without DoDelete.
			name:  "state-only delete",
			entry: deployplan.PlanEntry{Action: deployplan.Delete, StateOnly: true, RemoteState: remote},
			want:  saved,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data := &dstate.Database{State: map[string]dstate.ResourceEntry{
				key: {ID: "main.s.v", State: []byte(saved)},
			}}
			plan := &deployplan.Plan{Plan: map[string]*deployplan.PlanEntry{key: &tt.entry}}

			require.NoError(t, RecordMissingInternalIDs(plan, data))
			assert.JSONEq(t, tt.want, string(data.State[key].State))
		})
	}
}

func TestRecordMissingInternalIDsSkipsEntriesMissingFromState(t *testing.T) {
	data := &dstate.Database{State: map[string]dstate.ResourceEntry{}}
	plan := &deployplan.Plan{Plan: map[string]*deployplan.PlanEntry{
		"resources.volumes.v": {
			Action:      deployplan.Update,
			StateOnly:   true,
			RemoteState: &catalog.VolumeInfo{VolumeId: "remote-volume-id"},
		},
	}}

	require.NoError(t, RecordMissingInternalIDs(plan, data))
	assert.Empty(t, data.State)
}

func TestAddParentMoves(t *testing.T) {
	const (
		schemaKey = "resources.schemas.schema1"
		volumeKey = "resources.volumes.volume1"
	)
	schema1Dep := deployplan.DependsOnEntry{Node: schemaKey, Label: "${resources.schemas.schema1.name}"}
	schema2Dep := deployplan.DependsOnEntry{Node: "resources.schemas.schema2", Label: "${resources.schemas.schema2.name}"}

	tests := []struct {
		name           string
		schemaRenamed  bool
		volumeName     string
		nameRefsSchema bool
		volumeChanges  deployplan.Changes
		wantID         string
		wantDependsOn  []deployplan.DependsOnEntry
	}{
		{
			name:          "moved to another schema",
			schemaRenamed: true,
			volumeChanges: deployplan.Changes{"schema_name": {Action: deployplan.Recreate, Old: "s1", New: "s2"}},
			wantID:        "main.s1-renamed.vol",
			wantDependsOn: []deployplan.DependsOnEntry{schema2Dep, schema1Dep},
		},
		{
			name:          "recreated in the renamed schema",
			schemaRenamed: true,
			volumeChanges: deployplan.Changes{
				"schema_name": {Action: deployplan.Update, ChangesID: true, Reason: deployplan.ReasonParentRenamed, Old: "s1", New: "s1-renamed"},
				"volume_type": {Action: deployplan.Recreate, Old: "MANAGED", New: "EXTERNAL"},
			},
			wantID:        "main.s1-renamed.vol",
			wantDependsOn: []deployplan.DependsOnEntry{schema2Dep, schema1Dep},
		},
		{
			// The volume's own name has the schema's old value too; only schema_name followed the schema.
			name:          "volume named like the renamed schema",
			schemaRenamed: true,
			volumeName:    "s1",
			volumeChanges: deployplan.Changes{
				"schema_name": {Action: deployplan.Recreate, Old: "s1", New: "s2"},
				"name":        {Action: deployplan.Update, ChangesID: true, Old: "s1", New: "vol2"},
			},
			wantID:        "main.s1-renamed.s1",
			wantDependsOn: []deployplan.DependsOnEntry{schema2Dep, schema1Dep},
		},
		{
			// The volume's own name references the schema too; it is its own name and does not follow.
			name:           "volume named after the renamed schema by reference",
			schemaRenamed:  true,
			volumeName:     "s1",
			nameRefsSchema: true,
			volumeChanges: deployplan.Changes{
				"schema_name": {Action: deployplan.Update, ChangesID: true, Reason: deployplan.ReasonParentRenamed, Old: "s1", New: "s1-renamed"},
				"name":        {Action: deployplan.Update, ChangesID: true, Old: "s1", New: "s1-renamed"},
				"volume_type": {Action: deployplan.Recreate, Old: "MANAGED", New: "EXTERNAL"},
			},
			wantID:        "main.s1-renamed.s1",
			wantDependsOn: []deployplan.DependsOnEntry{schema2Dep, schema1Dep},
		},
		{
			name:          "schema not renamed",
			schemaRenamed: false,
			volumeChanges: deployplan.Changes{"schema_name": {Action: deployplan.Recreate, Old: "s1", New: "s2"}},
			wantID:        "",
			wantDependsOn: []deployplan.DependsOnEntry{schema2Dep},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			adapters, err := dresources.InitAll(nil)
			require.NoError(t, err)

			schemaEntry := &deployplan.PlanEntry{Action: deployplan.Skip}
			if tt.schemaRenamed {
				schemaEntry = &deployplan.PlanEntry{
					Action:    deployplan.Update,
					ChangesID: true,
					Changes:   deployplan.Changes{"name": {Action: deployplan.Update, ChangesID: true, Old: "s1", New: "s1-renamed"}},
				}
			}
			plan := deployplan.NewPlanDirect()
			plan.Plan[schemaKey] = schemaEntry
			plan.Plan[volumeKey] = &deployplan.PlanEntry{
				Action:    deployplan.Recreate,
				DependsOn: []deployplan.DependsOnEntry{schema2Dep},
				Changes:   tt.volumeChanges,
			}

			volumeName := tt.volumeName
			if volumeName == "" {
				volumeName = "vol"
			}
			b := &DeploymentBundle{Adapters: adapters, Plan: plan}
			refTypes := map[string]string{"schema_name": "schemas"}
			if tt.nameRefsSchema {
				refTypes["name"] = "schemas"
			}
			b.refTypes.Store(volumeKey, refTypes)
			b.StateDB.OpenWithData("state.json", dstate.Database{State: map[string]dstate.ResourceEntry{
				volumeKey: {
					ID:        "main.s1." + volumeName,
					State:     []byte(`{"catalog_name": "main", "schema_name": "s1", "name": "` + volumeName + `", "volume_type": "MANAGED"}`),
					DependsOn: []deployplan.DependsOnEntry{schema1Dep},
				},
			}})

			require.NoError(t, b.addParentMoves(plan))
			assert.Equal(t, tt.wantID, plan.Plan[volumeKey].ID)
			assert.Equal(t, tt.wantDependsOn, plan.Plan[volumeKey].DependsOn)
		})
	}
}

func TestServicePrincipalPermissionsDependencies(t *testing.T) {
	root, err := yamlloader.LoadYAML("test", bytes.NewBufferString(`
resources:
  service_principals:
    sp1:
      display_name: sp1
      permissions:
        - level: CAN_USE
          user_name: user@example.test
    sp2:
      display_name: ${resources.service_principals.sp1.application_id}
      permissions:
        - level: CAN_USE
          service_principal_name: ${resources.service_principals.sp1.application_id}
    sp3:
      display_name: sp3
  jobs:
    job1:
      name: job1
      run_as:
        service_principal_name: ${resources.service_principals.sp1.application_id}
    job2:
      name: job2
      tags:
        principal: ${resources.service_principals.sp3.application_id}
    # A job keyed "permissions" is a resource, not a permissions subnode.
    permissions:
      name: job-keyed-permissions
      run_as:
        service_principal_name: ${resources.service_principals.sp1.application_id}
  alerts:
    # Alerts' deprecated run_as_user_name also names the principal.
    alert1:
      display_name: alert1
      run_as_user_name: ${resources.service_principals.sp1.application_id}
`))
	require.NoError(t, err)
	var cfg config.Root
	require.NoError(t, cfg.Mutate(func(dyn.Value) (dyn.Value, error) { return root, nil }))
	adapters, err := dresources.InitAll(nil)
	require.NoError(t, err)
	b := &DeploymentBundle{Adapters: adapters}
	plan, err := b.makePlan(t.Context(), &cfg, &dstate.Database{}, false)
	require.NoError(t, err)
	grant := deployplan.DependsOnEntry{Node: "resources.service_principals.sp1.permissions", Label: servicePrincipalPermissionsDependencyLabel}
	assert.Contains(t, plan.Plan["resources.jobs.job1"].DependsOn, grant)
	assert.Contains(t, plan.Plan["resources.jobs.permissions"].DependsOn, grant)
	assert.Contains(t, plan.Plan["resources.alerts.alert1"].DependsOn, grant)
	assert.NotContains(t, plan.Plan["resources.service_principals.sp2"].DependsOn, grant)
	assert.NotContains(t, plan.Plan["resources.service_principals.sp2.permissions"].DependsOn, grant)
	assert.NotContains(t, plan.Plan["resources.jobs.job2"].DependsOn, deployplan.DependsOnEntry{Node: "resources.service_principals.sp3.permissions", Label: servicePrincipalPermissionsDependencyLabel})
	graph, err := makeGraph(plan)
	require.NoError(t, err)
	require.NoError(t, graph.DetectCycle())
	for _, entry := range plan.Plan {
		entry.Action = deployplan.Create
	}
	require.NoError(t, plan.FilterToSelected(t.Context(), []string{"jobs.job1"}))
	assert.Contains(t, plan.Plan, "resources.service_principals.sp1")
	assert.Contains(t, plan.Plan, "resources.service_principals.sp1.permissions")
	assert.NotContains(t, plan.Plan, "resources.service_principals.sp2")
}

func TestServicePrincipalPermissionsDependenciesNoCycle(t *testing.T) {
	// The principal's permissions grant the app's client id, and the app's config
	// references the principal's application ID. The edge from a resource to the
	// permissions node orders a resource that runs as the principal; it does not
	// apply to the app's reference, so the two references do not make a cycle.
	root, err := yamlloader.LoadYAML("test", bytes.NewBufferString(`
resources:
  service_principals:
    sp1:
      display_name: sp1
      permissions:
        - level: CAN_USE
          service_principal_name: ${resources.apps.app1.service_principal_client_id}
  apps:
    app1:
      name: app1
      config:
        env:
          - name: SP
            value: ${resources.service_principals.sp1.application_id}
`))
	require.NoError(t, err)
	var cfg config.Root
	require.NoError(t, cfg.Mutate(func(dyn.Value) (dyn.Value, error) { return root, nil }))
	adapters, err := dresources.InitAll(nil)
	require.NoError(t, err)
	b := &DeploymentBundle{Adapters: adapters}
	plan, err := b.makePlan(t.Context(), &cfg, &dstate.Database{}, false)
	require.NoError(t, err)
	assert.NotContains(t, plan.Plan["resources.apps.app1"].DependsOn, deployplan.DependsOnEntry{Node: "resources.service_principals.sp1.permissions", Label: servicePrincipalPermissionsDependencyLabel})
	graph, err := makeGraph(plan)
	require.NoError(t, err)
	require.NoError(t, graph.DetectCycle())
}

func TestStampDeploymentIdForFirstVersion(t *testing.T) {
	tests := []struct {
		name     string
		saved    string
		expected string
	}{
		{
			name:     "fills a missing id",
			expected: "created",
		},
		{
			name:     "replaces a fallback id from saved state",
			saved:    "recorded",
			expected: "created",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			const key = "resources.jobs.foo"
			plan := deployplan.NewPlanDirect()
			plan.Plan[key] = &deployplan.PlanEntry{
				Action:   deployplan.Update,
				NewState: &structvar.StructVarJSON{Value: []byte(`{"name":"foo"}`)},
			}
			b := &DeploymentBundle{Plan: plan}
			job := &jobs.JobSettings{Name: "foo", Deployment: &jobs.JobDeployment{Kind: jobs.JobDeploymentKindBundle, DeploymentId: tc.saved}}
			b.StateCache.Store(key, structvar.NewStructVar(job, nil))

			require.NoError(t, b.StampDeploymentIdForFirstVersion("created"))

			assert.Equal(t, tc.expected, job.Deployment.DeploymentId)
			assert.Contains(t, string(plan.Plan[key].NewState.Value), `"deployment_id":"`+tc.expected+`"`)
		})
	}
}

func TestMakePlanRejectsPathSyntaxInResourceKey(t *testing.T) {
	for _, key := range []string{"a.b", "a[0]"} {
		t.Run(key, func(t *testing.T) {
			configRoot, diags := config.LoadFromBytes("databricks.yml", []byte(`
resources:
  jobs:
    "`+key+`":
      name: job
`))
			require.Empty(t, diags)

			adapters, err := dresources.InitAll(nil)
			require.NoError(t, err)

			// Validation rejects these keys first; without it, makePlan must
			// return an error rather than dereference a nil config.
			b := &DeploymentBundle{Adapters: adapters}
			_, err = b.makePlan(t.Context(), configRoot, &dstate.Database{}, false)
			assert.ErrorContains(t, err, "cannot plan resources.jobs."+key+": resource configuration not found")
		})
	}
}

func TestOtherInternalID(t *testing.T) {
	adapters, err := dresources.InitAll(nil)
	require.NoError(t, err)
	adapter := adapters["schemas"]

	for name, tt := range map[string]struct {
		saved, remote, want string
	}{
		"same": {
			saved:  "uuid-1",
			remote: "uuid-1",
		},
		"different": {
			saved:  "uuid-1",
			remote: "uuid-2",
			want:   "uuid-2",
		},
		"not recorded": {
			remote: "uuid-2",
		},
		"not in remote": {
			saved: "uuid-1",
		},
		"neither has internal": {},
	} {
		t.Run(name, func(t *testing.T) {
			saved := &dresources.SchemaState{SchemaId: tt.saved}
			remote := &catalog.SchemaInfo{SchemaId: tt.remote}
			got, err := otherInternalID(adapter, saved, remote)
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}

	got, err := otherInternalID(adapter, &dresources.SchemaState{SchemaId: "uuid-1"}, nil)
	require.NoError(t, err)
	assert.Empty(t, got)
}

func TestOtherObjectAtRecordedID(t *testing.T) {
	const key = "resources.schemas.schema1"
	adapters, err := dresources.InitAll(nil)
	require.NoError(t, err)
	remote := &catalog.SchemaInfo{FullName: "main.s1", SchemaId: "uuid-1"}

	for name, tc := range map[string]struct {
		state []byte
		other bool
	}{
		// The deployment metadata service can hold an entry with only an ID.
		"id-only entry": {},
		"same internal id": {
			state: []byte(`{"catalog_name": "main", "name": "s1", "schema_id": "uuid-1"}`),
		},
		"internal id unset": {
			state: []byte(`{"catalog_name": "main", "name": "s1"}`),
		},
		"another internal id": {
			state: []byte(`{"catalog_name": "main", "name": "s1", "schema_id": "uuid-0"}`),
			other: true,
		},
	} {
		t.Run(name, func(t *testing.T) {
			b := &DeploymentBundle{Adapters: adapters}
			b.StateDB.OpenWithData("state.json", dstate.Database{State: map[string]dstate.ResourceEntry{
				key: {ID: "main.s1", State: tc.state},
			}})
			message, err := b.otherObjectAtRecordedID(key, adapters["schemas"], "main.s1", remote)
			require.NoError(t, err)
			if tc.other {
				assert.Contains(t, message, `its schema_id is "uuid-1", not "uuid-0" as recorded`)
			} else {
				assert.Empty(t, message)
			}
		})
	}
}

func TestShouldSkipNormalized(t *testing.T) {
	slashPat, err := structpath.ParsePattern("storage_root")
	require.NoError(t, err)
	casePat, err := structpath.ParsePattern("channel")
	require.NoError(t, err)
	bothPat, err := structpath.ParsePattern("weird")
	require.NoError(t, err)

	cfg := &dresources.ResourceLifecycleConfig{
		NormalizeSlash: []dresources.FieldRule{{Field: slashPat, Reason: "slash"}, {Field: bothPat, Reason: "slash"}},
		NormalizeCase:  []dresources.FieldRule{{Field: casePat, Reason: "case"}, {Field: bothPat, Reason: "case"}},
	}

	tests := []struct {
		name       string
		path       string
		newVal     any
		remoteVal  any
		wantReason string
		wantSkip   bool
	}{
		{
			name:       "slash rule, slash-only diff",
			path:       "storage_root",
			newVal:     "s3://b/x/",
			remoteVal:  "s3://b/x",
			wantReason: "slash",
			wantSkip:   true,
		},
		{
			name:       "slash rule stays case-sensitive",
			path:       "storage_root",
			newVal:     "s3://b/X",
			remoteVal:  "s3://b/x",
			wantReason: "",
			wantSkip:   false,
		},
		{
			name:       "case rule, case-only diff",
			path:       "channel",
			newVal:     "current",
			remoteVal:  "CURRENT",
			wantReason: "case",
			wantSkip:   true,
		},
		{
			name:       "case rule, genuine diff",
			path:       "channel",
			newVal:     "current",
			remoteVal:  "preview",
			wantReason: "",
			wantSkip:   false,
		},
		{
			name:       "both rules, slash-only diff",
			path:       "weird",
			newVal:     "Foo/",
			remoteVal:  "Foo",
			wantReason: "slash",
			wantSkip:   true,
		},
		{
			name:       "both rules, case-only diff",
			path:       "weird",
			newVal:     "PRO",
			remoteVal:  "pro",
			wantReason: "case",
			wantSkip:   true,
		},
		{
			name:       "both rules, slash and case diff",
			path:       "weird",
			newVal:     "Foo/",
			remoteVal:  "foo",
			wantReason: "case",
			wantSkip:   true,
		},
		{
			name:       "both rules, genuine diff",
			path:       "weird",
			newVal:     "foo",
			remoteVal:  "bar",
			wantReason: "",
			wantSkip:   false,
		},
		{
			name:       "non-string change",
			path:       "channel",
			newVal:     1,
			remoteVal:  2,
			wantReason: "",
			wantSkip:   false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path, err := structpath.ParsePath(tt.path)
			require.NoError(t, err)
			reason, ok := shouldSkipNormalized(cfg, path, &deployplan.ChangeDesc{New: tt.newVal, Remote: tt.remoteVal})
			assert.Equal(t, tt.wantSkip, ok)
			assert.Equal(t, tt.wantReason, reason)
		})
	}
}

func TestDropsStarted(t *testing.T) {
	started, stopped := true, false
	for _, tt := range []struct {
		name string
		path string
		ch   deployplan.ChangeDesc
		want bool
	}{
		{"started omitted", "lifecycle.started", deployplan.ChangeDesc{Old: false}, true},
		{"started set to false", "lifecycle.started", deployplan.ChangeDesc{Old: true, New: false}, false},
		{"started newly set", "lifecycle.started", deployplan.ChangeDesc{New: true}, false},
		{"lifecycle omitted", "lifecycle", deployplan.ChangeDesc{Old: dresources.StateLifecycle{Started: &stopped}}, true},
		{"lifecycle emptied", "lifecycle", deployplan.ChangeDesc{Old: &dresources.StateLifecycle{Started: &started}, New: &dresources.StateLifecycle{}}, true},
		{"lifecycle set to stopped", "lifecycle", deployplan.ChangeDesc{Old: dresources.StateLifecycle{Started: &started}, New: dresources.StateLifecycle{Started: &stopped}}, false},
		{"another lifecycle type", "lifecycle", deployplan.ChangeDesc{Old: &dresources.JobRunLifecycleState{}}, false},
		{"another field", "description", deployplan.ChangeDesc{Old: "x"}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, dropsStarted(tt.path, &tt.ch))
		})
	}
}

// TestRecreateWholeBlockAdded pins when a block-level change matches a recreate rule on a
// field inside the block: adding the block recreates only if it sets that field.
//
//nolint:staticcheck // SA1019: the immutable fields are on the deprecated AutoCaptureConfigInput
func TestRecreateWholeBlockAdded(t *testing.T) {
	adapters, err := dresources.InitAll(nil)
	require.NoError(t, err)

	servedEntities := []serving.ServedEntityInput{{EntityName: "system.ai.m", EntityVersion: "1"}}
	withCapture := &serving.EndpointCoreConfigInput{
		ServedEntities:    servedEntities,
		AutoCaptureConfig: &serving.AutoCaptureConfigInput{CatalogName: "main"},
	}
	withoutCapture := &serving.EndpointCoreConfigInput{ServedEntities: servedEntities}

	tests := []struct {
		name           string
		resource       string
		field          string
		ch             *deployplan.ChangeDesc
		expectedAction deployplan.ActionType
		stateOnly      bool
	}{
		{
			name:           "adding a block without the immutable field updates",
			resource:       "model_serving_endpoints",
			field:          "config",
			ch:             &deployplan.ChangeDesc{New: *withoutCapture},
			expectedAction: deployplan.Update,
		},
		{
			name:           "adding a block as a typed nil old value updates",
			resource:       "model_serving_endpoints",
			field:          "config",
			ch:             &deployplan.ChangeDesc{Old: (*serving.EndpointCoreConfigInput)(nil), New: withoutCapture},
			expectedAction: deployplan.Update,
		},
		{
			name:           "adding a block with an empty remote one updates",
			resource:       "model_serving_endpoints",
			field:          "config",
			ch:             &deployplan.ChangeDesc{New: withoutCapture, Remote: &serving.EndpointCoreConfigInput{AutoCaptureConfig: &serving.AutoCaptureConfigInput{}}},
			expectedAction: deployplan.Update,
		},
		{
			name:           "adding a block that sets the immutable field recreates",
			resource:       "model_serving_endpoints",
			field:          "config",
			ch:             &deployplan.ChangeDesc{New: withCapture},
			expectedAction: deployplan.Recreate,
		},
		{
			// Like recreateOrBackendDefault for a saved block: a value only the remote has is left in place.
			name:           "adding a block without the immutable field the remote has updates",
			resource:       "model_serving_endpoints",
			field:          "config",
			ch:             &deployplan.ChangeDesc{New: withoutCapture, Remote: withCapture},
			expectedAction: deployplan.Update,
		},
		{
			name:           "adding a block whose immutable field matches the remote updates",
			resource:       "model_serving_endpoints",
			field:          "config",
			ch:             &deployplan.ChangeDesc{New: withCapture, Remote: &serving.EndpointCoreConfigInput{AutoCaptureConfig: &serving.AutoCaptureConfigInput{CatalogName: "main"}}},
			expectedAction: deployplan.Update,
		},
		{
			name:           "adding a block whose immutable field differs from the remote recreates",
			resource:       "model_serving_endpoints",
			field:          "config",
			ch:             &deployplan.ChangeDesc{New: withCapture, Remote: &serving.EndpointCoreConfigInput{AutoCaptureConfig: &serving.AutoCaptureConfigInput{CatalogName: "other"}}},
			expectedAction: deployplan.Recreate,
		},
		{
			name:           "adding a pipeline block whose immutable field matches the remote updates",
			resource:       "pipelines",
			field:          "ingestion_definition",
			ch:             &deployplan.ChangeDesc{New: pipelines.IngestionPipelineDefinition{ConnectionName: "c"}, Remote: &pipelines.IngestionPipelineDefinition{ConnectionName: "c"}},
			expectedAction: deployplan.Update,
		},
		{
			name:           "removing a block recreates",
			resource:       "model_serving_endpoints",
			field:          "config",
			ch:             &deployplan.ChangeDesc{Old: withoutCapture, Remote: withoutCapture},
			expectedAction: deployplan.Recreate,
		},
		{
			// A saved empty block that was never applied: the remote has none, so this is a state-only update.
			name:           "removing an empty block only the state has updates the state only",
			resource:       "model_serving_endpoints",
			field:          "config",
			ch:             &deployplan.ChangeDesc{Old: serving.EndpointCoreConfigInput{}},
			expectedAction: deployplan.Update,
			stateOnly:      true,
		},
		{
			// Filling a saved empty block is a change at a leaf, not at the block.
			name:           "filling a saved empty block with a mutable field updates",
			resource:       "model_serving_endpoints",
			field:          "config.served_entities",
			ch:             &deployplan.ChangeDesc{New: servedEntities},
			expectedAction: deployplan.Update,
		},
		{
			name:           "filling a saved empty block with the immutable field recreates",
			resource:       "model_serving_endpoints",
			field:          "config.auto_capture_config.catalog_name",
			ch:             &deployplan.ChangeDesc{New: "main"},
			expectedAction: deployplan.Recreate,
		},
		{
			name:           "adding a nested block without the immutable field updates",
			resource:       "model_serving_endpoints",
			field:          "config.auto_capture_config",
			ch:             &deployplan.ChangeDesc{New: serving.AutoCaptureConfigInput{Enabled: true, ForceSendFields: []string{"Enabled"}}},
			expectedAction: deployplan.Update,
		},
		{
			name:           "adding a pipeline block without its immutable fields updates",
			resource:       "pipelines",
			field:          "ingestion_definition",
			ch:             &deployplan.ChangeDesc{New: pipelines.IngestionPipelineDefinition{SourceType: pipelines.IngestionSourceTypeMysql}},
			expectedAction: deployplan.Update,
		},
		{
			name:     "adding a pipeline block with an explicit false immutable field recreates",
			resource: "pipelines",
			field:    "ingestion_definition",
			ch: &deployplan.ChangeDesc{New: pipelines.IngestionPipelineDefinition{
				IngestFromUcForeignCatalog: false,
				ForceSendFields:            []string{"IngestFromUcForeignCatalog"},
			}},
			expectedAction: deployplan.Recreate,
		},
		{
			name:           "adding a monitor's profiling block without assets_dir updates",
			resource:       "data_quality_monitors",
			field:          "data_profiling_config",
			ch:             &deployplan.ChangeDesc{New: dataquality.DataProfilingConfig{BaselineTableName: "main.default.baseline"}},
			expectedAction: deployplan.Update,
		},
		{
			name:           "adding a monitor's profiling block with assets_dir recreates",
			resource:       "data_quality_monitors",
			field:          "data_profiling_config",
			ch:             &deployplan.ChangeDesc{New: dataquality.DataProfilingConfig{AssetsDir: "/Workspace/x"}},
			expectedAction: deployplan.Recreate,
		},
		{
			name:           "adding a whole pipeline block with the immutable field recreates",
			resource:       "pipelines",
			field:          "ingestion_definition",
			ch:             &deployplan.ChangeDesc{New: pipelines.IngestionPipelineDefinition{ConnectionName: "c"}},
			expectedAction: deployplan.Recreate,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			adapter, ok := adapters[tt.resource]
			require.True(t, ok)
			require.NoError(t, addPerFieldActions(t.Context(), adapter, nil, deployplan.Changes{tt.field: tt.ch}, nil, nil, nil))
			assert.Equal(t, tt.expectedAction, tt.ch.Action)
			assert.Equal(t, tt.stateOnly, tt.ch.StateOnly)
		})
	}
}
