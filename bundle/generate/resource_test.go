package generate

import (
	"testing"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/databricks/databricks-sdk-go/service/compute"
	"github.com/databricks/databricks-sdk-go/service/database"
	"github.com/databricks/databricks-sdk-go/service/ml"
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
			name:        "cluster libraries",
			resourceKey: "clusters",
			resource: &resources.Cluster{
				ClusterName: "c",
				Libraries:   []compute.Library{{Whl: "/Workspace/job/task.whl"}},
			},
			keys: []string{"cluster_name"},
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

func TestConvertResourceToValueRejectsMissingRequiredFields(t *testing.T) {
	// A postgres catalog read back without its spec has only catalog_id.
	c := resources.PostgresCatalog{
		CatalogId: "my_catalog",
	}

	_, err := ConvertResourceToValue("postgres_catalogs", &c)
	assert.EqualError(t, err, "generating postgres_catalogs is not supported yet: the workspace does not return the required field(s) postgres_database")
}
