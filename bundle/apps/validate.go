package apps

import (
	"context"
	"fmt"
	"reflect"
	"regexp"
	"slices"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structaccess"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/databricks-sdk-go/service/apps"
)

// resourceReferencePattern matches ${resources.<type>.<key>.<field>} variable references.
var resourceReferencePattern = regexp.MustCompile(`\$\{resources\.(\w+)\.([^.]+)\.\w+\}`)

type validate struct{}

func (v *validate) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	var diags diag.Diagnostics
	usedSourceCodePaths := make(map[string]string)

	for key, app := range b.Config.Resources.Apps {
		if app.SourceCodePath == "" && app.GitSource == nil {
			diags = append(diags, diag.Diagnostic{
				Severity:  diag.Error,
				Summary:   "Missing app source code path or git source",
				Detail:    fmt.Sprintf("app resource '%s' should have either source_code_path or git_source field", key),
				Locations: b.Config.GetLocationsOf(structpath.NewPath(nil, "resources", "apps", key)),
			})
			continue
		}

		if app.SourceCodePath != "" && app.GitSource != nil {
			diags = append(diags, diag.Diagnostic{
				Severity:  diag.Error,
				Summary:   "Both source_code_path and git_source fields are set",
				Detail:    fmt.Sprintf("app resource '%s' should have either source_code_path or git_source field, not both", key),
				Locations: b.Config.GetLocationsOf(structpath.NewPath(nil, "resources", "apps", key)),
			})
			continue
		}

		if _, ok := usedSourceCodePaths[app.SourceCodePath]; ok {
			diags = append(diags, diag.Diagnostic{
				Severity:  diag.Error,
				Summary:   "Duplicate app source code path",
				Detail:    fmt.Sprintf("app resource '%s' has the same source code path as app resource '%s', this will lead to the app configuration being overridden by each other", key, usedSourceCodePaths[app.SourceCodePath]),
				Locations: b.Config.GetLocationsOf(structpath.NewPath(nil, "resources", "apps", key, "source_code_path")),
			})
		}
		usedSourceCodePaths[app.SourceCodePath] = key

		diags = diags.Extend(warnForAppResourcePermissions(b, key, app))
	}

	return diags
}

// appResourceRef extracts resource references from an app resource entry.
// When resourceType is empty the reference matches any bundle resource type
// extracted from the variable reference pattern.
func appResourceRef(r apps.AppResource) (appResourceReference, bool) {
	switch {
	case r.Job != nil:
		return appResourceReference{"jobs", r.Job.Id, string(r.Job.Permission)}, true
	case r.SqlWarehouse != nil:
		return appResourceReference{"sql_warehouses", r.SqlWarehouse.Id, string(r.SqlWarehouse.Permission)}, true
	case r.ServingEndpoint != nil:
		return appResourceReference{"model_serving_endpoints", r.ServingEndpoint.Name, string(r.ServingEndpoint.Permission)}, true
	case r.Experiment != nil:
		return appResourceReference{"experiments", r.Experiment.ExperimentId, string(r.Experiment.Permission)}, true
	case r.Postgres != nil:
		if r.Postgres.Branch != "" {
			return appResourceReference{"postgres_projects", r.Postgres.Branch, string(r.Postgres.Permission)}, true
		}
		return appResourceReference{
			"database_instances", r.Postgres.Database, string(r.Postgres.Permission),
		}, true
	case r.UcSecurable != nil:
		return appResourceReference{string(r.UcSecurable.SecurableType), r.UcSecurable.SecurableFullName, string(r.UcSecurable.Permission)}, true
	default:
		return appResourceReference{}, false
	}
}

type appResourceReference struct {
	resourceType string
	refValue     string
	permission   string
}

// permissionPrincipals returns the service_principal_name of every permission entry of
// the resource, and whether the resource has a non-empty permissions list. The entry
// type differs per resource type, so the list is read by path.
func permissionPrincipals(b *bundle.Bundle, refType, resourceKey string) ([]string, bool) {
	list, err := structaccess.Get(&b.Config, structpath.NewPath(nil, "resources", refType, resourceKey, "permissions"))
	if err != nil || list == nil {
		return nil, false
	}
	entries := reflect.ValueOf(list)
	if entries.Kind() != reflect.Slice || entries.Len() == 0 {
		return nil, false
	}
	var out []string
	for i := range entries.Len() {
		name, err := structaccess.Get(entries.Index(i).Interface(), structpath.NewPath(nil, "service_principal_name"))
		if err != nil {
			continue
		}
		if s, ok := name.(string); ok {
			out = append(out, s)
		}
	}
	return out, true
}

// warnForAppResourcePermissions warns when an app references a bundle resource
// that has explicit permissions but doesn't include the app's service principal.
// Without the SP in the permission list, the second deploy will overwrite the
// app-granted permission on the resource.
// See https://github.com/databricks/cli/issues/4309
func warnForAppResourcePermissions(b *bundle.Bundle, appKey string, app *resources.App) diag.Diagnostics {
	var diags diag.Diagnostics

	for _, ar := range app.Resources {
		ref, ok := appResourceRef(ar)
		if !ok {
			continue
		}

		matches := resourceReferencePattern.FindStringSubmatch(ref.refValue)
		if len(matches) < 3 {
			continue
		}
		refType, resourceKey := matches[1], matches[2]

		principals, ok := permissionPrincipals(b, refType, resourceKey)
		if !ok {
			continue
		}

		// The app's service principal is referenced via variable interpolation.
		if slices.Contains(principals, fmt.Sprintf("${resources.apps.%s.service_principal_client_id}", appKey)) {
			continue
		}

		appPath := structpath.NewPath(nil, "resources", "apps", appKey)
		diags = append(diags, diag.Diagnostic{
			Severity: diag.Warning,
			Summary:  fmt.Sprintf("app %q references %s %q which has permissions set. To prevent permission override after deploying the app, please add the app service principal to the %s permissions", appKey, refType, resourceKey, refType),
			Detail: fmt.Sprintf(
				"Add the following section to the %s permissions:\n\n"+
					"  resources:\n"+
					"    %s:\n"+
					"      %s:\n"+
					"        permissions:\n"+
					"          - level: %s\n"+
					"            service_principal_name: ${resources.apps.%s.service_principal_client_id}\n",
				refType,
				refType,
				resourceKey,
				ref.permission,
				appKey,
			),
			Paths:     []*structpath.PathNode{appPath},
			Locations: b.Config.GetLocationsOf(appPath),
		})
	}

	return diags
}

func (v *validate) Name() string {
	return "apps.Validate"
}

func Validate() bundle.Mutator {
	return &validate{}
}
