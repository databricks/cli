package validate

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/internal/validation/generated"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/dynvar"
	"github.com/databricks/cli/libs/structs/structpath"
)

type required struct{}

func Required() bundle.Mutator {
	return &required{}
}

func (f *required) Name() string {
	return "validate:required"
}

// Warn for missing fields, based on annotations in the Go SDK / OpenAPI spec.
func warnForMissingFields(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	diags := diag.Diagnostics{}

	err := WalkMissingRequiredFields(b.Config.Value(), func(p dyn.Path, v dyn.Value, field string) {
		diags = diags.Append(diag.Diagnostic{
			Severity:  diag.Warning,
			Summary:   fmt.Sprintf("required field %q is not set", field),
			Locations: v.Locations(),
			Paths:     dyn.ToStructPaths(p),
		})
	})
	if err != nil {
		return diag.FromErr(err)
	}

	sortDiagnostics(diags)

	return diags
}

// WalkMissingRequiredFields calls fn for every field that the Go SDK / OpenAPI spec
// marks as required of the value at p in root and that the value leaves out.
func WalkMissingRequiredFields(root dyn.Value, fn func(p dyn.Path, v dyn.Value, field string)) error {
	// Generate prefix tree for all required fields.
	trie := &dyn.TrieNode{}
	for k := range generated.RequiredFields {
		pattern, err := dyn.NewPatternFromString(k)
		if err != nil {
			return fmt.Errorf("invalid pattern %q for required field validation: %w", k, err)
		}

		err = trie.Insert(pattern)
		if err != nil {
			return fmt.Errorf("failed to insert pattern %q into trie: %w", k, err)
		}
	}

	return dyn.WalkReadOnly(root, func(p dyn.Path, v dyn.Value) error {
		// If the path is not found in the prefix tree, we do not need to validate any required
		// fields in it.
		pattern, ok := trie.SearchPath(p)
		if !ok {
			return nil
		}

		// A pure reference (e.g. "${resources.jobs.base.schedule}") has no fields of its own;
		// the referenced value is checked where it is defined.
		if s, ok := v.AsString(); ok && dynvar.IsPureVariableReference(s) {
			return nil
		}

		// A null optional field (e.g. a job's "schedule: null") converts to a nil pointer and is not
		// sent, so its children are not checked. A null required non-pointer block (e.g. an alert's
		// "schedule") is sent as a zero struct; the parent's "required field" warning covers it.
		// Null map entries and sequence items (wildcard pattern components) are still checked:
		// they become zero-valued elements.
		if v.Kind() == dyn.KindNil {
			if _, key := pattern.SplitKey(); key != "" {
				return nil
			}
		}

		fields := generated.RequiredFields[pattern.String()]
		for _, field := range fields {
			vv := v.Get(field)
			if vv.Kind() == dyn.KindInvalid || vv.Kind() == dyn.KindNil {
				fn(p, v, field)
			}
		}
		return nil
	})
}

// sortDiagnostics orders diagnostics deterministically, since they are collected
// by walking maps with random iteration order.
func sortDiagnostics(diags diag.Diagnostics) {
	slices.SortFunc(diags, func(a, b diag.Diagnostic) int {
		// First sort by summary
		if n := cmp.Compare(a.Summary, b.Summary); n != 0 {
			return n
		}

		// Then sort by locations as a tie breaker if summaries are the same.
		if n := cmp.Compare(fmt.Sprintf("%v", a.Locations), fmt.Sprintf("%v", b.Locations)); n != 0 {
			return n
		}

		// Sibling entries can share a location; fall back to path for a stable order.
		return cmp.Compare(fmt.Sprintf("%v", a.Paths), fmt.Sprintf("%v", b.Paths))
	})
}

// Bespoke code to error for fields that are not marked as required in the Go SDK / OpenAPI spec.
func errorForMissingFields(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	// Dashboards should always have a name and warehouse_id.
	var nameLocations []diag.Location
	var namePaths []*structpath.PathNode
	var warehouseIdLocations []diag.Location
	var warehouseIdPaths []*structpath.PathNode

	diags := diag.Diagnostics{}
	for key, dashboard := range b.Config.Resources.Dashboards {
		if dashboard.DisplayName == "" {
			path := structpath.NewPath(nil, "resources", "dashboards", key)
			nameLocations = append(nameLocations, b.Config.GetLocationsOf(path)...)
			namePaths = append(namePaths, path)
		}
		if dashboard.WarehouseId == "" {
			path := structpath.NewPath(nil, "resources", "dashboards", key)
			warehouseIdLocations = append(warehouseIdLocations, b.Config.GetLocationsOf(path)...)
			warehouseIdPaths = append(warehouseIdPaths, path)
		}
	}

	if len(nameLocations) > 0 {
		diags = diags.Append(diag.Diagnostic{
			Severity:  diag.Error,
			Summary:   "dashboard display_name is required",
			Locations: nameLocations,
			Paths:     namePaths,
		})
	}
	if len(warehouseIdLocations) > 0 {
		diags = diags.Append(diag.Diagnostic{
			Severity:  diag.Error,
			Summary:   "dashboard warehouse_id is required",
			Locations: warehouseIdLocations,
			Paths:     warehouseIdPaths,
		})
	}

	agents := b.Config.Value().Get("resources").Get("zero_ops_agents")
	for key := range b.Config.Resources.ZeroOpsAgents {
		maintenance := agents.Get(key).Get("automatic_maintenance")
		if ref, ok := maintenance.AsString(); ok && dynvar.IsPureVariableReference(ref) {
			continue
		}
		if isMissingOrEmptyString(maintenance.Get("mode")) {
			path := structpath.NewPath(nil, "resources", "zero_ops_agents", key)
			diags = diags.Append(diag.Diagnostic{
				Severity:  diag.Error,
				Summary:   "automatic_maintenance.mode is required",
				Locations: b.Config.GetLocationsOf(path),
				Paths:     []*structpath.PathNode{path},
			})
		}
	}

	// sql_warehouses.name is optional in the SDK (json:"name,omitempty") but required
	// by the backend, which rejects whitespace-only names (name.trim.nonEmpty).
	for key, warehouse := range b.Config.Resources.SqlWarehouses {
		if strings.TrimSpace(warehouse.Name) == "" {
			path := structpath.NewPath(nil, "resources", "sql_warehouses", key)
			diags = diags.Append(diag.Diagnostic{
				Severity:  diag.Error,
				Summary:   "sql_warehouse name is required",
				Locations: b.Config.GetLocationsOf(path),
				Paths:     []*structpath.PathNode{path},
			})
		}
	}

	sortDiagnostics(diags)

	return diags
}

// errorForInvalidGrants errors for grants the backend rejects or that never converge:
// a missing principal is rejected, and an empty privileges list re-plans forever because
// the backend drops principals with no privileges. Erroring here (rather than warning)
// avoids a partial deploy where the securable is created before the grants call fails.
// Grants exist on every securable, so match any resource type.
func errorForInvalidGrants(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	diags := diag.Diagnostics{}

	_, err := dyn.MapByPattern(
		b.Config.Value(),
		dyn.NewPattern(dyn.Key("resources"), dyn.AnyKey(), dyn.AnyKey(), dyn.Key("grants"), dyn.AnyIndex()),
		func(p dyn.Path, v dyn.Value) (dyn.Value, error) {
			if isMissingOrEmptyString(v.Get("principal")) {
				diags = diags.Append(diag.Diagnostic{
					Severity:  diag.Error,
					Summary:   "grant principal is required",
					Locations: v.Locations(),
					Paths:     dyn.ToStructPaths(p),
				})
			}
			if isMissingOrEmptySequence(v.Get("privileges")) {
				diags = diags.Append(diag.Diagnostic{
					Severity:  diag.Error,
					Summary:   "grant privileges is required",
					Locations: v.Locations(),
					Paths:     dyn.ToStructPaths(p),
				})
			}
			return v, nil
		},
	)
	if err != nil {
		return diag.FromErr(err)
	}

	sortDiagnostics(diags)

	return diags
}

// errorForPermissionsWithoutPrincipal errors for resource permissions that name no user,
// group or service principal. The permissions API rejects them, so deploy would fail after
// the resource itself was created, and plan cannot diff such an entry against the deployed
// permissions (they are keyed by principal). FixPermissions already drops these entries for
// most resource types; this catches the ones it skips (secret scopes, cluster policies).
// Wrong-typed values are already empty here (normalization only warns and drops them).
func errorForPermissionsWithoutPrincipal(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	diags := diag.Diagnostics{}

	_, err := dyn.MapByPattern(
		b.Config.Value(),
		dyn.NewPattern(dyn.Key("resources"), dyn.AnyKey(), dyn.AnyKey(), dyn.Key("permissions"), dyn.AnyIndex()),
		func(p dyn.Path, v dyn.Value) (dyn.Value, error) {
			// A whole-entry reference (e.g. "${resources.cluster_policies.base.permissions[0]}")
			// is checked where the referenced entry is defined. Not for secret scopes:
			// SecretScopeFixups reads their permissions before references are resolved, so such
			// an entry fails deploy there.
			if s, ok := v.AsString(); ok && dynvar.IsPureVariableReference(s) && p[1].Key() != "secret_scopes" {
				return v, nil
			}
			if !isMissingOrEmptyString(v.Get("user_name")) ||
				!isMissingOrEmptyString(v.Get("group_name")) ||
				!isMissingOrEmptyString(v.Get("service_principal_name")) {
				return v, nil
			}
			// Entries that ApplyBundlePermissions copies from the top-level permissions have no
			// location of their own; point at the resource.
			locations := v.Locations()
			if len(locations) == 0 {
				locations = b.Config.GetLocationsOf(dyn.ToStructPath(p[:3]))
			}
			diags = diags.Append(diag.Diagnostic{
				Severity:  diag.Error,
				Summary:   "permission principal is required",
				Detail:    "Set one of user_name, group_name or service_principal_name",
				Locations: locations,
				Paths:     dyn.ToStructPaths(p),
			})
			return v, nil
		},
	)
	if err != nil {
		return diag.FromErr(err)
	}

	sortDiagnostics(diags)

	return diags
}

// errorForAppEnvWithoutSource errors for inline app env entries with neither value nor
// value_from: the Deploy API rejects them without naming the entry. An empty value, for
// example from a variable that resolves to "", is dropped by omitempty and ends up here.
// A ${resources...} value that resolves to "" only after Initialize is not caught here.
func errorForAppEnvWithoutSource(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	diags := diag.Diagnostics{}

	_, err := dyn.MapByPattern(
		b.Config.Value(),
		dyn.NewPattern(dyn.Key("resources"), dyn.Key("apps"), dyn.AnyKey()),
		func(p dyn.Path, v dyn.Value) (dyn.Value, error) {
			// config or config.env can be a reference (e.g. "${resources.apps.base.config}")
			// that is resolved at deploy time; the referenced entries are checked where they
			// are defined.
			env, ok := v.Get("config").Get("env").AsSequence()
			if !ok {
				return v, nil
			}
			for i, e := range env {
				// Same for a whole-entry reference (e.g. "${resources.apps.base.config.env[0]}").
				if s, ok := e.AsString(); ok && dynvar.IsPureVariableReference(s) {
					continue
				}
				if !isMissingOrEmptyString(e.Get("value")) || !isMissingOrEmptyString(e.Get("value_from")) {
					continue
				}
				name, _ := e.Get("name").AsString()
				diags = diags.Append(diag.Diagnostic{
					Severity:  diag.Error,
					Summary:   fmt.Sprintf("app environment variable %q must set value or value_from", name),
					Detail:    "Set a non-empty value, or set value_from to reference an app resource. A value that resolves to an empty string is not supported",
					Locations: e.Locations(),
					Paths:     dyn.ToStructPaths(p.Append(dyn.Key("config"), dyn.Key("env"), dyn.Index(i))),
				})
			}
			return v, nil
		},
	)
	if err != nil {
		return diag.FromErr(err)
	}

	sortDiagnostics(diags)

	return diags
}

// isMissingOrEmptyString reports whether v is unset, null, or an empty string.
func isMissingOrEmptyString(v dyn.Value) bool {
	switch v.Kind() {
	case dyn.KindInvalid, dyn.KindNil:
		return true
	case dyn.KindString:
		return v.MustString() == ""
	default:
		return false
	}
}

// isMissingOrEmptySequence reports whether v is unset, null, or an empty sequence.
func isMissingOrEmptySequence(v dyn.Value) bool {
	switch v.Kind() {
	case dyn.KindInvalid, dyn.KindNil:
		return true
	case dyn.KindSequence:
		return len(v.MustSequence()) == 0
	default:
		return false
	}
}

func (f *required) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	diags := errorForMissingFields(ctx, b)
	diags = diags.Extend(errorForInvalidGrants(ctx, b))
	diags = diags.Extend(errorForPermissionsWithoutPrincipal(ctx, b))
	diags = diags.Extend(errorForAppEnvWithoutSource(ctx, b))
	if diags.HasError() {
		return diags
	}
	diags = diags.Extend(warnForMissingFields(ctx, b))
	return diags
}
