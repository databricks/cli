package generate

import (
	"testing"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/databricks-sdk-go/service/catalog"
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
			resource: &resources.DatabaseInstance{DatabaseInstance: database.DatabaseInstance{
				Name:              "db",
				Capacity:          "CU_1",
				Creator:           "someone@example.com",
				EffectiveCapacity: "CU_1",
				State:             database.DatabaseInstanceStateAvailable,
				Uid:               "1234",
				ChildInstanceRefs: []database.DatabaseInstanceRef{{Name: "child"}},
			}},
			keys: []string{"capacity", "name"},
		},
		{
			name:        "internal field",
			resourceKey: "postgres_projects",
			resource: &resources.PostgresProject{
				PostgresProjectConfig: resources.PostgresProjectConfig{ProjectId: "p"},
				Uid:                   "1234",
			},
			keys: []string{"project_id"},
		},
		{
			name:        "managed volume storage location",
			resourceKey: "volumes",
			resource: &resources.Volume{CreateVolumeRequestContent: catalog.CreateVolumeRequestContent{
				CatalogName: "main", SchemaName: "s", Name: "v", VolumeType: catalog.VolumeTypeManaged,
				StorageLocation: "s3://metastore/volumes/1234",
			}},
			keys: []string{"catalog_name", "name", "schema_name", "volume_type"},
		},
		{
			name:        "external volume storage location",
			resourceKey: "volumes",
			resource: &resources.Volume{CreateVolumeRequestContent: catalog.CreateVolumeRequestContent{
				CatalogName: "main", SchemaName: "s", Name: "v", VolumeType: catalog.VolumeTypeExternal,
				StorageLocation: "s3://bucket/v",
			}},
			keys: []string{"catalog_name", "name", "schema_name", "storage_location", "volume_type"},
		},
		{
			name:        "registered model",
			resourceKey: "registered_models",
			resource: &resources.RegisteredModel{CreateRegisteredModelRequest: catalog.CreateRegisteredModelRequest{
				CatalogName: "main", SchemaName: "s", Name: "m", FullName: "main.s.m", MetastoreId: "1234",
				Owner: "someone@example.com", StorageLocation: "s3://metastore/models/1234", CreatedBy: "someone@example.com",
				Aliases: []catalog.RegisteredModelAlias{{AliasName: "champion", VersionNum: 1, CatalogName: "main", Id: "5678"}},
			}},
			keys: []string{"aliases", "catalog_name", "name", "schema_name"},
		},
		{
			name:        "default experiment artifact location",
			resourceKey: "experiments",
			resource: &resources.MlflowExperiment{CreateExperiment: ml.CreateExperiment{
				Name: "/Users/someone/e", ArtifactLocation: "dbfs:/databricks/mlflow-tracking/1234",
			}},
			keys: []string{"name"},
		},
		{
			name:        "experiment artifact location",
			resourceKey: "experiments",
			resource: &resources.MlflowExperiment{CreateExperiment: ml.CreateExperiment{
				Name: "/Users/someone/e", ArtifactLocation: "s3://bucket/e",
			}},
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

	// Inside a list, only the output-only fields of each element go.
	v, err := ConvertResourceToValue("registered_models", &resources.RegisteredModel{CreateRegisteredModelRequest: catalog.CreateRegisteredModelRequest{
		CatalogName: "main", SchemaName: "s", Name: "m",
		Aliases: []catalog.RegisteredModelAlias{{AliasName: "champion", VersionNum: 1, CatalogName: "main", Id: "5678"}},
	}})
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"alias_name": "champion", "version_num": int64(1)}, v.Get("aliases").Index(0).AsAny())
}

func TestConvertResourceToValueRejectsMissingRequiredFields(t *testing.T) {
	// A postgres catalog read back without its spec has only catalog_id.
	c := resources.PostgresCatalog{
		CatalogId: "my_catalog",
	}

	_, err := ConvertResourceToValue("postgres_catalogs", &c)
	assert.EqualError(t, err, "generating postgres_catalogs is not supported yet: the workspace does not return the required field(s) postgres_database")
}
