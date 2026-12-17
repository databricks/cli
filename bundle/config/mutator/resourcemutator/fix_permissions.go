package resourcemutator

import (
	"context"
	"reflect"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/iamutil"
)

const (
	isOwner   = "IS_OWNER"
	canManage = "CAN_MANAGE"
)

// Which resources support IS_OWNER permission.
var hasIsOwner = map[string]bool{
	"jobs":           true,
	"pipelines":      true,
	"sql_warehouses": true,
}

var ignoredResources = map[string]bool{
	"secret_scopes": true,
	// Cluster policies only support CAN_USE; injecting the current user as
	// CAN_MANAGE/IS_OWNER would be rejected by the permissions API.
	"cluster_policies": true,
}

// When processing permissions, we need to implement these constraints:
// 1. There should be no more than one IS_OWNER settings for a given resource.
// 2. We should automatically add IS_OWNER for current user (for resources that support it) or CAN_MANAGE permission.
//    Terraform will do this, so doing this early makes request equal between terraform and direct.
// 3. We prefer to add IS_OWNER, unless there already is one, in which case we fallback to CAN_MANAGE.
// 4. Current user cannot have both CAN_MANAGE and IS_OWNER, we've seen backend failing with
//    "Error: cannot create permissions: Permissions being set for UserName([USERNAME]) are ambiguous"
//    Since terraform adds IS_OWNER permission when there is not one, regardless of CAN_MANAGE presence,
//    he above error can occur. We thus add another bit of logic: we upgrade CAN_MANAGE to IS_OWNER when we can.
// 5. Any given principal should have at most one permission level set.

type fixPermissions struct{}

// This mutator ensures the current user has the correct permissions for deployed resources.
func FixPermissions() bundle.Mutator {
	return &fixPermissions{}
}

func (m *fixPermissions) Name() string {
	return "FixPermissions"
}

func processPermissions(currentUser string, resolve func(string) string) dyn.MapFunc {
	return func(p dyn.Path, v dyn.Value) (dyn.Value, error) {
		// Extract resource type from path: resources.<resource_type>.<resource_name>.permissions
		if len(p) != 4 || p[0].Key() != "resources" || p[3].Key() != "permissions" {
			return v, nil
		}

		resourceType := p[1].Key()
		if ignoredResources[resourceType] {
			return v, nil
		}

		v, err := ensureCurrentUserMgmtPermissions(v, currentUser, resourceType, resolve)
		if err != nil {
			return v, err
		}

		return useMaximumLevel(v, resourceType, resolve)
	}
}

func readUser(v dyn.Value) string {
	userName, _ := dyn.GetValue(v, "user_name").AsString()
	if userName != "" {
		return userName
	}
	servicePrincipalName, _ := dyn.GetValue(v, "service_principal_name").AsString()
	return servicePrincipalName
}

func readPrincipal(v dyn.Value, resolve func(string) string) string {
	user, _ := dyn.GetValue(v, "user_name").AsString()
	sp, _ := dyn.GetValue(v, "service_principal_name").AsString()
	user, sp = iamutil.NormalizePrincipal(user, sp)
	if user != "" {
		return "user_name:" + user
	}
	if sp != "" {
		// A service principal named by a reference to a bundle principal's application ID
		// merges with a literal grant of the principal the reference resolves to.
		return "service_principal_name:" + resolve(sp)
	}
	value, _ := dyn.GetValue(v, "group_name").AsString()
	if value != "" {
		return "group_name:" + value
	}
	return ""
}

func ensureCurrentUserMgmtPermissions(permissions dyn.Value, currentUser, resourceType string, resolve func(string) string) (dyn.Value, error) {
	currentUserHasIsOwner := false
	currentUserIndCanManage := -1
	canAddIsOwner := hasIsOwner[resourceType]

	permissionArray, ok := permissions.AsSequence()
	if !ok {
		return permissions, nil
	}

	// An entry names the deployer when its principal is the deployer or resolves to it,
	// so a grant made through a reference to a bundle principal's application ID counts
	// as the deployer's and no second, literal grant is added for it.
	namesDeployer := func(user string) bool {
		return user == currentUser || resolve(user) == currentUser
	}

	for ind, permission := range permissionArray {
		level, ok := dyn.GetValue(permission, "level").AsString()
		if !ok {
			continue
		}
		user := readUser(permission)
		if level == isOwner {
			canAddIsOwner = false
			if namesDeployer(user) {
				currentUserHasIsOwner = true
			}
		}
		if namesDeployer(user) && level == canManage {
			currentUserIndCanManage = ind
		}
	}

	if currentUserHasIsOwner {
		return dyn.V(permissionArray), nil
	}

	if canAddIsOwner {
		if currentUserIndCanManage >= 0 {
			// Upgrade current user's CAN_MANAGE to IS_OWNER. We do this because terraform will add IS_OWNER if it does not see one
			// and that may confuse backend. We can stop doing it when removed terraform.
			v, _ := dyn.Set(permissionArray[currentUserIndCanManage], "level", dyn.V(isOwner))
			permissionArray[currentUserIndCanManage] = v
		} else {
			permissionArray = append(permissionArray, createPermission(currentUser, isOwner))
		}
		return dyn.V(permissionArray), nil
	}

	if currentUserIndCanManage < 0 {
		permissionArray = append(permissionArray, createPermission(currentUser, canManage))
	}

	return dyn.V(permissionArray), nil
}

func useMaximumLevel(permissions dyn.Value, resourceType string, resolve func(string) string) (dyn.Value, error) {
	permissionArray, ok := permissions.AsSequence()
	if !ok {
		return permissions, nil
	}

	levelPerPrincipal := make(map[string]string)
	maxPermission := make(map[string]dyn.Value)
	var principals []string

	for _, permission := range permissionArray {
		level, _ := dyn.GetValue(permission, "level").AsString()
		if level == "" {
			continue
		}

		principal := readPrincipal(permission, resolve)
		if principal == "" {
			continue
		}
		_, ok = maxPermission[principal]
		if !ok {
			principals = append(principals, principal)
		}
		maxLevel := resources.GetMaxLevel(levelPerPrincipal[principal], level)
		if maxLevel != levelPerPrincipal[principal] {
			maxPermission[principal] = permission
		}
		levelPerPrincipal[principal] = maxLevel
	}

	var newPermissions []dyn.Value

	for _, principal := range principals {
		original := maxPermission[principal]
		level := levelPerPrincipal[principal]
		// Emit the winning declaration under its original field to retain its source location.
		if user, _ := dyn.GetValue(original, "user_name").AsString(); iamutil.IsServicePrincipalName(user) {
			principal = "user_name:" + user
		}
		permission := createPermissionFromPrincipal(principal, level)
		// A declaration that names the merged principal, by its field or by a reference
		// that resolves to it, is kept as it was written.
		if reflect.DeepEqual(original.AsAny(), permission.AsAny()) || readPrincipal(original, resolve) == principal {
			permission = original
		}
		newPermissions = append(newPermissions, permission)
	}

	return dyn.V(newPermissions), nil
}

func createPermission(user, level string) dyn.Value {
	permission := map[string]dyn.Value{
		"level": dyn.V(level),
	}

	// Determine if currentUser is a service principal or user
	if iamutil.IsServicePrincipalName(user) {
		permission["service_principal_name"] = dyn.V(user)
	} else {
		permission["user_name"] = dyn.V(user)
	}

	return dyn.V(permission)
}

func createPermissionFromPrincipal(principal, level string) dyn.Value {
	permission := map[string]dyn.Value{
		"level": dyn.V(level),
	}

	items := strings.SplitN(principal, ":", 2)
	field := items[0]
	value := items[1]
	permission[field] = dyn.V(value)
	return dyn.V(permission)
}

func (m *fixPermissions) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	// CurrentUser is populated by PopulateCurrentUser early in the initialize phase.
	// It can be nil when this mutator runs outside that phase (e.g. NormalizeResources
	// after PythonMutator); there is no user to add as owner, so skip.
	if b.Config.Workspace.CurrentUser == nil {
		return nil
	}
	currentUser := b.Config.Workspace.CurrentUser.UserName
	resolve := newPrincipalResolver(b)

	err := b.Config.Mutate(func(v dyn.Value) (dyn.Value, error) {
		// Use MapByPattern to directly process permissions arrays
		return dyn.MapByPattern(v, dyn.NewPattern(
			dyn.Key("resources"),
			dyn.AnyKey(),
			dyn.AnyKey(),
			dyn.Key("permissions"),
		), processPermissions(currentUser, resolve))
	})

	return diag.FromErr(err)
}

// newPrincipalResolver resolves a permission entry's service_principal_name that references
// a bundle service principal's application ID to the application ID it names: from the
// configuration when the field is set there, and from the deployment state otherwise, so
// grants naming the same principal merge while they are compared. A reference that resolves
// to neither is returned as it is.
func newPrincipalResolver(b *bundle.Bundle) func(string) string {
	return func(raw string) string {
		path, ok := resources.ServicePrincipalApplicationIDReference(raw)
		if !ok {
			return raw
		}
		if v, err := dyn.GetByPath(b.Config.Value(), path); err == nil {
			if appID, ok := v.AsString(); ok && appID != "" {
				return appID
			}
		}
		ready, _ := b.DeploymentBundle.ResolveServicePrincipalPermissions([]resources.Permission{{ServicePrincipalName: raw}})
		if len(ready) == 1 {
			return ready[0].ServicePrincipalName
		}
		return raw
	}
}
