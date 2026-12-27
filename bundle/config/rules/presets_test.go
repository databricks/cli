package rules_test

import (
	"reflect"
	"slices"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/config/rules"
	"github.com/databricks/cli/bundle/internal/bundletest"
	"github.com/databricks/cli/libs/tags"
	sdkconfig "github.com/databricks/databricks-sdk-go/config"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/databricks/databricks-sdk-go/service/ml"
	"github.com/databricks/databricks-sdk-go/service/sql"
	"github.com/databricks/databricks-sdk-go/service/zeroops"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// applyPresets runs the development defaults and the presets, in the order the initialize phase
// runs them.
func applyPresets(t *testing.T, b *bundle.Bundle) {
	t.Helper()
	require.NoError(t, rules.TargetMode(t.Context(), b).Error())
	require.NoError(t, rules.Presets(t.Context(), b).Error())
	require.NoError(t, rules.PresetTitles(t.Context(), b).Error())
}

func TestProcessTargetModeDevelopment(t *testing.T) {
	b := bundletest.PresetsBundle(config.Development)

	applyPresets(t, b)

	// Job 1
	assert.Equal(t, "[dev lennart] job1", b.Config.Resources.Jobs["job1"].Name)
	assert.Equal(t, "tag", b.Config.Resources.Jobs["job1"].Tags["existing"])
	assert.Equal(t, "lennart", b.Config.Resources.Jobs["job1"].Tags["dev"])
	assert.Equal(t, jobs.PauseStatusPaused, b.Config.Resources.Jobs["job1"].Schedule.PauseStatus)

	// Job 2
	assert.Equal(t, "[dev lennart] job2", b.Config.Resources.Jobs["job2"].Name)
	assert.Equal(t, "lennart", b.Config.Resources.Jobs["job2"].Tags["dev"])
	assert.Equal(t, jobs.PauseStatusUnpaused, b.Config.Resources.Jobs["job2"].Schedule.PauseStatus)

	// Pipeline 1
	assert.Equal(t, "[dev lennart] pipeline1", b.Config.Resources.Pipelines["pipeline1"].Name)
	assert.False(t, b.Config.Resources.Pipelines["pipeline1"].Continuous) //nolint:staticcheck // SA1019: pipeline continuous is deprecated in the SDK but remains a supported bundle config field
	assert.True(t, b.Config.Resources.Pipelines["pipeline1"].Development) //nolint:staticcheck // SA1019: pipeline development is deprecated in the SDK but remains a supported bundle config field

	// Experiment 1
	assert.Equal(t, "/Users/lennart.kats@databricks.com/[dev lennart] experiment1", b.Config.Resources.Experiments["experiment1"].Name)
	assert.Contains(t, b.Config.Resources.Experiments["experiment1"].Tags, ml.ExperimentTag{Key: "dev", Value: "lennart"})
	assert.Equal(t, "dev", b.Config.Resources.Experiments["experiment1"].CreateExperiment.Tags[0].Key)

	// Experiment 2
	assert.Equal(t, "[dev lennart] experiment2", b.Config.Resources.Experiments["experiment2"].Name)
	assert.Contains(t, b.Config.Resources.Experiments["experiment2"].Tags, ml.ExperimentTag{Key: "dev", Value: "lennart"})

	// Model 1
	assert.Equal(t, "[dev lennart] model1", b.Config.Resources.Models["model1"].Name)
	assert.Contains(t, b.Config.Resources.Models["model1"].Tags, ml.ModelTag{Key: "dev", Value: "lennart"})

	// Model serving endpoint 1
	assert.Equal(t, "dev_lennart_servingendpoint1", b.Config.Resources.ModelServingEndpoints["servingendpoint1"].Name)

	// Vector search endpoint 1: name is the primary key, so it must not be prefixed.
	assert.Equal(t, "vs_endpoint1", b.Config.Resources.VectorSearchEndpoints["vs_endpoint1"].Name)

	// Vector search index 1: name is the primary key, so it must not be prefixed.
	assert.Equal(t, "main.default.vs_index1", b.Config.Resources.VectorSearchIndexes["vs_index1"].Name)

	// Registered model 1
	assert.Equal(t, "dev_lennart_registeredmodel1", b.Config.Resources.RegisteredModels["registeredmodel1"].Name)

	// Quality Monitor 1
	assert.Equal(t, "qualityMonitor1", b.Config.Resources.QualityMonitors["qualityMonitor1"].TableName)
	assert.Nil(t, b.Config.Resources.QualityMonitors["qualityMonitor2"].Schedule)
	assert.Equal(t, catalog.MonitorCronSchedulePauseStatusUnpaused, b.Config.Resources.QualityMonitors["qualityMonitor3"].Schedule.PauseStatus)
	assert.Nil(t, b.Config.Resources.DataQualityMonitors["dataQualityMonitor2"].DataProfilingConfig.Schedule)

	// Schema 1
	assert.Equal(t, "dev_lennart_schema1", b.Config.Resources.Schemas["schema1"].Name)

	// Clusters
	assert.Equal(t, "[dev lennart] cluster1", b.Config.Resources.Clusters["cluster1"].ClusterName)

	// Instance pools
	assert.Equal(t, "[dev lennart] instance_pool1", b.Config.Resources.InstancePools["instance_pool1"].InstancePoolName)

	// Dashboards
	assert.Equal(t, "[dev lennart] dashboard1", b.Config.Resources.Dashboards["dashboard1"].DisplayName)

	// Genie Spaces
	assert.Equal(t, "[dev lennart] geniespace1", b.Config.Resources.GenieSpaces["geniespace1"].Title)

	// Genie Agents
	assert.Equal(t, "[dev lennart] genieagent1", b.Config.Resources.GenieAgents["genieagent1"].DisplayName)

	// ZeroOps Agent 1: no pause status set - should be paused
	assert.Equal(t, "[dev lennart] zeroopsagent1", b.Config.Resources.ZeroOpsAgents["zeroopsagent1"].DisplayName)
	assert.Equal(t, zeroops.ZeroOpsAgentPauseStatusPaused, b.Config.Resources.ZeroOpsAgents["zeroopsagent1"].PauseStatus)

	// ZeroOps Agent 2: explicitly unpaused - should remain unpaused
	assert.Equal(t, "[dev lennart] zeroopsagent2", b.Config.Resources.ZeroOpsAgents["zeroopsagent2"].DisplayName)
	assert.Equal(t, zeroops.ZeroOpsAgentPauseStatusUnpaused, b.Config.Resources.ZeroOpsAgents["zeroopsagent2"].PauseStatus)

	// Alert 1: has schedule without pause status set - should be paused
	assert.Equal(t, "[dev lennart] alert1", b.Config.Resources.Alerts["alert1"].DisplayName)
	assert.Equal(t, sql.SchedulePauseStatusPaused, b.Config.Resources.Alerts["alert1"].Schedule.PauseStatus)

	// Alert 2: has schedule with pause status already set to unpaused - should remain unpaused
	assert.Equal(t, "[dev lennart] alert2", b.Config.Resources.Alerts["alert2"].DisplayName)
	assert.Equal(t, sql.SchedulePauseStatusUnpaused, b.Config.Resources.Alerts["alert2"].Schedule.PauseStatus)

	// Alert 3: no schedule - pause status should remain empty
	assert.Equal(t, "[dev lennart] alert3", b.Config.Resources.Alerts["alert3"].DisplayName)
	assert.Empty(t, b.Config.Resources.Alerts["alert3"].Schedule.PauseStatus)
}

func TestProcessTargetModeDevelopmentTagNormalizationForAws(t *testing.T) {
	b := bundletest.PresetsBundle(config.Development)
	b.Tagging = tags.ForCloud(&sdkconfig.Config{
		Host: "https://dbc-XXXXXXXX-YYYY.cloud.databricks.com/",
	})

	b.Config.Workspace.CurrentUser.ShortName = "Héllö wörld?!"
	applyPresets(t, b)

	// Assert that tag normalization took place.
	assert.Equal(t, "Hello world__", b.Config.Resources.Jobs["job1"].Tags["dev"])
}

func TestProcessTargetModeDevelopmentTagNormalizationForAzure(t *testing.T) {
	b := bundletest.PresetsBundle(config.Development)
	b.Tagging = tags.ForCloud(&sdkconfig.Config{
		Host: "https://adb-xxx.y.azuredatabricks.net/",
	})

	b.Config.Workspace.CurrentUser.ShortName = "Héllö wörld?!"
	applyPresets(t, b)

	// Assert that tag normalization took place (Azure allows more characters than AWS).
	assert.Equal(t, "Héllö wörld?!", b.Config.Resources.Jobs["job1"].Tags["dev"])
}

func TestProcessTargetModeDevelopmentTagNormalizationForGcp(t *testing.T) {
	b := bundletest.PresetsBundle(config.Development)
	b.Tagging = tags.ForCloud(&sdkconfig.Config{
		Host: "https://123.4.gcp.databricks.com/",
	})

	b.Config.Workspace.CurrentUser.ShortName = "Héllö wörld?!"
	applyPresets(t, b)

	// Assert that tag normalization took place.
	assert.Equal(t, "Hello_world", b.Config.Resources.Jobs["job1"].Tags["dev"])
}

func TestProcessTargetModeDefault(t *testing.T) {
	b := bundletest.PresetsBundle("")

	applyPresets(t, b)
	assert.Equal(t, "job1", b.Config.Resources.Jobs["job1"].Name)
	assert.Equal(t, "pipeline1", b.Config.Resources.Pipelines["pipeline1"].Name)
	assert.False(t, b.Config.Resources.Pipelines["pipeline1"].Development) //nolint:staticcheck // SA1019: pipeline development is deprecated in the SDK but remains a supported bundle config field
	assert.Equal(t, "servingendpoint1", b.Config.Resources.ModelServingEndpoints["servingendpoint1"].Name)
	assert.Equal(t, "registeredmodel1", b.Config.Resources.RegisteredModels["registeredmodel1"].Name)
	assert.Equal(t, "qualityMonitor1", b.Config.Resources.QualityMonitors["qualityMonitor1"].TableName)
	assert.Equal(t, "catalog1", b.Config.Resources.Catalogs["catalog1"].Name)
	assert.Equal(t, "schema1", b.Config.Resources.Schemas["schema1"].Name)
	assert.Equal(t, "volume1", b.Config.Resources.Volumes["volume1"].Name)
	assert.Equal(t, "catalog1.schema1.feature1", b.Config.Resources.Features["feature1"].FullName)
	assert.Equal(t, "catalog1.schema1.feature_spec1", b.Config.Resources.FeatureSpecs["feature_spec1"].Name)
	assert.Equal(t, "cluster1", b.Config.Resources.Clusters["cluster1"].ClusterName)
	assert.Equal(t, "instance_pool1", b.Config.Resources.InstancePools["instance_pool1"].InstancePoolName)
	assert.Equal(t, "sql_warehouse1", b.Config.Resources.SqlWarehouses["sql_warehouse1"].Name)
}

// Make sure that we have test coverage for all resource types
func TestAllResourcesMocked(t *testing.T) {
	b := bundletest.PresetsBundle(config.Development)
	resources := reflect.ValueOf(b.Config.Resources)

	for i := range resources.NumField() {
		field := resources.Field(i)
		if field.Kind() == reflect.Map {
			assert.True(
				t,
				!field.IsNil() && field.Len() > 0,
				"the presets rules should support '%s' (please add it to presets.go and extend the test suite)",
				resources.Type().Field(i).Name,
			)
		}
	}
}

// TestAppropriateResourcesAreRenamed checks that every resource with a user-facing
// Name field is renamed by dev-mode / presets.name_prefix, except for an
// explicit carve-out list. The carve-out applies to resources whose Name is
// the API primary key / object id (not a display name) — prefixing those
// would change the resource's identity rather than its label.
func TestAppropriateResourcesAreRenamed(t *testing.T) {
	b := bundletest.PresetsBundle(config.Development)

	notRenamedFields := []reflect.Type{
		reflect.TypeFor[*resources.Catalog](),
		reflect.TypeFor[*resources.ExternalLocation](),
		reflect.TypeFor[*resources.Volume](),
		reflect.TypeFor[*resources.VectorSearchEndpoint](),
		reflect.TypeFor[*resources.VectorSearchIndex](),
	}

	// Resources whose Name is server-generated or otherwise not a user-facing
	// label, so the rename matrix doesn't apply. Reflection still finds a
	// Name field on these via embedded SDK types, hence the explicit skip.
	notUserNamed := []string{
		"Apps",
		"Features",
		"GenieAgents",
		"FeatureSpecs",
		"SecretScopes",
		"Secrets",
		"DatabaseInstances",
		"DatabaseCatalogs",
		"SyncedDatabaseTables",
		"PostgresProjects",
		"PostgresBranches",
		"PostgresEndpoints",
		"PostgresCatalogs",
		"PostgresDatabases",
		"PostgresSyncedTables",
		"ZeroOpsAgents",
	}

	applyPresets(t, b)

	resources := reflect.ValueOf(b.Config.Resources)
	for i := range resources.NumField() {
		field := resources.Field(i)
		if field.Kind() != reflect.Map {
			continue
		}
		resourceType := resources.Type().Field(i).Name
		if slices.Contains(notUserNamed, resourceType) {
			continue
		}
		for _, key := range field.MapKeys() {
			resource := field.MapIndex(key)
			nameField := resource.Elem().FieldByName("Name")
			if !nameField.IsValid() || nameField.Kind() != reflect.String {
				continue
			}

			if slices.Contains(notRenamedFields, resource.Type()) {
				assert.NotContains(t, nameField.String(), "dev", "process_target_mode should not rename '%s' in '%s'", key, resourceType)
			} else {
				assert.Contains(t, nameField.String(), "dev", "process_target_mode should rename '%s' in '%s'", key, resourceType)
			}
		}
	}
}

func TestDisableLocking(t *testing.T) {
	ctx := t.Context()
	b := bundletest.PresetsBundle(config.Development)

	require.NoError(t, rules.TargetMode(ctx, b).Error())

	assert.False(t, b.Config.Bundle.Deployment.Lock.IsEnabled())
}

func TestDisableLockingDisabled(t *testing.T) {
	ctx := t.Context()
	b := bundletest.PresetsBundle(config.Development)
	explicitlyEnabled := true
	b.Config.Bundle.Deployment.Lock.Enabled = &explicitlyEnabled

	require.NoError(t, rules.TargetMode(ctx, b).Error())
	assert.True(t, b.Config.Bundle.Deployment.Lock.IsEnabled(), "Deployment lock should remain enabled in development mode when explicitly enabled")
}

func TestPrefixAlreadySet(t *testing.T) {
	b := bundletest.PresetsBundle(config.Development)
	b.Config.Presets.NamePrefix = "custom_lennart_deploy_"

	applyPresets(t, b)

	assert.Equal(t, "custom_lennart_deploy_job1", b.Config.Resources.Jobs["job1"].Name)
}

func TestTagsAlreadySet(t *testing.T) {
	b := bundletest.PresetsBundle(config.Development)
	b.Config.Presets.Tags = map[string]string{
		"custom": "tag",
		"dev":    "foo",
	}

	applyPresets(t, b)

	assert.Equal(t, "tag", b.Config.Resources.Jobs["job1"].Tags["custom"])
	assert.Equal(t, "foo", b.Config.Resources.Jobs["job1"].Tags["dev"])
}

func TestTagsNil(t *testing.T) {
	b := bundletest.PresetsBundle(config.Development)
	b.Config.Presets.Tags = nil

	applyPresets(t, b)

	assert.Equal(t, "lennart", b.Config.Resources.Jobs["job2"].Tags["dev"])
}

func TestTagsEmptySet(t *testing.T) {
	b := bundletest.PresetsBundle(config.Development)
	b.Config.Presets.Tags = map[string]string{}

	applyPresets(t, b)

	assert.Equal(t, "lennart", b.Config.Resources.Jobs["job2"].Tags["dev"])
}

func TestJobsMaxConcurrentRunsAlreadySet(t *testing.T) {
	b := bundletest.PresetsBundle(config.Development)
	b.Config.Presets.JobsMaxConcurrentRuns = 10

	applyPresets(t, b)

	assert.Equal(t, 10, b.Config.Resources.Jobs["job1"].MaxConcurrentRuns)
}

func TestJobsMaxConcurrentRunsDisabled(t *testing.T) {
	b := bundletest.PresetsBundle(config.Development)
	b.Config.Presets.JobsMaxConcurrentRuns = 1

	applyPresets(t, b)

	assert.Equal(t, 1, b.Config.Resources.Jobs["job1"].MaxConcurrentRuns)
}

func TestPipelinesDevelopmentDisabled(t *testing.T) {
	b := bundletest.PresetsBundle(config.Development)
	notEnabled := false
	b.Config.Presets.PipelinesDevelopment = &notEnabled

	applyPresets(t, b)

	assert.False(t, b.Config.Resources.Pipelines["pipeline1"].Development) //nolint:staticcheck // SA1019: pipeline development is deprecated in the SDK but remains a supported bundle config field
}

func TestPresetsSkipsNilQualityMonitors(t *testing.T) {
	b := &bundle.Bundle{
		Config: config.Root{
			Presets: config.Presets{
				TriggerPauseStatus: config.Paused,
			},
			Resources: config.Resources{
				QualityMonitors: map[string]*resources.QualityMonitor{
					// Python-generated configs can contain null resource entries that
					// bypass AllResourcesHaveValues, so the presets must skip them.
					"nil_monitor": nil,
					"monitor": {
						TableName: "monitor",
						CreateMonitor: catalog.CreateMonitor{
							OutputSchemaName: "catalog.schema",
							Schedule:         &catalog.MonitorCronSchedule{},
						},
					},
				},
			},
		},
	}

	require.NoError(t, rules.Presets(t.Context(), b).Error())
	assert.Nil(t, b.Config.Resources.QualityMonitors["monitor"].Schedule)
}

func TestPresetsZeroOpsAgentsUnpaused(t *testing.T) {
	b := &bundle.Bundle{Config: config.Root{
		Presets: config.Presets{TriggerPauseStatus: config.Unpaused},
		Resources: config.Resources{
			ZeroOpsAgents: map[string]*resources.ZeroOpsAgent{
				"nil_agent": nil,
				"agent":     {DisplayName: "agent"},
			},
		},
	}}

	require.NoError(t, rules.Presets(t.Context(), b).Error())
	assert.Equal(t, zeroops.ZeroOpsAgentPauseStatusUnpaused, b.Config.Resources.ZeroOpsAgents["agent"].PauseStatus)
}
