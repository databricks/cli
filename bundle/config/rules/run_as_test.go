package rules

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/databricks/databricks-sdk-go/service/pipelines"
	"github.com/databricks/databricks-sdk-go/service/sql"
	"github.com/databricks/databricks-sdk-go/service/zeroops"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func allResourceTypes(t *testing.T) []string {
	// Compute supported resource types based on the `Resources{}` struct.
	var resourceTypes []string
	for f := range reflect.TypeFor[config.Resources]().Fields() {
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		resourceTypes = append(resourceTypes, name)
	}
	slices.Sort(resourceTypes)

	// Assert the total list of resource supported, as a sanity check that using
	// the struct gives us the correct list of all resources supported. Please
	// also update this check when adding a new resource
	require.Equal(
		t, []string{
			"alerts",
			"apps",
			"catalogs",
			"cluster_policies",
			"clusters",
			"dashboards",
			"data_quality_monitors",
			"database_catalogs",
			"database_instances",
			"experiments",
			"external_locations",
			"feature_specs",
			"features",
			"genie_agents",
			"genie_spaces",
			"instance_pools",
			"internal_immutable_snapshots",
			"job_runs",
			"jobs",
			"materialization_sets",
			"mcp_services",
			"model_provider_services",
			"model_services",
			"model_serving_endpoints",
			"models",
			"pipelines",
			"postgres_branches",
			"postgres_catalogs",
			"postgres_data_apis",
			"postgres_databases",
			"postgres_endpoints",
			"postgres_projects",
			"postgres_roles",
			"postgres_snapshot_schedules",
			"postgres_synced_tables",
			"quality_monitors",
			"registered_models",
			"schemas",
			"secret_scopes",
			"secrets",
			"sql_warehouses",
			"synced_database_tables",
			"vector_search_endpoints",
			"vector_search_indexes",
			"volumes",
			"zero_ops_agents",
		},
		resourceTypes,
	)

	return resourceTypes
}

func TestRunAsWorksForAllowedResources(t *testing.T) {
	config := config.Root{
		Workspace: config.Workspace{
			CurrentUser: &config.User{
				User: &iam.User{
					UserName: "alice",
				},
			},
		},
		RunAs: &jobs.JobRunAs{
			UserName: "bob",
		},
		Resources: config.Resources{
			Jobs: map[string]*resources.Job{
				"job_one": {
					JobSettings: jobs.JobSettings{
						Name: "foo",
					},
				},
				"job_two": {
					JobSettings: jobs.JobSettings{
						Name: "bar",
					},
				},
				"job_three": {
					JobSettings: jobs.JobSettings{
						Name: "baz",
					},
				},
			},
			Models: map[string]*resources.MlflowModel{
				"model_one": {},
			},
			RegisteredModels: map[string]*resources.RegisteredModel{
				"registered_model_one": {},
			},
			Experiments: map[string]*resources.MlflowExperiment{
				"experiment_one": {},
			},
			Pipelines: map[string]*resources.Pipeline{
				"pipeline_one": {},
			},
			Alerts: map[string]*resources.Alert{
				"alert_one": {
					AlertV2: sql.AlertV2{
						DisplayName: "alert",
					},
				},
			},
		},
	}

	b := &bundle.Bundle{
		Config: config,
	}

	diags := InitializeResources(t.Context(), b)
	diags = diags.Extend(checkRunAs(*b.Config.RunAs, false, false, "alice", b.Config.Resources))
	assert.NoError(t, diags.Error())

	for _, job := range b.Config.Resources.Jobs {
		assert.Equal(t, "bob", job.RunAs.UserName)
	}

	for _, alert := range b.Config.Resources.Alerts {
		assert.Equal(t, "bob", alert.RunAs.UserName)
	}
}

// Bundle "run_as" has two modes of operation, each with a different set of
// resources that are supported.
// Cases:
//  1. When the bundle "run_as" identity is same as the current deployment
//     identity. In this case all resources are supported.
//  2. When the bundle "run_as" identity is different from the current
//     deployment identity. In this case only a subset of resources are
//     supported. This subset of resources are defined in the allow list below.
//
// To be a part of the allow list, the resource must satisfy one of the following
// two conditions:
//  1. The resource supports setting a run_as identity to a different user
//     from the owner/creator of the resource. For example, jobs.
//  2. Run as semantics do not apply to the resource's current API. For example,
//     experiments or registered models.
//
// Any resource that is not on the allow list cannot be used when the bundle
// run_as is different from the current deployment user. "bundle validate" must
// return an error if such a resource has been defined, and the run_as identity
// is different from the current deployment identity.
//
// If a resource gains run_as support, review this list and the group support
// classification below. Model serving endpoints are excluded. Dashboards are
// allowed when embed_credentials is false and rejected otherwise.
var allowList = []string{
	"alerts",
	"catalogs",
	"clusters",
	"cluster_policies",
	"dashboards",
	"database_catalogs",
	"database_instances",
	"external_locations",
	"synced_database_tables",
	"jobs",
	"materialization_sets",
	"pipelines",
	"models",
	"model_services",
	"mcp_services",
	"model_provider_services",
	"postgres_branches",
	"postgres_catalogs",
	"postgres_data_apis",
	"postgres_databases",
	"postgres_endpoints",
	"postgres_projects",
	"postgres_roles",
	"postgres_snapshot_schedules",
	"postgres_synced_tables",
	"registered_models",
	"experiments",
	"feature_specs",
	"features",
	"genie_agents",
	"genie_spaces",
	"instance_pools",
	"job_runs",
	"internal_immutable_snapshots",
	"schemas",
	"secret_scopes",
	"secrets",
	"sql_warehouses",
	"vector_search_endpoints",
	"vector_search_indexes",
	"volumes",
	"zero_ops_agents",
}

type groupRunAsSupport int

const (
	groupRunAsUnsupported groupRunAsSupport = iota
	groupRunAsSupported
)

// Classify every resource type that exposes a run_as field.
var groupRunAsSupportByResource = map[string]groupRunAsSupport{
	"alerts":          groupRunAsUnsupported,
	"jobs":            groupRunAsSupported,
	"pipelines":       groupRunAsSupported,
	"zero_ops_agents": groupRunAsUnsupported,
}

func TestRunAsGroupSupportClassification(t *testing.T) {
	actual := make(map[string]groupRunAsSupport)
	resourceTypes := reflect.TypeFor[config.Resources]()
	for field := range resourceTypes.Fields() {
		require.Equal(t, reflect.Map, field.Type.Kind(), field.Name)
		require.Equal(t, reflect.Pointer, field.Type.Elem().Kind(), field.Name)
		resourceType := field.Type.Elem().Elem()
		runAsField, ok := resourceType.FieldByName("RunAs")
		if !ok {
			continue
		}

		name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
		require.Equal(t, reflect.Pointer, runAsField.Type.Kind(), name)
		runAsType := runAsField.Type.Elem()
		require.Equal(t, reflect.Struct, runAsType.Kind(), name)
		support := groupRunAsUnsupported
		if _, ok := runAsType.FieldByName("GroupName"); ok {
			support = groupRunAsSupported
		}
		actual[name] = support
	}

	require.Equal(t, groupRunAsSupportByResource, actual)
}

// load parses a configuration for the run_as tests.
func load(t *testing.T, yaml string) *config.Root {
	r, diags := config.LoadFromBytes("databricks.yml", []byte(yaml))
	require.NoError(t, diags.Error())
	return r
}

// A group identity is passed on to the resources that support one and is an error for the others.
func TestRunAsGroupSupportBehavior(t *testing.T) {
	group := &jobs.JobRunAs{GroupName: "group"}
	for resourceType, support := range groupRunAsSupportByResource {
		t.Run(resourceType, func(t *testing.T) {
			r := load(t, fmt.Sprintf("resources:\n  %s: {test: {}}\n", resourceType))
			switch resourceType {
			case "jobs":
				runAs, ok := defaultJobRunAs(group)
				assert.True(t, ok)
				assert.Equal(t, "group", runAs.GroupName)
			case "pipelines":
				runAs, ok := defaultPipelineRunAs(group, false)
				assert.True(t, ok)
				assert.Equal(t, "group", runAs.GroupName)
			case "alerts":
				_, ok := defaultAlertRunAs(group, false)
				assert.False(t, ok)
				assert.ErrorContains(t, checkRunAs(*group, false, false, "deployer", r.Resources).Error(), "run_as.group_name")
			case "zero_ops_agents":
				_, ok := defaultZeroOpsAgentRunAs(group)
				assert.False(t, ok)
				assert.ErrorContains(t, checkZeroOpsAgentRunAs(nil, false, "", group).Error(), "run_as.group_name")
			default:
				t.Fatalf("add a group propagation assertion for %s", resourceType)
			}
			assert.Equal(t, support == groupRunAsSupported, resourceType == "jobs" || resourceType == "pipelines")
		})
	}
}

func TestRunAsErrorForUnsupportedResources(t *testing.T) {
	for _, rt := range allResourceTypes(t) {
		if slices.Contains(allowList, rt) {
			continue
		}
		r := load(t, fmt.Sprintf("resources:\n  %s:\n    foo:\n      path: bar\n", rt))
		diags := checkRunAs(jobs.JobRunAs{UserName: "bob"}, false, false, "alice", r.Resources)
		require.Error(t, diags.Error(), rt)
		assert.Contains(t, diags.Error().Error(), "do not support a setting a run_as user that is different from the owner.\n"+
			"Current identity: alice. Run as identity: bob.\n"+
			"See https://docs.databricks.com/dev-tools/bundles/run-as.html to learn more about the run_as property.", rt)
	}
}

func TestRunAsSupportListsAreComplete(t *testing.T) {
	supported := config.SupportedResources()

	// Every resource type needs an explicit decision: either it accepts a different
	// run_as identity (allowList) or it is rejected (runAsUnsupportedResources).
	for key := range supported {
		inAllowList := slices.Contains(allowList, key)
		inUnsupported := slices.Contains(runAsUnsupportedResources, key)
		assert.NotEqual(t, inAllowList, inUnsupported, "%s must be in exactly one of allowList or runAsUnsupportedResources", key)
	}

	for _, key := range slices.Concat(allowList, runAsUnsupportedResources) {
		_, ok := supported[key]
		assert.True(t, ok, "%s is listed for run_as but is not a supported resource type", key)
	}
}

func TestRunAsNoErrorForSupportedResources(t *testing.T) {
	for _, rt := range allResourceTypes(t) {
		if !slices.Contains(allowList, rt) {
			continue
		}
		r := load(t, fmt.Sprintf("resources:\n  %s:\n    foo:\n      name: bar\n", rt))
		require.NoError(t, checkRunAs(jobs.JobRunAs{UserName: "bob"}, false, false, "alice", r.Resources).Error(), rt)
	}
}

// A run_as names exactly one identity. A null one is not set, and is not checked.
func TestRunAsIdentities(t *testing.T) {
	for _, tc := range []struct {
		runAs     string
		wantError bool
	}{
		{`{}`, true},
		{`{user_name: ""}`, true},
		{`{service_principal_name: ""}`, true},
		{`{group_name: ""}`, true},
		{`{user_name: user}`, false},
		{`{service_principal_name: sp}`, false},
		{`{group_name: group}`, false},
		{`{user_name: "", service_principal_name: "", group_name: ""}`, true},
		{`{user_name: "", service_principal_name: "", group_name: group}`, false},
		{`{user_name: user, service_principal_name: sp}`, true},
		{`{user_name: user, group_name: group}`, true},
		{`{service_principal_name: sp, group_name: group}`, true},
		{`{user_name: user, service_principal_name: sp, group_name: group}`, true},
	} {
		t.Run(tc.runAs, func(t *testing.T) {
			r := load(t, "run_as: "+tc.runAs)
			diags := checkRunAs(*r.RunAs, false, false, "deployer", r.Resources)
			if tc.wantError {
				require.ErrorContains(t, diags.Error(), "run_as section must specify exactly one non-empty identity: user_name, service_principal_name, or group_name")
			} else {
				require.NoError(t, diags.Error())
			}
		})
	}
	assert.Nil(t, load(t, "run_as: null").RunAs)
}

func TestRunAsLegacyGroup(t *testing.T) {
	for _, runAs := range []string{`{group_name: group}`, `{group_name: ""}`} {
		t.Run(runAs, func(t *testing.T) {
			r := load(t, "run_as: "+runAs)
			written := len(r.GetLocationsOfExact(structpath.MustParsePath("run_as.group_name"))) > 0
			require.True(t, written)
			require.ErrorContains(t, checkRunAs(*r.RunAs, true, written, "deployer", r.Resources).Error(), "run_as.group_name is not supported with experimental.use_legacy_run_as")
		})
	}
}

func TestRunAsGroupResources(t *testing.T) {
	group := jobs.JobRunAs{GroupName: "group"}
	assert.ErrorContains(t, checkRunAs(group, false, false, "group", load(t, "resources: {alerts: {test: {}}}").Resources).Error(), "alerts do not support run_as.group_name")
	assert.ErrorContains(t, checkRunAs(group, false, false, "group", load(t, "resources: {model_serving_endpoints: {test: {}}}").Resources).Error(), `Run as identity: group "group"`)
	assert.NoError(t, checkRunAs(group, false, false, "group", load(t, "resources: {alerts: {test: {run_as: {service_principal_name: sp}}}}").Resources).Error())
	assert.ErrorContains(t, checkZeroOpsAgentRunAs(nil, false, "", &group).Error(), "zero_ops_agents do not support run_as.group_name")
	assert.NoError(t, checkZeroOpsAgentRunAs(&zeroops.ExecutionIdentity{ServicePrincipalName: "sp"}, true, "", &group).Error())
}

func TestRunAsZeroOpsAgents(t *testing.T) {
	runAs, ok := defaultZeroOpsAgentRunAs(&jobs.JobRunAs{UserName: "bob@example.com"})
	assert.True(t, ok)
	assert.Equal(t, &zeroops.ExecutionIdentity{UserName: "bob@example.com"}, runAs)
	assert.Equal(t, "run_as is required for ZeroOps agents", checkZeroOpsAgentRunAs(nil, false, "", nil)[0].Summary)
	// An agent's run_as written whole as a reference is checked where the reference points.
	assert.NoError(t, checkZeroOpsAgentRunAs(&zeroops.ExecutionIdentity{}, true, "${var.identity}", nil).Error())
}

func TestRunAsZeroOpsAgentInvalidOverride(t *testing.T) {
	for _, override := range []string{`{}`, `{service_principal_name: ""}`, `{user_name: alice, service_principal_name: sp}`, `{user_nam: alice}`} {
		t.Run(override, func(t *testing.T) {
			r, _ := config.LoadFromBytes("databricks.yml", []byte("resources: {zero_ops_agents: {test: {run_as: "+override+"}}}"))
			agent := r.Resources.ZeroOpsAgents["test"]
			require.NotNil(t, agent.RunAs)
			require.ErrorContains(t, checkZeroOpsAgentRunAs(agent.RunAs, true, "", &jobs.JobRunAs{UserName: "deployer"}).Error(), "exactly one non-empty identity")
		})
	}
}

// A target's run_as replaces the root's whole, and the resources without their own get it.
func TestRunAsGroupInheritance(t *testing.T) {
	for _, tc := range []struct {
		name   string
		root   string
		target string
		want   jobs.JobRunAs
	}{
		{name: "root group", root: `{group_name: group}`, target: `{}`, want: jobs.JobRunAs{GroupName: "group"}},
		{name: "target group replaces user", root: `{user_name: user}`, target: `{run_as: {group_name: group}}`, want: jobs.JobRunAs{GroupName: "group"}},
		{name: "target user replaces group", root: `{group_name: group}`, target: `{run_as: {user_name: user}}`, want: jobs.JobRunAs{UserName: "user"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := load(t, fmt.Sprintf("run_as: %s\ntargets:\n  test: %s\n", tc.root, tc.target))
			_, err := r.MergeTargetOverrides("test", nil)
			require.NoError(t, err)
			assert.Equal(t, &tc.want, r.RunAs)
			job, _ := defaultJobRunAs(r.RunAs)
			assert.Equal(t, &tc.want, job)
			pipeline, _ := defaultPipelineRunAs(r.RunAs, false)
			assert.Equal(t, &pipelines.RunAs{GroupName: tc.want.GroupName, ServicePrincipalName: tc.want.ServicePrincipalName, UserName: tc.want.UserName}, pipeline)
		})
	}
}

// Legacy run_as makes the run_as identity the pipeline's owner; the permissions it keeps keep their
// locations.
func TestRunAsLegacyPipelinePermissionsKeepTheirLocations(t *testing.T) {
	r := load(t, `workspace: {current_user: {userName: deployer}}
experimental: {use_legacy_run_as: true}
run_as: {user_name: runner}
resources:
  pipelines:
    p:
      permissions:
        - {level: CAN_VIEW, user_name: runner}
        - {level: CAN_MANAGE, user_name: other}
`)
	b := &bundle.Bundle{Config: *r}
	otherLocation := b.Config.GetLocation("resources.pipelines.p.permissions[1]")
	require.Equal(t, 9, otherLocation.Line)

	require.NoError(t, InitializeResources(t.Context(), b).Error())

	perms := b.Config.Resources.Pipelines["p"].Permissions
	require.Len(t, perms, 2)
	assert.Equal(t, "other", perms[0].UserName)
	assert.Equal(t, "runner", perms[1].UserName)
	assert.Equal(t, otherLocation, b.Config.GetLocation("resources.pipelines.p.permissions[0]"))
}
