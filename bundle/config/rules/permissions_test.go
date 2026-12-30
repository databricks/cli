package rules

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/mutator"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/permissions"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// This list exists to ensure that the top-level permissions are updated when a resource is added.
// These resources are there because they use grants, not permissions:
var unsupportedPermissionResources = []string{
	"catalogs",
	"external_locations",
	"volumes",
	"schemas",
	"features",
	"materialization_sets",
	"feature_specs",
	"quality_monitors",
	"data_quality_monitors",
	"registered_models",
	"model_services",
	"mcp_services",
	"model_provider_services",
	"database_catalogs",
	"synced_database_tables",
	"postgres_branches",
	"postgres_data_apis",
	"postgres_databases",
	"postgres_endpoints",
	"postgres_catalogs",
	"postgres_roles",
	"postgres_snapshot_schedules",
	"postgres_synced_tables",
	"vector_search_indexes",
	"job_runs",
	"internal_immutable_snapshots",
	"secrets",
	"cluster_policies",
}

// Top-level permissions reach each resource type that takes them, at the level of that type, and
// a principal the resource has already is left as it is.
func TestTopLevelPermissionsApplyToEachType(t *testing.T) {
	b := &bundle.Bundle{
		Config: config.Root{
			Workspace: config.Workspace{
				RootPath: "/Users/foo@bar.test",
			},
			Permissions: []resources.Permission{
				{Level: permissions.CAN_MANAGE, UserName: "TestUser"},
				{Level: permissions.CAN_VIEW, GroupName: "TestGroup"},
				{Level: permissions.CAN_RUN, ServicePrincipalName: "TestServicePrincipal"},
			},
			Resources: config.Resources{
				Jobs: map[string]*resources.Job{
					"job_1": {JobSettings: jobs.JobSettings{Name: "job_1"}},
					"job_2": {JobSettings: jobs.JobSettings{Name: "job_2"}},
				},
				Pipelines: map[string]*resources.Pipeline{
					"pipeline_1": {},
					"pipeline_2": {},
				},
				Models: map[string]*resources.MlflowModel{
					"model_1": {},
					"model_2": {},
				},
				Experiments: map[string]*resources.MlflowExperiment{
					"experiment_1": {},
					"experiment_2": {},
				},
				ModelServingEndpoints: map[string]*resources.ModelServingEndpoint{
					"endpoint_1": {},
					"endpoint_2": {},
				},
				Dashboards: map[string]*resources.Dashboard{
					"dashboard_1": {},
					"dashboard_2": {},
				},
				Apps: map[string]*resources.App{
					"app_1": {},
					"app_2": {},
				},
				VectorSearchEndpoints: map[string]*resources.VectorSearchEndpoint{
					"vs_1": {},
					"vs_2": {},
				},
				InstancePools: map[string]*resources.InstancePool{
					"instance_pool_1": {},
					"instance_pool_2": {},
				},
			},
		},
	}

	require.NoError(t, InitializeResources(t.Context(), b).Error())

	require.Len(t, b.Config.Resources.Jobs["job_1"].Permissions, 3)
	require.Contains(t, b.Config.Resources.Jobs["job_1"].Permissions, resources.JobPermission{Level: "CAN_MANAGE", UserName: "TestUser"})
	require.Contains(t, b.Config.Resources.Jobs["job_1"].Permissions, resources.JobPermission{Level: "CAN_VIEW", GroupName: "TestGroup"})
	require.Contains(t, b.Config.Resources.Jobs["job_1"].Permissions, resources.JobPermission{Level: "CAN_MANAGE_RUN", ServicePrincipalName: "TestServicePrincipal"})

	require.Len(t, b.Config.Resources.Jobs["job_2"].Permissions, 3)
	require.Contains(t, b.Config.Resources.Jobs["job_2"].Permissions, resources.JobPermission{Level: "CAN_MANAGE", UserName: "TestUser"})
	require.Contains(t, b.Config.Resources.Jobs["job_2"].Permissions, resources.JobPermission{Level: "CAN_VIEW", GroupName: "TestGroup"})
	require.Contains(t, b.Config.Resources.Jobs["job_2"].Permissions, resources.JobPermission{Level: "CAN_MANAGE_RUN", ServicePrincipalName: "TestServicePrincipal"})

	require.Len(t, b.Config.Resources.Pipelines["pipeline_1"].Permissions, 3)
	require.Contains(t, b.Config.Resources.Pipelines["pipeline_1"].Permissions, resources.PipelinePermission{Level: "CAN_MANAGE", UserName: "TestUser"})
	require.Contains(t, b.Config.Resources.Pipelines["pipeline_1"].Permissions, resources.PipelinePermission{Level: "CAN_VIEW", GroupName: "TestGroup"})
	require.Contains(t, b.Config.Resources.Pipelines["pipeline_1"].Permissions, resources.PipelinePermission{Level: "CAN_RUN", ServicePrincipalName: "TestServicePrincipal"})

	require.Len(t, b.Config.Resources.Pipelines["pipeline_2"].Permissions, 3)
	require.Contains(t, b.Config.Resources.Pipelines["pipeline_2"].Permissions, resources.PipelinePermission{Level: "CAN_MANAGE", UserName: "TestUser"})
	require.Contains(t, b.Config.Resources.Pipelines["pipeline_2"].Permissions, resources.PipelinePermission{Level: "CAN_VIEW", GroupName: "TestGroup"})
	require.Contains(t, b.Config.Resources.Pipelines["pipeline_2"].Permissions, resources.PipelinePermission{Level: "CAN_RUN", ServicePrincipalName: "TestServicePrincipal"})

	require.Len(t, b.Config.Resources.Models["model_1"].Permissions, 2)
	require.Contains(t, b.Config.Resources.Models["model_1"].Permissions, resources.MlflowModelPermission{Level: "CAN_MANAGE", UserName: "TestUser"})
	require.Contains(t, b.Config.Resources.Models["model_1"].Permissions, resources.MlflowModelPermission{Level: "CAN_READ", GroupName: "TestGroup"})

	require.Len(t, b.Config.Resources.Models["model_2"].Permissions, 2)
	require.Contains(t, b.Config.Resources.Models["model_2"].Permissions, resources.MlflowModelPermission{Level: "CAN_MANAGE", UserName: "TestUser"})
	require.Contains(t, b.Config.Resources.Models["model_2"].Permissions, resources.MlflowModelPermission{Level: "CAN_READ", GroupName: "TestGroup"})

	require.Len(t, b.Config.Resources.Experiments["experiment_1"].Permissions, 2)
	require.Contains(t, b.Config.Resources.Experiments["experiment_1"].Permissions, resources.MlflowExperimentPermission{Level: "CAN_MANAGE", UserName: "TestUser"})
	require.Contains(t, b.Config.Resources.Experiments["experiment_1"].Permissions, resources.MlflowExperimentPermission{Level: "CAN_READ", GroupName: "TestGroup"})

	require.Len(t, b.Config.Resources.Experiments["experiment_2"].Permissions, 2)
	require.Contains(t, b.Config.Resources.Experiments["experiment_2"].Permissions, resources.MlflowExperimentPermission{Level: "CAN_MANAGE", UserName: "TestUser"})
	require.Contains(t, b.Config.Resources.Experiments["experiment_2"].Permissions, resources.MlflowExperimentPermission{Level: "CAN_READ", GroupName: "TestGroup"})

	require.Len(t, b.Config.Resources.ModelServingEndpoints["endpoint_1"].Permissions, 3)
	require.Contains(t, b.Config.Resources.ModelServingEndpoints["endpoint_1"].Permissions, resources.ModelServingEndpointPermission{Level: "CAN_MANAGE", UserName: "TestUser"})
	require.Contains(t, b.Config.Resources.ModelServingEndpoints["endpoint_1"].Permissions, resources.ModelServingEndpointPermission{Level: "CAN_VIEW", GroupName: "TestGroup"})
	require.Contains(t, b.Config.Resources.ModelServingEndpoints["endpoint_1"].Permissions, resources.ModelServingEndpointPermission{Level: "CAN_QUERY", ServicePrincipalName: "TestServicePrincipal"})

	require.Len(t, b.Config.Resources.ModelServingEndpoints["endpoint_2"].Permissions, 3)
	require.Contains(t, b.Config.Resources.ModelServingEndpoints["endpoint_2"].Permissions, resources.ModelServingEndpointPermission{Level: "CAN_MANAGE", UserName: "TestUser"})
	require.Contains(t, b.Config.Resources.ModelServingEndpoints["endpoint_2"].Permissions, resources.ModelServingEndpointPermission{Level: "CAN_VIEW", GroupName: "TestGroup"})
	require.Contains(t, b.Config.Resources.ModelServingEndpoints["endpoint_2"].Permissions, resources.ModelServingEndpointPermission{Level: "CAN_QUERY", ServicePrincipalName: "TestServicePrincipal"})

	require.Len(t, b.Config.Resources.Dashboards["dashboard_1"].Permissions, 2)
	require.Contains(t, b.Config.Resources.Dashboards["dashboard_1"].Permissions, resources.Permission{Level: "CAN_MANAGE", UserName: "TestUser"})
	require.Contains(t, b.Config.Resources.Dashboards["dashboard_1"].Permissions, resources.Permission{Level: "CAN_READ", GroupName: "TestGroup"})

	require.Len(t, b.Config.Resources.Apps["app_1"].Permissions, 2)
	require.Contains(t, b.Config.Resources.Apps["app_1"].Permissions, resources.AppPermission{Level: "CAN_MANAGE", UserName: "TestUser"})
	require.Contains(t, b.Config.Resources.Apps["app_1"].Permissions, resources.AppPermission{Level: "CAN_USE", GroupName: "TestGroup"})

	require.Len(t, b.Config.Resources.VectorSearchEndpoints["vs_1"].Permissions, 2)
	require.Contains(t, b.Config.Resources.VectorSearchEndpoints["vs_1"].Permissions, resources.VectorSearchEndpointPermission{Level: "CAN_MANAGE", UserName: "TestUser"})
	require.Contains(t, b.Config.Resources.VectorSearchEndpoints["vs_1"].Permissions, resources.VectorSearchEndpointPermission{Level: "CAN_USE", GroupName: "TestGroup"})

	require.Len(t, b.Config.Resources.InstancePools["instance_pool_1"].Permissions, 2)
	require.Contains(t, b.Config.Resources.InstancePools["instance_pool_1"].Permissions, resources.InstancePoolPermission{Level: "CAN_MANAGE", UserName: "TestUser"})
	require.Contains(t, b.Config.Resources.InstancePools["instance_pool_1"].Permissions, resources.InstancePoolPermission{Level: "CAN_ATTACH_TO", GroupName: "TestGroup"})
}

// A job keeps the entries of its own for the principals the top-level permissions name, and gets
// the others.
func TestResourcePermissionsOverrideRoot(t *testing.T) {
	b := &bundle.Bundle{
		Config: config.Root{
			Workspace: config.Workspace{
				RootPath: "/Users/foo@bar.test",
			},
			Permissions: []resources.Permission{
				{Level: permissions.CAN_MANAGE, UserName: "TestUser"},
				{Level: permissions.CAN_VIEW, GroupName: "TestGroup"},
			},
			Resources: config.Resources{
				Jobs: map[string]*resources.Job{
					"job_1": {
						JobSettings: jobs.JobSettings{Name: "job_1"},
						Permissions: []resources.JobPermission{{Level: "CAN_VIEW", UserName: "TestUser"}},
					},
					"job_2": {
						JobSettings: jobs.JobSettings{Name: "job_2"},
						Permissions: []resources.JobPermission{{Level: "CAN_VIEW", UserName: "TestUser2"}},
					},
				},
			},
		},
	}

	require.NoError(t, InitializeResources(t.Context(), b).Error())

	require.Contains(t, b.Config.Resources.Jobs["job_1"].Permissions, resources.JobPermission{Level: "CAN_VIEW", UserName: "TestUser"})
	require.Contains(t, b.Config.Resources.Jobs["job_1"].Permissions, resources.JobPermission{Level: "CAN_VIEW", GroupName: "TestGroup"})
	require.Contains(t, b.Config.Resources.Jobs["job_2"].Permissions, resources.JobPermission{Level: "CAN_VIEW", UserName: "TestUser2"})
	require.Contains(t, b.Config.Resources.Jobs["job_2"].Permissions, resources.JobPermission{Level: "CAN_MANAGE", UserName: "TestUser"})
	require.Contains(t, b.Config.Resources.Jobs["job_2"].Permissions, resources.JobPermission{Level: "CAN_VIEW", GroupName: "TestGroup"})
}

// A service principal named by its application ID is the same principal as the user name entry.
func TestResourcePermissionsOverrideRootServicePrincipalUserName(t *testing.T) {
	const principal = "aaaaaaaa-bbbb-4ccc-dddd-eeeeeeeeeeee"
	b := &bundle.Bundle{Config: config.Root{
		Permissions: []resources.Permission{{Level: permissions.CAN_MANAGE, UserName: principal}},
		Resources: config.Resources{Jobs: map[string]*resources.Job{
			"job": {Permissions: []resources.JobPermission{{Level: "CAN_VIEW", ServicePrincipalName: principal}}},
		}},
	}}

	require.NoError(t, InitializeResources(t.Context(), b).Error())
	assert.Equal(t, []resources.JobPermission{{Level: "CAN_VIEW", ServicePrincipalName: principal}}, b.Config.Resources.Jobs["job"].Permissions)
}

// Each resource type takes the top-level permissions at its own level, whether the configuration
// sets them at the root, in the target, or in both, and the resource's own entries win.
func TestResourcePermissionsOverrideDefaultsWithoutWarning(t *testing.T) {
	for resourceType, lm := range permissions.ResourceLevels {
		for _, resourceLayer := range []string{"root", "target"} {
			for _, defaultsLayer := range []string{"root", "target", "both"} {
				t.Run(fmt.Sprintf("%s/resource=%s/defaults=%s", resourceType, resourceLayer, defaultsLayer), func(t *testing.T) {
					resourceConfig := fmt.Sprintf(`
resources:
  %s:
    test:
      permissions:
        - {group_name: principal, level: %s}
        - {user_name: principal, level: %s}
        - {service_principal_name: principal, level: %s}
`, resourceType, lm[permissions.CAN_MANAGE], lm[permissions.CAN_MANAGE], lm[permissions.CAN_MANAGE])
					defaultPermissions := `permissions:
  - {group_name: principal, level: CAN_VIEW}
  - {user_name: principal, level: CAN_VIEW}
  - {service_principal_name: principal, level: CAN_VIEW}
  - {group_name: inherited, level: CAN_VIEW}
`
					rootConfig, targetConfig := "", ""
					switch defaultsLayer {
					case "root":
						rootConfig = defaultPermissions
					case "target":
						targetConfig = defaultPermissions
					case "both":
						rootConfig = "permissions:\n  - {group_name: principal, level: CAN_VIEW}\n"
						targetConfig = defaultPermissions
					}
					if resourceLayer == "root" {
						rootConfig += resourceConfig
					} else {
						targetConfig += resourceConfig
					}
					yaml := rootConfig + "\ntargets:\n  test:\n    default: true\n" + "    " + strings.ReplaceAll(strings.TrimSpace(targetConfig), "\n", "\n    ") + "\n"
					root, diags := config.LoadFromBytes("databricks.yml", []byte(yaml))
					require.Empty(t, diags)
					b := &bundle.Bundle{Config: *root}
					diags = bundle.ApplySeq(t.Context(), b, mutator.SelectTarget("test"))
					require.Empty(t, diags)
					require.NoError(t, InitializeResources(t.Context(), b).Error())
					actual := permissionsAsAny(&b.Config, resourceType, "test")
					assert.Equal(t, []any{
						map[string]any{"group_name": "principal", "level": lm[permissions.CAN_MANAGE]},
						map[string]any{"user_name": "principal", "level": lm[permissions.CAN_MANAGE]},
						map[string]any{"service_principal_name": "principal", "level": lm[permissions.CAN_MANAGE]},
						map[string]any{"group_name": "inherited", "level": lm[permissions.CAN_VIEW]},
					}, actual)
				})
			}
		}
	}
}

// Top-level permissions are resolved before they are applied: a reference in them, or a variable
// that holds them, gives the resources the values it resolves to.
func TestPermissionDefaultsVariableResolution(t *testing.T) {
	for _, tc := range []struct {
		name   string
		root   string
		target string
	}{
		{name: "target literal", target: `[{group_name: "${var.group}", level: CAN_VIEW}]`},
		{name: "target reference", target: "${var.acl}"},
		{name: "null root", root: "null", target: "${var.acl}"},
		{name: "resource narrows target", target: `[{group_name: developers, level: CAN_MANAGE}]`},
		{name: "target entry reference", target: "[\"${var.acl_entry}\"]"},
		{name: "root reference", root: "${var.acl}"},
		{name: "root literal", root: `[{group_name: "${var.group}", level: CAN_VIEW}]`},
		{name: "both literals", root: `[{group_name: "${var.group}", level: CAN_VIEW}]`, target: `[{group_name: "${var.group}", level: CAN_VIEW}]`},
		{name: "reference overrides reference", root: "${var.unused_acl}", target: "${var.acl}"},
		{name: "null target", root: "${var.acl}", target: "null"},
		{name: "empty target", root: `[{group_name: "${var.group}", level: CAN_VIEW}]`, target: "[]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			yaml := `
variables:
  group:
    default: developers
  acl:
    type: complex
    default:
      - {group_name: "${var.group}", level: CAN_VIEW}
  acl_entry:
    type: complex
    default: {group_name: "${var.group}", level: CAN_VIEW}
  unused_acl:
    type: complex
    default:
      - {group_name: overridden, level: CAN_MANAGE}
resources:
  jobs:
    test:
      permissions:
        - {group_name: developers, level: CAN_MANAGE_RUN}
`
			if tc.root != "" {
				yaml += "permissions: " + tc.root + "\n"
			}
			yaml += "targets:\n  test:\n    default: true\n"
			if tc.target != "" {
				yaml += "    permissions: " + tc.target + "\n"
			}
			root, diags := config.LoadFromBytes("databricks.yml", []byte(yaml))
			require.Empty(t, diags)
			b := &bundle.Bundle{Config: *root}
			diags = bundle.ApplySeq(t.Context(), b,
				mutator.SelectTarget("test"), mutator.SetVariables(),
				mutator.ResolveVariableReferencesWithoutResources(),
			)
			require.Empty(t, diags)
			require.NoError(t, InitializeResources(t.Context(), b).Error())
			assert.Equal(t, []resources.JobPermission{{GroupName: "developers", Level: "CAN_MANAGE_RUN"}}, b.Config.Resources.Jobs["test"].Permissions)
		})
	}
}

// A job with no permissions and one with an empty list both end up with none.
func TestTopLevelPermissionsEmpty(t *testing.T) {
	b := &bundle.Bundle{
		Config: config.Root{
			Resources: config.Resources{
				Jobs: map[string]*resources.Job{
					"empty": {
						JobSettings: jobs.JobSettings{Name: "empty"},
						Permissions: []resources.JobPermission{},
					},
					"unset": {
						JobSettings: jobs.JobSettings{Name: "unset"},
					},
				},
			},
		},
	}

	require.NoError(t, InitializeResources(t.Context(), b).Error())
	for _, name := range []string{"empty", "unset"} {
		require.Nil(t, b.Config.Resources.Jobs[name].Permissions)
	}
}

// Every resource type that has permissions is either in the level table or in the list of types
// that use grants, so that a new type gets a decision.
func TestAllResourcesExplicitlyDefinedForPermissionsSupport(t *testing.T) {
	r := config.Resources{}

	for _, resource := range unsupportedPermissionResources {
		_, ok := permissions.ResourceLevels[resource]
		assert.False(t, ok, "Resource %s is defined in both permissions.ResourceLevels and unsupportedPermissionResources", resource)
	}

	for _, resource := range r.AllResources() {
		_, ok := permissions.ResourceLevels[resource.Description.PluralName]
		if !slices.Contains(unsupportedPermissionResources, resource.Description.PluralName) && !ok {
			assert.Fail(t, fmt.Sprintf("Resource %s is not explicitly defined in permissions.ResourceLevels or unsupportedPermissionResources", resource.Description.PluralName))
		}
	}
}

// permissionsAsAny returns the permissions of a resource as a list of maps with the fields that are set.
func permissionsAsAny(r *config.Root, resourceType, name string) []any {
	var out []any
	r.Resources.IterateAllPermissions(func(typ, n string, perms config.PermissionList) bool {
		if typ != resourceType || n != name {
			return true
		}
		for i := range perms.Len() {
			p := perms.At(i)
			m := map[string]any{"level": string(p.Level)}
			for k, v := range map[string]string{"group_name": p.GroupName, "user_name": p.UserName, "service_principal_name": p.ServicePrincipalName} {
				if v != "" {
					m[k] = v
				}
			}
			out = append(out, m)
		}
		return false
	})
	return out
}
