package resourcemutator

import (
	"context"
	"slices"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/permissions"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
)

type warnIgnoredBundlePermissions struct{}

// WarnIgnoredBundlePermissions warns about top-level permissions that name no principal or
// more than one. The rules of InitializeResources copy them to the resources, where FixPermissions
// drops them or keeps one principal; it doesn't warn about the copies, which have no location.
// It runs once, after PythonMutator; the rules run again for Python resources.
func WarnIgnoredBundlePermissions() bundle.Mutator {
	return &warnIgnoredBundlePermissions{}
}

func (m *warnIgnoredBundlePermissions) Name() string {
	return "WarnIgnoredBundlePermissions"
}

func (m *warnIgnoredBundlePermissions) Apply(_ context.Context, b *bundle.Bundle) diag.Diagnostics {
	var diags diag.Diagnostics
	for i, p := range b.Config.Permissions {
		// ValidatePermissionLevels rejects these.
		if !slices.Contains(permissions.AllowedLevels, string(p.Level)) {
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
			if level, copied := permissions.ResourceLevels["secret_scopes"][string(p.Level)]; copied && secretScopeHasEntryWithoutPrincipal(b, level) {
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
