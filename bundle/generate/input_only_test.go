package generate

import (
	"slices"
	"strings"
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
			name:     "dotted input creates an absent map parent",
			group:    "pipelines",
			remote:   `{"name":"example"}`,
			inputs:   `{"run_as.user_name":"runner@example.test"}`,
			expected: `{"name":"example","run_as":{"user_name":"runner@example.test"}}`,
		},
		{
			name:     "dotted input replaces a null map parent",
			group:    "pipelines",
			remote:   `{"name":"example","run_as":null}`,
			inputs:   `{"run_as.user_name":"runner@example.test"}`,
			expected: `{"name":"example","run_as":{"user_name":"runner@example.test"}}`,
		},
		{
			name:   "dotted input does not replace a readable child",
			group:  "pipelines",
			remote: `{"name":"example","run_as":{"user_name":"actual@example.test"}}`,
			inputs: `{"run_as.user_name":"other@example.test"}`,
			error:  `path "run_as.user_name" was returned by the pipelines read API and cannot be replaced`,
		},
		{
			name:   "dotted input does not invent list entries",
			group:  "apps",
			remote: `{"name":"example","config":{"env":[]}}`,
			inputs: `{"config.env[0].value":"actual"}`,
			error:  "index out of bounds",
		},
		{
			name:   "dotted input does not invent missing lists",
			group:  "apps",
			remote: `{"name":"example"}`,
			inputs: `{"config.env[0].value":"actual"}`,
			error:  "setting --input-only-fields",
		},
		{
			name:   "read API env names require actual values",
			group:  "apps",
			remote: `{"name":"example","config":{"env":[{"name":"MODE"}]}}`,
			inputs: `{}`,
			error:  "config.env[0].value or config.env[0].value_from",
		},
		{
			name:     "explicit empty app env value is preserved",
			group:    "apps",
			remote:   `{"name":"example","config":{"env":[{"name":"MODE"}]}}`,
			inputs:   `{"config.env[0].value":""}`,
			expected: `{"name":"example","config":{"env":[{"name":"MODE","value":""}]}}`,
		},
		{
			name:     "readable complete app env values remain",
			group:    "apps",
			remote:   `{"name":"example","config":{"env":[{"name":"EMPTY","value":""},{"name":"MODE","value":"actual"},{"name":"WAREHOUSE","value_from":"warehouse"}]}}`,
			inputs:   `{}`,
			expected: `{"name":"example","config":{"env":[{"name":"EMPTY","value":""},{"name":"MODE","value":"actual"},{"name":"WAREHOUSE","value_from":"warehouse"}]}}`,
		},
		{
			name:     "complete actual app env value and resource reference",
			group:    "apps",
			remote:   `{"name":"example","config":{"env":[{"name":"MODE"},{"name":"WAREHOUSE"}]}}`,
			inputs:   `{"config.env[0].value":"actual-${literal}","config.env[1].value_from":"warehouse"}`,
			expected: `{"name":"example","config":{"env":[{"name":"MODE","value":"actual-$${literal}"},{"name":"WAREHOUSE","value_from":"warehouse"}]}}`,
		},
		{
			name:     "specialized alert keeps definition fields in its sidecar",
			group:    "alerts",
			remote:   `{"display_name":"example","warehouse_id":"warehouse","file_path":"../src/example.dbalert.json"}`,
			inputs:   `{}`,
			expected: `{"display_name":"example","warehouse_id":"warehouse","file_path":"../src/example.dbalert.json"}`,
		},
		{
			name:   "alert sidecar still requires YAML identity",
			group:  "alerts",
			remote: `{"display_name":"example","file_path":"../src/example.dbalert.json"}`,
			inputs: `{}`,
			error:  "required generation inputs: warehouse_id;",
		},
		{
			name:   "inline alert still requires its definition fields",
			group:  "alerts",
			remote: `{"display_name":"example","warehouse_id":"warehouse"}`,
			inputs: `{}`,
			error:  "required generation inputs: evaluation, query_text, schedule;",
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
			name:   "null offline destination is absent",
			group:  "materialization_sets",
			remote: `{"materialized_features":[{"feature_name":"catalog.schema.feature"}]}`,
			inputs: `{"materialized_features[0].offline_store_config":null}`,
			error:  "materialized_features[0].offline_store_config or materialized_features[0].online_store_config",
		},
		{
			name:   "null returned destinations are absent",
			group:  "materialization_sets",
			remote: `{"materialized_features":[{"feature_name":"catalog.schema.feature","offline_store_config":null,"online_store_config":null}]}`,
			inputs: `{}`,
			error:  "materialized_features[0].offline_store_config or materialized_features[0].online_store_config",
		},
		{
			name:     "null online destination does not hide a complete offline destination",
			group:    "materialization_sets",
			remote:   `{"materialized_features":[{"feature_name":"catalog.schema.feature","online_store_config":null}]}`,
			inputs:   `{"materialized_features[0].offline_store_config":{"catalog_name":"catalog","schema_name":"schema","table_name_prefix":"prefix"}}`,
			expected: `{"materialized_features":[{"feature_name":"catalog.schema.feature","online_store_config":null,"offline_store_config":{"catalog_name":"catalog","schema_name":"schema","table_name_prefix":"prefix"}}]}`,
		},
		{
			name:     "materialization input preserves readable member",
			group:    "materialization_sets",
			remote:   `{"materialized_features":[{"feature_name":"catalog.schema.feature"}]}`,
			inputs:   `{"materialized_features[0].offline_store_config":{"catalog_name":"catalog","schema_name":"schema","table_name_prefix":"prefix"}}`,
			expected: `{"materialized_features":[{"feature_name":"catalog.schema.feature","offline_store_config":{"catalog_name":"catalog","schema_name":"schema","table_name_prefix":"prefix"}}]}`,
		},
		{
			name:     "specialized job input-only trigger condition",
			group:    "jobs",
			remote:   `{"name":"example","trigger":{"table_update":{"table_names":["main.default.source"]}}}`,
			inputs:   `{"trigger.table_update.condition":"ALL_UPDATED"}`,
			expected: `{"name":"example","trigger":{"table_update":{"table_names":["main.default.source"],"condition":"ALL_UPDATED"}}}`,
		},
		{
			name:     "specialized job input-only indexed trigger condition",
			group:    "jobs",
			remote:   `{"name":"example","triggers":[{"table_update":{"table_names":["main.default.source"]}}]}`,
			inputs:   `{"triggers[0].table_update.condition":"ALL_UPDATED"}`,
			expected: `{"name":"example","triggers":[{"table_update":{"table_names":["main.default.source"],"condition":"ALL_UPDATED"}}]}`,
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

func TestCompleteResourceValueProviderSecrets(test *testing.T) {
	paths := []string{
		"config.amazon_bedrock.direct.aws_access_key.secret_access_key",
		"config.anthropic.direct.api_key",
		"config.azure_openai.direct.api_key",
		"config.azure_openai.direct.entra_service_principal.client_secret",
		"config.bedrock_mantle.direct.aws_access_key.secret_access_key",
		"config.custom.direct.api_key",
		"config.custom.direct.header_auth.api_key_value",
		"config.gemini_enterprise.direct.api_key",
		"config.microsoft_foundry.direct.api_key",
		"config.microsoft_foundry.direct.entra_service_principal.client_secret",
		"config.openai.direct.api_key",
	}
	cases := []struct {
		name   string
		secret string
		input  string
		error  string
	}{
		{
			name:   "redacted placeholder requires actual input",
			secret: `{}`,
			error:  "read API did not return required generation inputs",
		},
		{
			name:   "empty plaintext is not a credential",
			secret: `{"plaintext":""}`,
			error:  "read API did not return required generation inputs",
		},
		{
			name:   "nonempty plaintext",
			secret: `{"plaintext":"dummy-credential"}`,
		},
		{
			name:   "readable secret reference",
			secret: `{"secret_reference":{"name":"secrets/main.default.provider_key"}}`,
		},
		{
			name:   "conflicting credential arms",
			secret: `{"plaintext":"dummy-credential","secret_reference":{"name":"secrets/main.default.provider_key"}}`,
			error:  "must set exactly one of plaintext or secret_reference",
		},
		{
			name:   "empty plaintext still conflicts with a secret reference",
			secret: `{"plaintext":"","secret_reference":{"name":"secrets/main.default.provider_key"}}`,
			error:  "must set exactly one of plaintext or secret_reference",
		},
		{
			name:   "empty reference still conflicts with plaintext",
			secret: `{"plaintext":"dummy-credential","secret_reference":{"name":""}}`,
			error:  "must set exactly one of plaintext or secret_reference",
		},
		{
			name:   "actual input completes redacted placeholder",
			secret: `{}`,
			input:  "dummy-credential",
		},
	}
	for _, path := range paths {
		for _, item := range cases {
			test.Run(path+"/"+item.name, func(test *testing.T) {
				secret, err := jsonloader.LoadJSON([]byte(item.secret), "secret.json")
				require.NoError(test, err)
				fieldPath, err := dyn.NewPathFromString(path)
				require.NoError(test, err)
				nested := secret
				for _, part := range slices.Backward(strings.Split(path, ".")) {
					nested = dyn.V(map[string]dyn.Value{part: nested})
				}
				remote := dyn.V(map[string]dyn.Value{
					"parent":                    dyn.V("schemas/main.default"),
					"model_provider_service_id": dyn.V("example"),
					"config":                    nested.Get("config"),
				})
				inputs := map[string]dyn.Value{}
				if item.input != "" {
					inputs[path+".plaintext"] = dyn.V(item.input)
				}
				actual, err := CompleteResourceValue("model_provider_services", remote, dyn.V(inputs))
				if item.error != "" {
					require.ErrorContains(test, err, item.error)
					assert.ErrorContains(test, err, path)
					assert.NotContains(test, err.Error(), "dummy-credential")
					assert.Equal(test, dyn.InvalidValue, actual)
					return
				}
				require.NoError(test, err)
				actualSecret, err := dyn.GetByPath(actual, fieldPath)
				require.NoError(test, err)
				if item.input != "" {
					assert.Equal(test, item.input, actualSecret.Get("plaintext").MustString())
				} else {
					assert.Equal(test, secret.AsAny(), actualSecret.AsAny())
				}
			})
		}
	}
}

func TestCompleteResourceValueProviderCredentialAlternatives(test *testing.T) {
	for _, config := range []string{
		`{"anthropic":{"relayed":{}}}`,
		`{"azure_openai":{"direct":{"service_credential":{"name":"credential"}}}}`,
		`{"amazon_bedrock":{"direct":{"service_credential":{"name":"credential"}}}}`,
	} {
		test.Run(config, func(test *testing.T) {
			remote, err := jsonloader.LoadJSON([]byte(`{"parent":"schemas/main.default","model_provider_service_id":"example","config":`+config+`}`), "remote.json")
			require.NoError(test, err)
			actual, err := CompleteResourceValue("model_provider_services", remote, dyn.V(map[string]dyn.Value{}))
			require.NoError(test, err)
			assert.Equal(test, remote.AsAny(), actual.AsAny())
		})
	}
}
