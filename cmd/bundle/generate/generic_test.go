package generate

import (
	"slices"
	"strings"
	"testing"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCommandsCoverDeclarativeResources(t *testing.T) {
	expected := []string{
		"alerts", "apps", "catalogs", "cluster_policies", "clusters", "dashboards",
		"data_quality_monitors", "database_catalogs", "database_instances", "experiments",
		"external_locations", "feature_specs", "features", "genie_agents", "genie_spaces",
		"instance_pools", "jobs", "materialization_sets", "mcp_services", "model_provider_services",
		"model_services", "model_serving_endpoints", "models", "pipelines", "postgres_branches",
		"postgres_catalogs", "postgres_data_apis", "postgres_databases", "postgres_endpoints",
		"postgres_projects", "postgres_roles", "postgres_snapshot_schedules", "postgres_synced_tables",
		"quality_monitors", "registered_models", "schemas", "secret_scopes", "secrets",
		"sql_warehouses", "synced_database_tables", "vector_search_endpoints", "vector_search_indexes", "volumes",
	}
	commands := NewGenerateCommands()
	require.Len(t, commands, len(expected))
	descriptions := config.SupportedResources()
	actual := make([]string, 0, len(commands))
	for _, command := range commands {
		var group string
		for _, alias := range command.Aliases {
			if _, ok := dresources.SupportedResources[alias]; ok {
				group = alias
				break
			}
		}
		require.NotEmpty(t, group, command.Name())
		assert.Equal(t, strings.ReplaceAll(descriptions[group].SingularName, "_", "-"), command.Name())
		assert.NotNil(t, command.Flags().Lookup("existing-id"), group)
		assert.NotNil(t, command.Flags().Lookup("input-only-fields"), group)
		actual = append(actual, group)
	}
	assert.ElementsMatch(t, expected, actual)
	assert.True(t, slices.IsSorted(actual))
	for group := range config.ResourcesTypes() {
		if group == "job_runs" || group == "internal_immutable_snapshots" || strings.Contains(group, ".") {
			continue
		}
		assert.True(t, slices.Contains(actual, group), "resource %s has no generator", group)
	}
}

func TestSpecializedFlagsRemainAvailable(t *testing.T) {
	for group, idFlag := range map[string]string{
		"apps":      "existing-app-name",
		"jobs":      "existing-job-id",
		"pipelines": "existing-pipeline-id",
	} {
		command := generatorCommands[group]()
		assert.Same(t, command.Flags().Lookup(idFlag), command.Flags().Lookup("existing-id"), group)
	}
}
