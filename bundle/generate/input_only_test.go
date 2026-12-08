package generate

import (
	"testing"

	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/jsonloader"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCompleteResourceValue(test *testing.T) {
	cases := []struct {
		name     string
		group    string
		remote   string
		inputs   string
		expected string
		error    string
	}{
		{
			name:     "readable resource needs no supplement",
			group:    "catalogs",
			remote:   `{"name":"example","comment":"preserved"}`,
			inputs:   `{}`,
			expected: `{"name":"example","comment":"preserved"}`,
		},
		{
			name:     "explicit false creation flag",
			group:    "database_catalogs",
			remote:   `{"name":"example","database_instance_name":"instance","database_name":"database"}`,
			inputs:   `{"create_database_if_not_exists":false}`,
			expected: `{"name":"example","database_instance_name":"instance","database_name":"database","create_database_if_not_exists":false}`,
		},
		{
			name:     "annotated create-only replacement flag",
			group:    "postgres_branches",
			remote:   `{"parent":"projects/project","branch_id":"main"}`,
			inputs:   `{"replace_existing":true}`,
			expected: `{"parent":"projects/project","branch_id":"main","replace_existing":true}`,
		},
		{
			name:     "complete real synced table inputs",
			group:    "postgres_synced_tables",
			remote:   `{"synced_table_id":"catalog.schema.destination"}`,
			inputs:   `{"branch":"projects/project/branches/main","postgres_database":"db","primary_key_columns":["id"],"scheduling_policy":"TRIGGERED","source_table_full_name":"catalog.schema.source"}`,
			expected: `{"synced_table_id":"catalog.schema.destination","branch":"projects/project/branches/main","postgres_database":"db","primary_key_columns":["id"],"scheduling_policy":"TRIGGERED","source_table_full_name":"catalog.schema.source"}`,
		},
		{
			name:   "missing synced table input is actionable",
			group:  "postgres_synced_tables",
			remote: `{"synced_table_id":"catalog.schema.destination"}`,
			inputs: `{}`,
			error:  "branch, postgres_database, primary_key_columns, scheduling_policy, source_table_full_name",
		},
		{
			name:   "readable field override rejected",
			group:  "catalogs",
			remote: `{"name":"example"}`,
			inputs: `{"name":"different"}`,
			error:  `path "name" is not an input-only field`,
		},
		{
			name:   "readable input-only field override rejected",
			group:  "postgres_synced_tables",
			remote: `{"branch":"projects/actual/branches/main"}`,
			inputs: `{"branch":"projects/different/branches/main"}`,
			error:  `path "branch" was returned by the postgres_synced_tables read API and cannot be replaced`,
		},
		{
			name:   "supplement must be object",
			group:  "catalogs",
			remote: `{"name":"example"}`,
			inputs: `[]`,
			error:  "must be a JSON object",
		},
		{
			name:   "materialization requires actual destination",
			group:  "materialization_sets",
			remote: `{"materialized_features":[{"feature_name":"catalog.schema.feature"}]}`,
			inputs: `{}`,
			error:  "materialized_features[0].offline_store_config or materialized_features[0].online_store_config",
		},
		{
			name:     "materialization input preserves readable member",
			group:    "materialization_sets",
			remote:   `{"materialized_features":[{"feature_name":"catalog.schema.feature"}]}`,
			inputs:   `{"materialized_features[0].offline_store_config":{"catalog_name":"catalog","schema_name":"schema","table_name_prefix":"prefix"}}`,
			expected: `{"materialized_features":[{"feature_name":"catalog.schema.feature","offline_store_config":{"catalog_name":"catalog","schema_name":"schema","table_name_prefix":"prefix"}}]}`,
		},
		{
			name:   "unknown nested supplement rejected",
			group:  "materialization_sets",
			remote: `{"materialized_features":[{"feature_name":"catalog.schema.feature"}]}`,
			inputs: `{"materialized_features[0].offline_store_config":{"invented":true}}`,
			error:  "unknown field: invented",
		},
		{
			name:   "incomplete nested supplement rejected",
			group:  "materialization_sets",
			remote: `{"materialized_features":[{"feature_name":"catalog.schema.feature"}]}`,
			inputs: `{"materialized_features[0].offline_store_config":{"catalog_name":"catalog"}}`,
			error:  "materialized_features[0].offline_store_config.schema_name",
		},
	}
	for _, item := range cases {
		test.Run(item.name, func(test *testing.T) {
			remote, err := jsonloader.LoadJSON([]byte(item.remote), "remote.json")
			require.NoError(test, err)
			inputs, err := jsonloader.LoadJSON([]byte(item.inputs), "inputs.json")
			require.NoError(test, err)
			actual, err := CompleteResourceValue(item.group, remote, inputs)
			if item.error != "" {
				require.ErrorContains(test, err, item.error)
				assert.Equal(test, dyn.InvalidValue, actual)
				return
			}
			require.NoError(test, err)
			expected, err := jsonloader.LoadJSON([]byte(item.expected), "expected.json")
			require.NoError(test, err)
			assert.Equal(test, expected.AsAny(), actual.AsAny())
		})
	}
}
