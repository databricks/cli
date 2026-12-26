package generate

import (
	"testing"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/dynvar"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/databricks/databricks-sdk-go/service/compute"
	"github.com/databricks/databricks-sdk-go/service/database"
	"github.com/databricks/databricks-sdk-go/service/ml"
	"github.com/databricks/databricks-sdk-go/service/serving"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConvertResourceToValueDropsEmptyFieldsAndSortsKeys(t *testing.T) {
	c := resources.Catalog{
		StorageRoot: "s3://bucket",
		Name:        "main",
		Comment:     "primary",
	}

	v, err := ConvertResourceToValue("catalogs", &c)
	require.NoError(t, err)

	m, ok := v.AsMap()
	require.True(t, ok)
	// The YAML encoder orders entries by line, so the lines encode alphabetical order.
	// BaseResource, ID, and Grants are zero and must not appear.
	lines := make(map[string]int)
	for _, p := range m.Pairs() {
		lines[p.Key.MustString()] = p.Value.Location().Line
	}
	assert.Equal(t, map[string]int{"comment": 1, "name": 2, "storage_root": 3}, lines)
}

func TestConvertResourceToValueSortsMapsInLists(t *testing.T) {
	vars := map[string]string{"E": "5", "B": "2", "D": "4", "A": "1", "C": "3", "F": "6", "H": "8", "G": "7"}
	e := resources.ModelServingEndpoint{
		Name: "e",
		Config: &serving.EndpointCoreConfigInput{
			ServedEntities: []serving.ServedEntityInput{{EntityName: "main.s.m", EnvironmentVars: vars}},
		},
	}

	for range 10 {
		v, err := ConvertResourceToValue("model_serving_endpoints", &e)
		require.NoError(t, err)
		m, ok := v.Get("config").Get("served_entities").Index(0).Get("environment_vars").AsMap()
		require.True(t, ok)
		var keys []string
		for _, k := range m.Keys() {
			keys = append(keys, k.MustString())
		}
		assert.Equal(t, []string{"A", "B", "C", "D", "E", "F", "G", "H"}, keys)
	}
}

func TestConvertResourceToValueEscapesReferences(t *testing.T) {
	for _, comment := range []string{"built by ${bundle.name}", "uses $${var.x} and ${1}"} {
		v, err := ConvertResourceToValue("catalogs", &resources.Catalog{Name: "main", Comment: comment})
		require.NoError(t, err)
		s := v.Get("comment").MustString()
		_, isRef := dynvar.NewRef(v.Get("comment"))
		assert.False(t, isRef, s)
		assert.Equal(t, comment, dynvar.Unescape(s))
	}
}

func TestConvertResourceToValueDropsLifecycle(t *testing.T) {
	started := false
	c := resources.Cluster{
		ClusterName: "c",
		Lifecycle:   &resources.LifecycleWithStarted{Started: &started},
	}

	v, err := ConvertResourceToValue("clusters", &c)
	require.NoError(t, err)
	assert.Equal(t, "c", v.Get("cluster_name").MustString())
	assert.False(t, v.Get("lifecycle").IsValid())
}

func TestConvertResourceToValueDropsWorkspaceSetFields(t *testing.T) {
	for _, tc := range []struct {
		name        string
		resourceKey string
		resource    any
		keys        []string
	}{
		{
			name:        "output-only fields",
			resourceKey: "database_instances",
			resource: &resources.DatabaseInstance{
				Name:              "db",
				Capacity:          "CU_1",
				Creator:           "someone@example.com",
				ReadWriteDns:      "db.example.com",
				State:             database.DatabaseInstanceStateAvailable,
				Uid:               "1234",
				ChildInstanceRefs: []database.DatabaseInstanceRef{{Name: "child"}},
			},
			keys: []string{"capacity", "name"},
		},
		{
			name:        "internal field",
			resourceKey: "postgres_projects",
			resource: &resources.PostgresProject{
				ProjectId: "p",
				Uid:       "1234",
			},
			keys: []string{"project_id"},
		},
		{
			name:        "managed volume storage location",
			resourceKey: "volumes",
			resource: &resources.Volume{
				CatalogName: "main", SchemaName: "s", Name: "v", VolumeType: catalog.VolumeTypeManaged,
				StorageLocation: "s3://metastore/volumes/1234",
			},
			keys: []string{"catalog_name", "name", "schema_name", "volume_type"},
		},
		{
			name:        "external volume storage location",
			resourceKey: "volumes",
			resource: &resources.Volume{
				CatalogName: "main", SchemaName: "s", Name: "v", VolumeType: catalog.VolumeTypeExternal,
				StorageLocation: "s3://bucket/v",
			},
			keys: []string{"catalog_name", "name", "schema_name", "storage_location", "volume_type"},
		},
		{
			name:        "registered model",
			resourceKey: "registered_models",
			resource: &resources.RegisteredModel{
				CatalogName: "main", SchemaName: "s", Name: "m", FullName: "main.s.m", MetastoreId: "1234",
				Owner: "someone@example.com", StorageLocation: "s3://metastore/models/1234", CreatedBy: "someone@example.com",
				Aliases: []catalog.RegisteredModelAlias{{AliasName: "champion", VersionNum: 1, CatalogName: "main", Id: "5678"}},
			},
			keys: []string{"catalog_name", "name", "schema_name"},
		},
		{
			name:        "registered model owner someone chose",
			resourceKey: "registered_models",
			resource: &resources.RegisteredModel{
				CatalogName: "main", SchemaName: "s", Name: "m",
				Owner: "ml-admins", CreatedBy: "someone@example.com",
			},
			keys: []string{"catalog_name", "name", "owner", "schema_name"},
		},
		{
			name:        "cluster libraries",
			resourceKey: "clusters",
			resource: &resources.Cluster{
				ClusterName:      "c",
				Libraries:        []compute.Library{{Whl: "/Workspace/job/task.whl"}},
				DataSecurityMode: compute.DataSecurityModeSingleUser,
				SingleUserName:   "someone@example.com",
			},
			keys: []string{"cluster_name", "data_security_mode", "single_user_name"},
		},
		{
			name:        "default experiment artifact location",
			resourceKey: "experiments",
			resource: &resources.MlflowExperiment{
				Name: "/Users/someone/e", ArtifactLocation: "dbfs:/databricks/mlflow-tracking/1234",
			},
			keys: []string{"name"},
		},
		{
			name:        "policy family definition",
			resourceKey: "cluster_policies",
			resource: &resources.ClusterPolicy{
				Name: "p", PolicyFamilyId: "personal-vm",
				Definition: `{"spark_version":{"type":"fixed","value":"auto:latest"}}`,
			},
			keys: []string{"name", "policy_family_id"},
		},
		{
			name:        "policy definition",
			resourceKey: "cluster_policies",
			resource: &resources.ClusterPolicy{
				Name:       "p",
				Definition: `{"spark_version":{"type":"fixed","value":"auto:latest"}}`,
			},
			keys: []string{"definition", "name"},
		},
		{
			name:        "quality monitor failure message",
			resourceKey: "quality_monitors",
			resource: &resources.QualityMonitor{
				TableName: "main.s.t",
				CreateMonitor: catalog.CreateMonitor{
					TableName: "main.s.t", AssetsDir: "/Workspace/m", OutputSchemaName: "main.s",
					LatestMonitorFailureMsg: "refresh failed",
				},
			},
			keys: []string{"assets_dir", "output_schema_name", "table_name"},
		},
		{
			name:        "experiment artifact location",
			resourceKey: "experiments",
			resource: &resources.MlflowExperiment{
				Name: "/Users/someone/e", ArtifactLocation: "s3://bucket/e",
			},
			keys: []string{"artifact_location", "name"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v, err := ConvertResourceToValue(tc.resourceKey, tc.resource)
			require.NoError(t, err)
			var keys []string
			for _, p := range v.MustMap().Pairs() {
				keys = append(keys, p.Key.MustString())
			}
			assert.ElementsMatch(t, tc.keys, keys)
		})
	}

	// Inside an object, only its output-only fields go.
	v, err := ConvertResourceToValue("database_instances", &resources.DatabaseInstance{
		Name:              "db",
		ParentInstanceRef: &database.DatabaseInstanceRef{Name: "parent", Uid: "1234", EffectiveLsn: "0/1"},
	})
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"name": "parent"}, v.Get("parent_instance_ref").AsAny())

	// The tags MLflow sets on every experiment go, the user's stay.
	experiment := &resources.MlflowExperiment{Name: "/Users/someone/e"}
	experiment.Tags = []ml.ExperimentTag{
		{Key: "mlflow.ownerId", Value: "1234"},
		{Key: "mlflow.ownerEmail", Value: "someone@example.com"},
		{Key: "mlflow.experiment.sourceName", Value: "/Users/someone/e"},
		{Key: "mlflow.experimentType", Value: "MLFLOW_EXPERIMENT"},
		{Key: "team", Value: "ml"},
	}
	v, err = ConvertResourceToValue("experiments", experiment)
	require.NoError(t, err)
	assert.Equal(t, []any{map[string]any{"key": "team", "value": "ml"}}, v.Get("tags").AsAny())
	assert.Len(t, experiment.Tags, 5)

	experiment.Tags = experiment.Tags[:4]
	v, err = ConvertResourceToValue("experiments", experiment)
	require.NoError(t, err)
	assert.False(t, v.Get("tags").IsValid())
}

func TestConvertResourceToValueDropsBackendDefaultProperties(t *testing.T) {
	managed := map[string]string{
		"unity.catalog.managed.delta.defaults.enableDeletionVectors": "true",
		"delta.parquet.format.version.afe.internal":                  "2",
	}

	c := &resources.Catalog{Name: "main", Properties: map[string]string{
		"unity.catalog.managed.delta.defaults.enableDeletionVectors": "true",
		"team": "data",
	}}
	v, err := ConvertResourceToValue("catalogs", c)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"team": "data"}, v.Get("properties").AsAny())
	assert.Len(t, c.Properties, 2)

	s := &resources.Schema{CatalogName: "main", Name: "s", Properties: map[string]string{
		"unity.catalog.managed.delta.defaults.enableDeletionVectors": "true",
		"owner": "root",
	}}
	v, err = ConvertResourceToValue("schemas", s)
	require.NoError(t, err)
	assert.False(t, v.Get("properties").IsValid())

	// Only the backend's owner goes; a user's stays, as do keys no rule names.
	s.Properties = map[string]string{"owner": "someone"}
	v, err = ConvertResourceToValue("schemas", s)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"owner": "someone"}, v.Get("properties").AsAny())

	s.Properties = managed
	v, err = ConvertResourceToValue("schemas", s)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"delta.parquet.format.version.afe.internal": "2"}, v.Get("properties").AsAny())
}

func TestMissingInputOnlyFields(t *testing.T) {
	// The workspace returns a materialization set's features without their offline
	// store, and an online store with only its name.
	m := &resources.MaterializationSet{}
	m.MaterializedFeatures = []ml.MaterializedFeature{{FeatureName: "f1"}}
	v, err := ConvertResourceToValue("materialization_sets", m)
	require.NoError(t, err)
	assert.Equal(t, []string{"materialized_features[*].offline_store_config"}, MissingInputOnlyFields("materialization_sets", v))

	v = dyn.V(map[string]dyn.Value{"materialized_features": dyn.V([]dyn.Value{
		dyn.V(map[string]dyn.Value{"feature_name": dyn.V("f2"), "online_store_config": dyn.V(map[string]dyn.Value{
			"online_store_name": dyn.V("store"),
		})}),
	})})
	assert.Equal(t, []string{
		"materialized_features[*].offline_store_config",
		"materialized_features[*].online_store_config.catalog_name",
		"materialized_features[*].online_store_config.schema_name",
		"materialized_features[*].online_store_config.table_name_prefix",
	}, MissingInputOnlyFields("materialization_sets", v))

	// Only fields under an object the resource has are named: a key read back without
	// its plaintext value, not the other providers' keys.
	direct := func(direct map[string]dyn.Value) dyn.Value {
		return dyn.V(map[string]dyn.Value{"config": dyn.V(map[string]dyn.Value{
			"custom": dyn.V(map[string]dyn.Value{"direct": dyn.V(direct)}),
		})})
	}
	v = direct(map[string]dyn.Value{"base_url": dyn.V("https://example.com"), "api_key": dyn.V(map[string]dyn.Value{})})
	assert.Equal(t, []string{"config.custom.direct.api_key.plaintext"}, MissingInputOnlyFields("model_provider_services", v))

	v = direct(map[string]dyn.Value{"base_url": dyn.V("https://example.com")})
	assert.Empty(t, MissingInputOnlyFields("model_provider_services", v))
	assert.Empty(t, MissingInputOnlyFields("catalogs", v))

	// A key read from a secret never had a plaintext value.
	v = direct(map[string]dyn.Value{"base_url": dyn.V("https://example.com"), "api_key": dyn.V(map[string]dyn.Value{
		"secret_reference": dyn.V(map[string]dyn.Value{"name": dyn.V("scope/key")}),
	})})
	assert.Empty(t, MissingInputOnlyFields("model_provider_services", v))

	v = dyn.V(map[string]dyn.Value{"config": dyn.V(map[string]dyn.Value{"served_entities": dyn.V([]dyn.Value{
		dyn.V(map[string]dyn.Value{"external_model": dyn.V(map[string]dyn.Value{
			"openai_config": dyn.V(map[string]dyn.Value{"openai_api_key": dyn.V("{{secrets/scope/key}}")}),
		})}),
	})})})
	assert.NotContains(t, MissingInputOnlyFields("model_serving_endpoints", v),
		"config.served_entities[*].external_model.openai_config.openai_api_key_plaintext")
}

func TestConvertResourceToValueKeepsRequiredZeroValues(t *testing.T) {
	e := resources.ModelServingEndpoint{
		Name:      "e",
		AiGateway: &serving.AiGatewayConfig{FallbackConfig: &serving.FallbackConfig{Enabled: false}},
	}

	v, err := ConvertResourceToValue("model_serving_endpoints", &e)
	require.NoError(t, err)
	assert.Equal(t, dyn.V(false), v.Get("ai_gateway").Get("fallback_config").Get("enabled"))
}

func TestConvertResourceToValueDropsMaterializationSetIDs(t *testing.T) {
	m := &resources.MaterializationSet{}
	m.MaterializationSetId = "set-1"
	m.ForceSendFields = []string{"MaterializationSetId"}
	m.MaterializedFeatures = []ml.MaterializedFeature{{
		FeatureName: "f1", MaterializedFeatureId: "mf-1", ForceSendFields: []string{"MaterializedFeatureId"},
	}}

	v, err := ConvertResourceToValue("materialization_sets", m)
	require.NoError(t, err)
	assert.Equal(t, dyn.V(map[string]dyn.Value{"materialized_features": dyn.V([]dyn.Value{
		dyn.V(map[string]dyn.Value{"feature_name": dyn.V("f1")}),
	})}).AsAny(), v.AsAny())
	assert.Equal(t, "set-1", m.MaterializationSetId, "the input is not changed")
}

func TestConvertResourceToValueDropsMonitorPauseStatus(t *testing.T) {
	q := &resources.QualityMonitor{
		TableName: "main.s.t",
		CreateMonitor: catalog.CreateMonitor{
			TableName: "main.s.t", AssetsDir: "/Workspace/m", OutputSchemaName: "main.s",
			Schedule: &catalog.MonitorCronSchedule{
				QuartzCronExpression: "0 0 12 * * ?",
				TimezoneId:           "UTC",
				PauseStatus:          catalog.MonitorCronSchedulePauseStatusUnpaused,
			},
		},
	}

	v, err := ConvertResourceToValue("quality_monitors", q)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"quartz_cron_expression": "0 0 12 * * ?", "timezone_id": "UTC"}, v.Get("schedule").AsAny())
	assert.Equal(t, catalog.MonitorCronSchedulePauseStatusUnpaused, q.Schedule.PauseStatus, "the input is not changed")

	q.Schedule = nil
	v, err = ConvertResourceToValue("quality_monitors", q)
	require.NoError(t, err)
	assert.False(t, v.Get("schedule").IsValid())
}

func TestConvertResourceToValueRejectsMissingRequiredFields(t *testing.T) {
	// A postgres catalog read back without its spec has only catalog_id.
	c := resources.PostgresCatalog{
		CatalogId: "my_catalog",
	}

	_, err := ConvertResourceToValue("postgres_catalogs", &c)
	assert.EqualError(t, err, "generating postgres_catalogs is not supported yet: the workspace does not return the required field(s) postgres_database")

	// An object in the resource is checked too: an online store read back with only its name.
	m := &resources.MaterializationSet{}
	m.MaterializedFeatures = []ml.MaterializedFeature{
		{FeatureName: "f1"},
		{FeatureName: "f2", OnlineStoreConfig: &ml.OnlineStoreConfig{OnlineStoreName: "store"}},
	}
	_, err = ConvertResourceToValue("materialization_sets", m)
	assert.EqualError(t, err, "generating materialization_sets is not supported yet: the workspace does not return the required field(s) "+
		"materialized_features[1].online_store_config.catalog_name, materialized_features[1].online_store_config.schema_name, "+
		"materialized_features[1].online_store_config.table_name_prefix")
}
