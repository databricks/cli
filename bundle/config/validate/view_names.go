package validate

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/dynvar"
)

type viewNames struct{}

// ViewNames rejects a literal catalog_name, schema_name, or name of a view or
// metric view that is empty, whitespace only, or contains a dot, and two views
// with the same full name. The ID of a view is its unquoted full name, so a dot
// would make it name another object, and two resources with the same ID would
// manage the same object. Views and metric views share one Unity Catalog
// namespace, so they are compared together, and case-insensitively, as Unity
// Catalog compares names. Checking at initialization fails before a plan that
// could recreate, and so drop, an existing view. A name part with a reference
// is checked for blanks and dots once it is resolved, at deploy time, but is
// compared with the same reference in other full names here.
//
// A name part that is not set is reported by [Required].
func ViewNames() bundle.Mutator {
	return &viewNames{}
}

func (m *viewNames) Name() string {
	return "validate:view_names"
}

var viewNameFields = []string{"catalog_name", "schema_name", "name"}

// viewGroups are the resource groups of views, with the label of each in
// messages.
var viewGroups = []struct {
	key   string
	label string
}{
	{
		key:   "views",
		label: "view",
	},
	{
		key:   "metric_views",
		label: "metric view",
	},
}

// viewResource is a view or metric view in the config.
type viewResource struct {
	group string
	label string
	key   string
	value dyn.Value
}

func (r viewResource) path() dyn.Path {
	return dyn.NewPath(dyn.Key("resources"), dyn.Key(r.group), dyn.Key(r.key))
}

func (r viewResource) String() string {
	return fmt.Sprintf("%s %q", r.label, r.key)
}

func (m *viewNames) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	var all []viewResource
	for _, group := range viewGroups {
		views, ok := b.Config.Value().Get("resources").Get(group.key).AsMap()
		if !ok {
			continue
		}
		pairs := slices.Clone(views.Pairs())
		slices.SortFunc(pairs, func(a, b dyn.Pair) int {
			return cmp.Compare(a.Key.MustString(), b.Key.MustString())
		})
		for _, pair := range pairs {
			all = append(all, viewResource{
				group: group.key,
				label: group.label,
				key:   pair.Key.MustString(),
				value: pair.Value,
			})
		}
	}

	var diags diag.Diagnostics
	byFullName := map[string]viewResource{}
	for _, r := range all {
		var parts []string
		for _, field := range viewNameFields {
			v := r.value.Get(field)
			s, ok := v.AsString()
			if !ok {
				continue
			}
			if dynvar.ContainsVariableReference(s) {
				parts = append(parts, s)
				continue
			}
			var summary string
			switch {
			case strings.TrimSpace(s) == "":
				summary = fmt.Sprintf("%s %s must not be empty", r.label, field)
			case strings.Contains(s, "."):
				summary = fmt.Sprintf("%s %s %q must not contain a dot", r.label, field, s)
			default:
				parts = append(parts, s)
				continue
			}
			diags = diags.Append(diag.Diagnostic{
				Severity:  diag.Error,
				Summary:   summary,
				Locations: v.Locations(),
				Paths:     dyn.ToStructPaths(r.path().Append(dyn.Key(field))),
			})
		}

		// Compare only full names whose parts are all set and valid. A part
		// with a reference is compared as written, which catches two views in
		// the same catalog or schema of the bundle: CaptureUCDependencies
		// rewrote a literal name of one into a reference to it.
		if len(parts) != len(viewNameFields) {
			continue
		}
		fullName := strings.Join(parts, ".")
		normalized := lowerOutsideReferences(fullName)
		other, ok := byFullName[normalized]
		if !ok {
			byFullName[normalized] = r
			continue
		}
		diags = diags.Append(diag.Diagnostic{
			Severity:  diag.Error,
			Summary:   fmt.Sprintf("%s has the same full name %q as %s", r, fullName, other),
			Detail:    "Unity Catalog names are case-insensitive, and views and metric views share one namespace, so both resources would manage the same object",
			Locations: append(slices.Clone(r.value.Locations()), other.value.Locations()...),
			Paths:     dyn.ToStructPaths(r.path(), other.path()),
		})
	}
	return diags
}

// lowerOutsideReferences lowercases the literal text of s and keeps its
// references as written: a reference is a path into the config, whose keys
// are case-sensitive.
func lowerOutsideReferences(s string) string {
	ref, ok := dynvar.NewRef(dyn.V(s))
	if !ok {
		return strings.ToLower(s)
	}
	var b strings.Builder
	pos := 0
	for _, span := range ref.Spans {
		b.WriteString(strings.ToLower(s[pos:span[0]]))
		b.WriteString(s[span[0]:span[1]])
		pos = span[1]
	}
	b.WriteString(strings.ToLower(s[pos:]))
	return b.String()
}
