package rules

import (
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/permissions"
	"github.com/databricks/cli/libs/iamutil"
	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/databricks/databricks-sdk-go/service/jobs"
)

// The top-level permissions apply to each resource that takes them, when the resource is added: an
// entry the resource has a principal for already is not added, and each other one is added at the
// level the resource type gives its level (permissions.ResourceLevels). The resources of a type
// with no permissions get none, and a list that ends up empty is nil.

func setJobPermissions(
	list []resources.JobPermission, // resources.jobs.*.permissions
	bundlePermissions []resources.Permission, // permissions
) (
	jobPermissions []resources.JobPermission, // resources.jobs.*.permissions
) {
	return addBundlePermissions(list, bundlePermissions, permissions.ResourceLevels["jobs"])
}

// Legacy mode makes the run_as identity the owner of each pipeline before the top-level permissions
// are added: the owner replaces the identity's own entries, which the top-level ones do not reach.
func setPipelinePermissions(
	list []resources.PipelinePermission, // resources.pipelines.*.permissions
	legacy bool, // experimental.use_legacy_run_as
	runAs *jobs.JobRunAs, // run_as
	userName string, // workspace.current_user.userName
	bundlePermissions []resources.Permission, // permissions
) (
	pipelinePermissions []resources.PipelinePermission, // resources.pipelines.*.permissions
	sources [][]int,
) {
	owned, sources := legacyPipelineOwners(list, legacy, runAs, userName)
	if sources == nil {
		sources = identitySources(len(list))
	}
	pipelinePermissions = addBundlePermissions(owned, bundlePermissions, permissions.ResourceLevels["pipelines"])
	for len(sources) < len(pipelinePermissions) {
		sources = append(sources, nil)
	}
	return pipelinePermissions, sources
}

func setExperimentPermissions(
	list []resources.MlflowExperimentPermission, // resources.experiments.*.permissions
	bundlePermissions []resources.Permission, // permissions
) (
	experimentPermissions []resources.MlflowExperimentPermission, // resources.experiments.*.permissions
) {
	return addBundlePermissions(list, bundlePermissions, permissions.ResourceLevels["experiments"])
}

func setModelPermissions(
	list []resources.MlflowModelPermission, // resources.models.*.permissions
	bundlePermissions []resources.Permission, // permissions
) (
	modelPermissions []resources.MlflowModelPermission, // resources.models.*.permissions
) {
	return addBundlePermissions(list, bundlePermissions, permissions.ResourceLevels["models"])
}

func setModelServingEndpointPermissions(
	list []resources.ModelServingEndpointPermission, // resources.model_serving_endpoints.*.permissions
	bundlePermissions []resources.Permission, // permissions
) (
	endpointPermissions []resources.ModelServingEndpointPermission, // resources.model_serving_endpoints.*.permissions
) {
	return addBundlePermissions(list, bundlePermissions, permissions.ResourceLevels["model_serving_endpoints"])
}

func setDashboardPermissions(
	list []resources.Permission, // resources.dashboards.*.permissions
	bundlePermissions []resources.Permission, // permissions
) (
	dashboardPermissions []resources.Permission, // resources.dashboards.*.permissions
) {
	return addBundlePermissions(list, bundlePermissions, permissions.ResourceLevels["dashboards"])
}

func setGenieSpacePermissions(
	list []resources.Permission, // resources.genie_spaces.*.permissions
	bundlePermissions []resources.Permission, // permissions
) (
	spacePermissions []resources.Permission, // resources.genie_spaces.*.permissions
) {
	return addBundlePermissions(list, bundlePermissions, permissions.ResourceLevels["genie_spaces"])
}

func setGenieAgentPermissions(
	list []resources.Permission, // resources.genie_agents.*.permissions
	bundlePermissions []resources.Permission, // permissions
) (
	agentPermissions []resources.Permission, // resources.genie_agents.*.permissions
) {
	return addBundlePermissions(list, bundlePermissions, permissions.ResourceLevels["genie_agents"])
}

func setZeroOpsAgentPermissions(
	list []resources.ZeroOpsAgentPermission, // resources.zero_ops_agents.*.permissions
	bundlePermissions []resources.Permission, // permissions
) (
	agentPermissions []resources.ZeroOpsAgentPermission, // resources.zero_ops_agents.*.permissions
) {
	return addBundlePermissions(list, bundlePermissions, permissions.ResourceLevels["zero_ops_agents"])
}

func setAppPermissions(
	list []resources.AppPermission, // resources.apps.*.permissions
	bundlePermissions []resources.Permission, // permissions
) (
	appPermissions []resources.AppPermission, // resources.apps.*.permissions
) {
	return addBundlePermissions(list, bundlePermissions, permissions.ResourceLevels["apps"])
}

func setSecretScopePermissions(
	list []resources.SecretScopePermission, // resources.secret_scopes.*.permissions
	bundlePermissions []resources.Permission, // permissions
) (
	scopePermissions []resources.SecretScopePermission, // resources.secret_scopes.*.permissions
) {
	return addBundlePermissions(list, bundlePermissions, permissions.ResourceLevels["secret_scopes"])
}

func setAlertPermissions(
	list []resources.Permission, // resources.alerts.*.permissions
	bundlePermissions []resources.Permission, // permissions
) (
	alertPermissions []resources.Permission, // resources.alerts.*.permissions
) {
	return addBundlePermissions(list, bundlePermissions, permissions.ResourceLevels["alerts"])
}

func setSqlWarehousePermissions(
	list []resources.SqlWarehousePermission, // resources.sql_warehouses.*.permissions
	bundlePermissions []resources.Permission, // permissions
) (
	warehousePermissions []resources.SqlWarehousePermission, // resources.sql_warehouses.*.permissions
) {
	return addBundlePermissions(list, bundlePermissions, permissions.ResourceLevels["sql_warehouses"])
}

func setDatabaseInstancePermissions(
	list []resources.Permission, // resources.database_instances.*.permissions
	bundlePermissions []resources.Permission, // permissions
) (
	instancePermissions []resources.Permission, // resources.database_instances.*.permissions
) {
	return addBundlePermissions(list, bundlePermissions, permissions.ResourceLevels["database_instances"])
}

func setPostgresProjectPermissions(
	list []resources.Permission, // resources.postgres_projects.*.permissions
	bundlePermissions []resources.Permission, // permissions
) (
	projectPermissions []resources.Permission, // resources.postgres_projects.*.permissions
) {
	return addBundlePermissions(list, bundlePermissions, permissions.ResourceLevels["postgres_projects"])
}

func setClusterPermissions(
	list []resources.ClusterPermission, // resources.clusters.*.permissions
	bundlePermissions []resources.Permission, // permissions
) (
	clusterPermissions []resources.ClusterPermission, // resources.clusters.*.permissions
) {
	return addBundlePermissions(list, bundlePermissions, permissions.ResourceLevels["clusters"])
}

func setVectorSearchEndpointPermissions(
	list []resources.VectorSearchEndpointPermission, // resources.vector_search_endpoints.*.permissions
	bundlePermissions []resources.Permission, // permissions
) (
	endpointPermissions []resources.VectorSearchEndpointPermission, // resources.vector_search_endpoints.*.permissions
) {
	return addBundlePermissions(list, bundlePermissions, permissions.ResourceLevels["vector_search_endpoints"])
}

func setInstancePoolPermissions(
	list []resources.InstancePoolPermission, // resources.instance_pools.*.permissions
	bundlePermissions []resources.Permission, // permissions
) (
	poolPermissions []resources.InstancePoolPermission, // resources.instance_pools.*.permissions
) {
	return addBundlePermissions(list, bundlePermissions, permissions.ResourceLevels["instance_pools"])
}

// identitySources is the source of each element of a list that is kept as it is.
func identitySources(n int) [][]int {
	sources := make([][]int, n)
	for i := range sources {
		sources[i] = []int{i}
	}
	return sources
}

// addBundlePermissions adds to list the top-level entries whose principal it has no entry for, at
// the level levels gives each of their levels. The principal of an added entry is copied as written.
func addBundlePermissions[P ~resources.PermissionFields[L], L ~string](
	list []P,
	bundlePermissions []resources.Permission,
	levels map[string]string,
) []P {
	existing := make([]resources.Permission, len(list))
	for i, p := range list {
		f := resources.PermissionFields[L](p)
		existing[i] = resources.Permission{
			Level:                iam.PermissionLevel(f.Level),
			UserName:             f.UserName,
			ServicePrincipalName: f.ServicePrincipalName,
			GroupName:            f.GroupName,
		}
	}
	for _, p := range convertPermissions(bundlePermissions, existing, levels) {
		list = append(list, P(resources.PermissionFields[L]{
			Level:                L(p.Level),
			UserName:             p.UserName,
			ServicePrincipalName: p.ServicePrincipalName,
			GroupName:            p.GroupName,
		}))
	}
	if len(list) == 0 {
		return nil
	}
	return list
}

func convertPermissions(
	bundlePermissions []resources.Permission,
	resourcePermissions []resources.Permission,
	lm map[string]string,
) []resources.Permission {
	var converted []resources.Permission
	for _, p := range bundlePermissions {
		level, ok := lm[string(p.Level)]
		// If there is no bundle permission level defined in the map, it means
		// it's not applicable for the resource, therefore skipping
		if !ok {
			continue
		}

		if isPermissionOverlap(p, resourcePermissions) {
			continue
		}

		converted = append(converted, resources.Permission{
			Level:                iam.PermissionLevel(level),
			UserName:             p.UserName,
			GroupName:            p.GroupName,
			ServicePrincipalName: p.ServicePrincipalName,
		})
	}

	return converted
}

func isPermissionOverlap(
	permission resources.Permission,
	resourcePermissions []resources.Permission,
) bool {
	permission.UserName, permission.ServicePrincipalName = iamutil.NormalizePrincipal(permission.UserName, permission.ServicePrincipalName)
	for _, rp := range resourcePermissions {
		rp.UserName, rp.ServicePrincipalName = iamutil.NormalizePrincipal(rp.UserName, rp.ServicePrincipalName)
		if rp.GroupName != "" && rp.GroupName == permission.GroupName {
			return true
		}

		if rp.UserName != "" && rp.UserName == permission.UserName {
			return true
		}

		if rp.ServicePrincipalName != "" && rp.ServicePrincipalName == permission.ServicePrincipalName {
			return true
		}
	}

	return false
}
