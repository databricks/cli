package generate_test

import (
	"testing"

	"github.com/databricks/cli/bundle/generate"
	"github.com/databricks/cli/libs/dyn/jsonloader"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPortableResourceValue(test *testing.T) {
	cases := []struct {
		name     string
		group    string
		value    string
		expected string
	}{
		{
			name:     "pipeline leaves mode edition and storage to the target",
			group:    "pipelines",
			value:    `{"name":"example","development":true,"edition":"ADVANCED","storage":"dbfs:/pipelines/source","configuration":{"storage":"authored"}}`,
			expected: `{"name":"example","configuration":{"storage":"authored"}}`,
		},
		{
			name:     "dashboard uses the target resource folder",
			group:    "dashboards",
			value:    `{"display_name":"example","parent_path":"/Workspace/Users/developer","file_path":"../src/example.lvdash.json"}`,
			expected: `{"display_name":"example","file_path":"../src/example.lvdash.json"}`,
		},
		{
			name:     "alert uses the target resource folder",
			group:    "alerts",
			value:    `{"display_name":"example","parent_path":"/Workspace/Users/developer","file_path":"../src/example.dbalert.json"}`,
			expected: `{"display_name":"example","file_path":"../src/example.dbalert.json"}`,
		},
		{
			name:     "Genie space uses the target resource folder",
			group:    "genie_spaces",
			value:    `{"title":"example","parent_path":"/Workspace/Users/developer","file_path":"../src/example.geniespace.json"}`,
			expected: `{"title":"example","file_path":"../src/example.geniespace.json"}`,
		},
		{
			name:     "Genie agent uses the target resource folder",
			group:    "genie_agents",
			value:    `{"display_name":"example","parent_path":"/Workspace/Users/developer"}`,
			expected: `{"display_name":"example"}`,
		},
		{
			name:     "creator ownership does not transfer to another target",
			group:    "jobs",
			value:    `{"name":"example","permissions":[{"user_name":"developer@example.test","level":"IS_OWNER"},{"group_name":"users","level":"CAN_VIEW"}]}`,
			expected: `{"name":"example","permissions":[{"group_name":"users","level":"CAN_VIEW"}]}`,
		},
		{
			name:     "owner-only access control is omitted",
			group:    "sql_warehouses",
			value:    `{"name":"example","permissions":[{"user_name":"developer@example.test","level":"IS_OWNER"}]}`,
			expected: `{"name":"example"}`,
		},
		{
			name:     "app does not start a new target implicitly",
			group:    "apps",
			value:    `{"name":"example","lifecycle":{"started":true}}`,
			expected: `{"name":"example"}`,
		},
		{
			name:     "app omits server default compute and forwarding echoes",
			group:    "apps",
			value:    `{"name":"example","compute_size":"MEDIUM","forward_user_access_token":true,"config":{"env":[{"name":"MODE","value":"actual"}]}}`,
			expected: `{"name":"example","config":{"env":[{"name":"MODE","value":"actual"}]}}`,
		},
		{
			name:     "app preserves nondefault compute and explicit false forwarding",
			group:    "apps",
			value:    `{"name":"example","compute_size":"LARGE","forward_user_access_token":false}`,
			expected: `{"name":"example","compute_size":"LARGE","forward_user_access_token":false}`,
		},
		{
			name:     "other lifecycle controls and app resource permissions remain",
			group:    "apps",
			value:    `{"name":"example","lifecycle":{"started":false,"prevent_destroy":true},"resources":[{"name":"job","job":{"id":"123","permission":"IS_OWNER"}}]}`,
			expected: `{"name":"example","lifecycle":{"prevent_destroy":true},"resources":[{"name":"job","job":{"id":"123","permission":"IS_OWNER"}}]}`,
		},
		{
			name:     "unrelated configuration including exact zero values remains",
			group:    "clusters",
			value:    `{"cluster_name":"example","num_workers":0,"enable_elastic_disk":false,"custom_tags":{"edition":"authored"}}`,
			expected: `{"cluster_name":"example","num_workers":0,"enable_elastic_disk":false,"custom_tags":{"edition":"authored"}}`,
		},
	}
	for _, item := range cases {
		test.Run(item.name, func(test *testing.T) {
			value, err := jsonloader.LoadJSON([]byte(item.value), "resource.json")
			require.NoError(test, err)
			actual, err := generate.PortableResourceValue(item.group, value)
			require.NoError(test, err)
			expected, err := jsonloader.LoadJSON([]byte(item.expected), "expected.json")
			require.NoError(test, err)
			assert.Equal(test, expected.AsAny(), actual.AsAny())
		})
	}
}
