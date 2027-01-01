package resourcemutator

import (
	"context"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle/permissions"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/iamutil"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/databricks-sdk-go/service/iam"
)

var (
	allowedLevels = []string{permissions.CAN_MANAGE, permissions.CAN_VIEW, permissions.CAN_RUN}
	// Map of allowed permission levels to the corresponding permission level of specific resources
	levelsMap = map[string](map[string]string){
		"jobs": {
			permissions.CAN_MANAGE: "CAN_MANAGE",
			permissions.CAN_VIEW:   "CAN_VIEW",
			permissions.CAN_RUN:    "CAN_MANAGE_RUN",
		},
		"pipelines": {
			permissions.CAN_MANAGE: "CAN_MANAGE",
			permissions.CAN_VIEW:   "CAN_VIEW",
			permissions.CAN_RUN:    "CAN_RUN",
		},
		"experiments": {
			permissions.CAN_MANAGE: "CAN_MANAGE",
			permissions.CAN_VIEW:   "CAN_READ",
		},
		"models": {
			permissions.CAN_MANAGE: "CAN_MANAGE",
			permissions.CAN_VIEW:   "CAN_READ",
		},
		"model_serving_endpoints": {
			permissions.CAN_MANAGE: "CAN_MANAGE",
			permissions.CAN_VIEW:   "CAN_VIEW",
			permissions.CAN_RUN:    "CAN_QUERY",
		},
		"dashboards": {
			permissions.CAN_MANAGE: "CAN_MANAGE",
			permissions.CAN_VIEW:   "CAN_READ",
		},
		"genie_spaces": {
			permissions.CAN_MANAGE: "CAN_MANAGE",
			permissions.CAN_VIEW:   "CAN_READ",
		},
		"genie_agents": {
			permissions.CAN_MANAGE: "CAN_MANAGE",
			permissions.CAN_VIEW:   "CAN_READ",
		},
		"zero_ops_agents": {
			permissions.CAN_MANAGE: "CAN_MANAGE",
			permissions.CAN_VIEW:   "CAN_VIEW",
		},
		"apps": {
			permissions.CAN_MANAGE: "CAN_MANAGE",
			permissions.CAN_VIEW:   "CAN_USE",
		},
		"secret_scopes": {
			permissions.CAN_MANAGE: "MANAGE",
			permissions.CAN_VIEW:   "READ",
		},
		"alerts": {
			permissions.CAN_MANAGE: "CAN_MANAGE",
			permissions.CAN_VIEW:   "CAN_READ",
			permissions.CAN_RUN:    "CAN_RUN",
		},
		"sql_warehouses": {
			permissions.CAN_MANAGE: "CAN_MANAGE",
			permissions.CAN_VIEW:   "CAN_VIEW",
			permissions.CAN_RUN:    "CAN_MONITOR",
		},
		"database_instances": {
			permissions.CAN_MANAGE: "CAN_MANAGE",
			permissions.CAN_VIEW:   "CAN_USE",
		},
		"postgres_projects": {
			permissions.CAN_MANAGE: "CAN_MANAGE",
			permissions.CAN_VIEW:   "CAN_USE",
		},
		"clusters": {
			// https://docs.databricks.com/aws/en/security/auth/access-control/#compute-acls
			permissions.CAN_MANAGE: "CAN_MANAGE",
			permissions.CAN_VIEW:   "CAN_ATTACH_TO",
			permissions.CAN_RUN:    "CAN_RESTART",
		},
		"vector_search_endpoints": {
			// https://docs.databricks.com/aws/en/security/auth/access-control/#vector-search-endpoint-acls
			permissions.CAN_MANAGE: "CAN_MANAGE",
			permissions.CAN_VIEW:   "CAN_USE",
		},
		"instance_pools": {
			permissions.CAN_MANAGE: "CAN_MANAGE",
			permissions.CAN_VIEW:   "CAN_ATTACH_TO",
		},
	}
)

type bundlePermissions struct{}

func ApplyBundlePermissions() bundle.Mutator {
	return &bundlePermissions{}
}

func (m *bundlePermissions) Apply(_ context.Context, b *bundle.Bundle) diag.Diagnostics {
	err := validatePermissions(b)
	if err != nil {
		return diag.FromErr(err)
	}

	for _, group := range b.Config.Resources.AllResources() {
		key := group.Description.PluralName
		lm, ok := levelsMap[key]
		if !ok {
			continue
		}

		for _, name := range slices.Sorted(maps.Keys(group.Resources)) {
			field := reflect.ValueOf(group.Resources[name]).Elem().FieldByName("Permissions")
			permissions := readPermissions(field)
			permissions = append(permissions, convertPermissions(
				b.Config.Permissions,
				permissions,
				lm,
			)...)
			writePermissions(field, permissions)
		}
	}

	return nil
}

type warnIgnoredBundlePermissions struct{}

// WarnIgnoredBundlePermissions warns about top-level permissions that name no principal or
// more than one. ApplyBundlePermissions copies them to the resources, where FixPermissions
// drops them or keeps one principal; it doesn't warn about the copies, which have no location.
// It runs once, after PythonMutator; ApplyBundlePermissions runs again for Python resources.
func WarnIgnoredBundlePermissions() bundle.Mutator {
	return &warnIgnoredBundlePermissions{}
}

func (m *warnIgnoredBundlePermissions) Name() string {
	return "WarnIgnoredBundlePermissions"
}

func (m *warnIgnoredBundlePermissions) Apply(_ context.Context, b *bundle.Bundle) diag.Diagnostics {
	var diags diag.Diagnostics
	for i, p := range b.Config.Permissions {
		// validatePermissions rejects these.
		if !slices.Contains(allowedLevels, string(p.Level)) {
			continue
		}
		values := map[string]string{
			"user_name":              p.UserName,
			"service_principal_name": p.ServicePrincipalName,
			"group_name":             p.GroupName,
		}
		field, ignored := choosePrincipal(func(f string) string { return values[f] })
		// The workspace folder permissions get the entry as written; only the resource
		// permissions drop it or keep one principal.
		var summary, detail string
		switch {
		case field == "":
			// Its copy in a secret scope fails validation with a principal error already, unless
			// a Python mutator removed the copy.
			if level, copied := levelsMap["secret_scopes"][string(p.Level)]; copied && secretScopeHasEntryWithoutPrincipal(b, level) {
				continue
			}
			summary, detail = noPrincipalSummary+" for resources", noPrincipalDetail
		case len(ignored) > 0:
			// Secret scopes prefer another principal than the other resources, so don't name one.
			summary, detail = severalPrincipalsSummary, "Resource permissions use only one of them. "+onePrincipalPerEntry
		default:
			continue
		}
		path := structpath.NewPath(nil, "permissions", i)
		d := diag.Warningf("%s", summary)
		d[0].Detail = detail
		d[0].Locations = b.Config.GetLocationsOf(path)
		d[0].Paths = []*structpath.PathNode{path}
		diags = diags.Extend(d)
	}
	return diags
}

// secretScopeHasEntryWithoutPrincipal reports whether a secret scope's final permissions
// hold an entry with the given level and no principal.
func secretScopeHasEntryWithoutPrincipal(b *bundle.Bundle, level string) bool {
	for _, scope := range b.Config.Resources.SecretScopes {
		for _, perm := range scope.Permissions {
			values := map[string]string{
				"user_name":              perm.UserName,
				"service_principal_name": perm.ServicePrincipalName,
				"group_name":             perm.GroupName,
			}
			if field, _ := choosePrincipal(func(f string) string { return values[f] }); string(perm.Level) == level && field == "" {
				return true
			}
		}
	}
	return false
}

// readPermissions converts the permissions field of a resource to []resources.Permission.
// The element type of the field differs between resources, but all have the same fields.
func readPermissions(field reflect.Value) []resources.Permission {
	var permissions []resources.Permission
	for i := range field.Len() {
		p := field.Index(i)
		permissions = append(permissions, resources.Permission{
			Level:                iam.PermissionLevel(p.FieldByName("Level").String()),
			UserName:             p.FieldByName("UserName").String(),
			ServicePrincipalName: p.FieldByName("ServicePrincipalName").String(),
			GroupName:            p.FieldByName("GroupName").String(),
		})
	}
	return permissions
}

// writePermissions sets the permissions field of a resource to permissions.
// An empty list is stored as nil, so that the field is absent from the configuration.
func writePermissions(field reflect.Value, permissions []resources.Permission) {
	if len(permissions) == 0 {
		field.SetZero()
		return
	}

	out := reflect.MakeSlice(field.Type(), len(permissions), len(permissions))
	for i, p := range permissions {
		e := out.Index(i)
		e.FieldByName("Level").SetString(string(p.Level))
		e.FieldByName("UserName").SetString(p.UserName)
		e.FieldByName("ServicePrincipalName").SetString(p.ServicePrincipalName)
		e.FieldByName("GroupName").SetString(p.GroupName)
	}
	field.Set(out)
}

func validatePermissions(b *bundle.Bundle) error {
	for _, p := range b.Config.Permissions {
		if !slices.Contains(allowedLevels, string(p.Level)) {
			return fmt.Errorf("invalid permission level: %s, allowed values: [%s]", p.Level, strings.Join(allowedLevels, ", "))
		}
	}

	return nil
}

func (m *bundlePermissions) Name() string {
	return "ApplyBundlePermissions"
}

func convertPermissions(
	bundlePermissions []resources.Permission,
	resourcePermissions []resources.Permission,
	lm map[string]string,
) []resources.Permission {
	var permissions []resources.Permission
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

		permissions = append(permissions, resources.Permission{
			Level:                iam.PermissionLevel(level),
			UserName:             p.UserName,
			GroupName:            p.GroupName,
			ServicePrincipalName: p.ServicePrincipalName,
		})
	}

	return permissions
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
