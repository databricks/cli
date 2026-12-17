package experimental

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"testing"

	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/log/handler"
	"github.com/databricks/cli/libs/workspaceurls"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBuildWorkspaceURLPathBasedResources(t *testing.T) {
	tests := []struct {
		resourceType string
		id           string
		expected     string
	}{
		{"jobs", "123", "https://myworkspace.databricks.com/jobs/123"},
		{"pipelines", "abc-def", "https://myworkspace.databricks.com/pipelines/abc-def"},
		{"dashboards", "dash-1", "https://myworkspace.databricks.com/dashboardsv3/dash-1/published"},
		{"experiments", "exp-1", "https://myworkspace.databricks.com/ml/experiments/exp-1"},
		{"warehouses", "wh-1", "https://myworkspace.databricks.com/sql/warehouses/wh-1"},
		{"queries", "q-1", "https://myworkspace.databricks.com/sql/editor/q-1"},
		{"apps", "my-app", "https://myworkspace.databricks.com/apps/my-app"},
		{"clusters", "0123-456789-abc", "https://myworkspace.databricks.com/compute/clusters/0123-456789-abc"},
		{"registered_models", "catalog.schema.model", "https://myworkspace.databricks.com/explore/data/models/catalog/schema/model"},
		{"features", "catalog.schema.feature", "https://myworkspace.databricks.com/explore/data/features/catalog/schema/feature"},
		{"feature_specs", "catalog.schema.spec", "https://myworkspace.databricks.com/explore/data/functions/catalog/schema/spec"},
	}

	for _, tt := range tests {
		t.Run(tt.resourceType+"/"+tt.id, func(t *testing.T) {
			got, err := workspaceurls.BuildResourceURL("https://myworkspace.databricks.com", tt.resourceType, tt.id, "")
			require.NoError(t, err)
			assert.Equal(t, tt.expected, got)
		})
	}
}

func TestBuildWorkspaceURLNotebooks(t *testing.T) {
	tests := []struct {
		host     string
		id       string
		expected string
	}{
		{
			host:     "https://myworkspace.databricks.test",
			id:       "12345",
			expected: "https://myworkspace.databricks.test/editor/notebooks/12345",
		},
		{
			host:     "https://myworkspace.databricks.test/",
			id:       "12345",
			expected: "https://myworkspace.databricks.test/editor/notebooks/12345",
		},
	}

	for _, tt := range tests {
		t.Run(tt.host, func(t *testing.T) {
			got, err := workspaceurls.BuildResourceURL(tt.host, "notebooks", tt.id, "")
			require.NoError(t, err)
			assert.Equal(t, tt.expected, got)
		})
	}
}

func TestBuildWorkspaceURLUnknownResourceType(t *testing.T) {
	_, err := workspaceurls.BuildResourceURL("https://myworkspace.databricks.com", "unknown", "123", "")
	assert.ErrorContains(t, err, "unknown resource type \"unknown\"")
	assert.ErrorContains(t, err, "alerts, apps, catalogs, cluster_policies, clusters, dashboards, database_catalogs, database_instances, experiments, feature_specs, features, genie_agents, genie_spaces, instance_pools, jobs, mcp_services, metric_views, model_provider_services, model_services, model_serving_endpoints, models, notebooks, pipelines, postgres_catalogs, postgres_synced_tables, quality_monitors, queries, registered_models, schemas, secrets, synced_database_tables, vector_search_endpoints, vector_search_indexes, views, volumes, warehouses")
}

func TestBuildWorkspaceURLHostWithTrailingSlash(t *testing.T) {
	got, err := workspaceurls.BuildResourceURL("https://myworkspace.databricks.com/", "jobs", "123", "")
	require.NoError(t, err)
	assert.Equal(t, "https://myworkspace.databricks.com/jobs/123", got)
}

func TestBuildWorkspaceURLWithWorkspaceID(t *testing.T) {
	got, err := workspaceurls.BuildResourceURL("https://myworkspace.databricks.com", "jobs", "123", "123456")
	require.NoError(t, err)
	assert.Equal(t, "https://myworkspace.databricks.com/jobs/123?w=123456", got)
}

func TestBuildWorkspaceURLWithWorkspaceIDInHostname(t *testing.T) {
	got, err := workspaceurls.BuildResourceURL("https://adb-123456.azuredatabricks.net", "jobs", "123", "123456")
	require.NoError(t, err)
	// Workspace ID is already in the hostname, so ?w= should not be appended.
	assert.Equal(t, "https://adb-123456.azuredatabricks.net/jobs/123", got)
}

func TestBuildWorkspaceURLWithWorkspaceIDInVanityHostname(t *testing.T) {
	got, err := workspaceurls.BuildResourceURL("https://workspace-123456.example.com", "jobs", "123", "123456")
	require.NoError(t, err)
	assert.Equal(t, "https://workspace-123456.example.com/jobs/123?w=123456", got)
}

func TestBuildWorkspaceURLNotebookWithWorkspaceID(t *testing.T) {
	got, err := workspaceurls.BuildResourceURL("https://myworkspace.databricks.test", "notebooks", "12345", "789")
	require.NoError(t, err)
	assert.Equal(t, "https://myworkspace.databricks.test/editor/notebooks/12345?w=789", got)
}

func TestWorkspaceOpenCommandCompletion(t *testing.T) {
	cmd := newWorkspaceOpenCommand()

	completions, directive := cmd.ValidArgsFunction(cmd, []string{}, "")
	assert.Equal(t, cobra.ShellCompDirectiveNoFileComp, directive)
	assert.Equal(t, []string{
		"alerts",
		"apps",
		"catalogs",
		"cluster_policies",
		"clusters",
		"dashboards",
		"database_catalogs",
		"database_instances",
		"experiments",
		"feature_specs",
		"features",
		"genie_agents",
		"genie_spaces",
		"instance_pools",
		"jobs",
		"mcp_services",
		"metric_views",
		"model_provider_services",
		"model_services",
		"model_serving_endpoints",
		"models",
		"notebooks",
		"pipelines",
		"postgres_catalogs",
		"postgres_synced_tables",
		"quality_monitors",
		"queries",
		"registered_models",
		"schemas",
		"secrets",
		"synced_database_tables",
		"vector_search_endpoints",
		"vector_search_indexes",
		"views",
		"volumes",
		"warehouses",
	}, completions)
}

func TestWorkspaceOpenCommandCompletionSecondArg(t *testing.T) {
	cmd := newWorkspaceOpenCommand()

	completions, directive := cmd.ValidArgsFunction(cmd, []string{"jobs"}, "")
	assert.Equal(t, cobra.ShellCompDirectiveNoFileComp, directive)
	assert.Nil(t, completions)
}

func TestWorkspaceOpenCommandHelpText(t *testing.T) {
	cmd := newWorkspaceOpenCommand()

	assert.Contains(t, cmd.Long, "Supported resource types: alerts, apps, catalogs, cluster_policies, clusters, dashboards, database_catalogs, database_instances, experiments, feature_specs, features, genie_agents, genie_spaces, instance_pools, jobs, mcp_services, metric_views, model_provider_services, model_services, model_serving_endpoints, models, notebooks, pipelines, postgres_catalogs, postgres_synced_tables, quality_monitors, queries, registered_models, schemas, secrets, synced_database_tables, vector_search_endpoints, vector_search_indexes, views, volumes, warehouses.")
	assert.Contains(t, cmd.Long, "databricks experimental open jobs 123456789")
	assert.Contains(t, cmd.Long, "databricks experimental open notebooks /Users/user@example.com/my-notebook")
	assert.Contains(t, cmd.Long, "databricks experimental open registered_models catalog.schema.my_model")
	assert.Contains(t, cmd.Long, "databricks experimental open jobs 123456789 --url")
	assert.Contains(t, cmd.Long, "dot-separated name")

	flag := cmd.Flags().Lookup("url")
	require.NotNil(t, flag)
	assert.Equal(t, "false", flag.DefValue)
}

func TestWorkspaceOpenCommandOpensBrowserByDefault(t *testing.T) {
	originalResolveWorkspaceID := resolveWorkspaceID
	originalOpenWorkspaceURL := openWorkspaceURL
	t.Cleanup(func() {
		resolveWorkspaceID = originalResolveWorkspaceID
		openWorkspaceURL = originalOpenWorkspaceURL
	})

	resolveWorkspaceID = func(context.Context) (string, error) {
		return "", nil
	}

	var gotURL string
	openWorkspaceURL = func(ctx context.Context, targetURL string) error {
		gotURL = targetURL
		return nil
	}

	ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())
	ctx = cmdctx.SetWorkspaceClient(ctx, &databricks.WorkspaceClient{
		Config: &config.Config{
			Host: "https://myworkspace.databricks.com",
		},
	})

	cmd := newWorkspaceOpenCommand()
	cmd.SetContext(ctx)

	var stdout bytes.Buffer
	cmd.SetOut(&stdout)

	err := cmd.RunE(cmd, []string{"jobs", "123"})
	require.NoError(t, err)

	assert.Equal(t, "https://myworkspace.databricks.com/jobs/123", gotURL)
	assert.Empty(t, stdout.String())
	assert.Contains(t, stderr.String(), "Opening jobs 123 in the browser...")
}

func TestWorkspaceOpenCommandURLFlag(t *testing.T) {
	originalResolveWorkspaceID := resolveWorkspaceID
	originalOpenWorkspaceURL := openWorkspaceURL
	t.Cleanup(func() {
		resolveWorkspaceID = originalResolveWorkspaceID
		openWorkspaceURL = originalOpenWorkspaceURL
	})

	resolveWorkspaceID = func(context.Context) (string, error) {
		return "789", nil
	}

	browserOpened := false
	openWorkspaceURL = func(ctx context.Context, targetURL string) error {
		browserOpened = true
		return nil
	}

	ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())
	ctx = cmdctx.SetWorkspaceClient(ctx, &databricks.WorkspaceClient{
		Config: &config.Config{
			Host: "https://myworkspace.databricks.com",
		},
	})

	cmd := newWorkspaceOpenCommand()
	cmd.SetContext(ctx)

	var stdout bytes.Buffer
	cmd.SetOut(&stdout)

	require.NoError(t, cmd.Flags().Set("url", "true"))

	err := cmd.RunE(cmd, []string{"jobs", "123"})
	require.NoError(t, err)

	assert.False(t, browserOpened)
	assert.Equal(t, "https://myworkspace.databricks.com/jobs/123?w=789\n", stdout.String())
	assert.Empty(t, stderr.String())
}

func TestWorkspaceOpenCommandWarnsWhenWorkspaceIDLookupFails(t *testing.T) {
	originalResolveWorkspaceID := resolveWorkspaceID
	originalOpenWorkspaceURL := openWorkspaceURL
	t.Cleanup(func() {
		resolveWorkspaceID = originalResolveWorkspaceID
		openWorkspaceURL = originalOpenWorkspaceURL
	})

	resolveWorkspaceID = func(context.Context) (string, error) {
		return "", errors.New("lookup failed")
	}

	openWorkspaceURL = func(ctx context.Context, targetURL string) error {
		return nil
	}

	ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())
	ctx = log.NewContext(ctx, slog.New(handler.NewFriendlyHandler(stderr, &handler.Options{
		Level: log.LevelWarn,
	})))
	ctx = cmdctx.SetWorkspaceClient(ctx, &databricks.WorkspaceClient{
		Config: &config.Config{
			Host: "https://myworkspace.databricks.com",
		},
	})

	cmd := newWorkspaceOpenCommand()
	cmd.SetContext(ctx)

	var stdout bytes.Buffer
	cmd.SetOut(&stdout)

	require.NoError(t, cmd.Flags().Set("url", "true"))

	err := cmd.RunE(cmd, []string{"jobs", "123"})
	require.NoError(t, err)

	assert.Equal(t, "https://myworkspace.databricks.com/jobs/123\n", stdout.String())
	assert.Contains(t, stderr.String(), "Could not determine workspace ID: lookup failed")
}
