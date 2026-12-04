package validate

import (
	"cmp"
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structtag"
	"github.com/databricks/cli/libs/structs/structwalk"
)

type readOnlyResourceFields struct{ bundle.RO }

// ReadOnlyResourceFields warns about resource fields that the CLI sets itself
// (bundle:"readonly" or bundle:"internal", such as id and url). The JSON schema
// leaves them out, but loading accepts them because the Go structs have them,
// so a value set by the user would otherwise be ignored without a word.
func ReadOnlyResourceFields() bundle.ReadOnlyMutator {
	return &readOnlyResourceFields{}
}

func (v *readOnlyResourceFields) Name() string {
	return "validate:read_only_resource_fields"
}

// readOnlyResourceFieldPatterns lists the patterns of read-only and internal
// fields under resources, such as resources.jobs.*.id. Fields below a matched
// field are not listed.
var readOnlyResourceFieldPatterns = sync.OnceValue(func() []dyn.Pattern {
	var patterns []dyn.Pattern
	_ = structwalk.WalkType(reflect.TypeFor[config.Root](), func(path *structpath.PatternNode, _ reflect.Type, field *reflect.StructField) bool {
		if path == nil || field == nil {
			return true
		}
		s := path.String()
		if s != "resources" && !strings.HasPrefix(s, "resources.") {
			return false
		}
		tag := structtag.BundleTag(field.Tag.Get("bundle"))
		if !tag.ReadOnly() && !tag.Internal() {
			return true
		}
		// Whole internal sections such as resources.internal_immutable_snapshots
		// are rejected by RejectInternalResources.
		if strings.Count(s, ".") < 3 {
			return false
		}
		// InitializeVolumePaths already rejects a user-set volume_path with an error.
		if s == "resources.volumes.*.volume_path" {
			return false
		}
		if p, err := dyn.NewPatternFromString(s); err == nil {
			patterns = append(patterns, p)
		}
		return false
	})
	return patterns
})

func (v *readOnlyResourceFields) Apply(_ context.Context, b *bundle.Bundle) diag.Diagnostics {
	var diags diag.Diagnostics
	for _, pattern := range readOnlyResourceFieldPatterns() {
		_, _ = dyn.MapByPattern(b.Config.Value(), pattern, func(p dyn.Path, fv dyn.Value) (dyn.Value, error) {
			diags = diags.Append(readOnlyFieldDiagnostic(p, fv))
			return fv, nil
		})
	}
	// Map iteration order is not stable; report in file order.
	slices.SortFunc(diags, func(a, b diag.Diagnostic) int {
		la, lb := firstLocation(a), firstLocation(b)
		return cmp.Or(
			cmp.Compare(la.File, lb.File),
			cmp.Compare(la.Line, lb.Line),
			cmp.Compare(la.Column, lb.Column),
		)
	})
	return diags
}

func readOnlyFieldDiagnostic(p dyn.Path, v dyn.Value) diag.Diagnostic {
	field := p[len(p)-1].Key()
	detail := "This field is set by the CLI. A future release will reject it in bundle configuration."
	// p is resources.<group>.<key>.<field> for top-level fields such as id.
	if field == "id" && len(p) == 4 {
		id := "<id>"
		if s, ok := v.AsString(); ok && s != "" {
			id = s
		}
		detail = fmt.Sprintf("To deploy to an existing resource instead of creating a new one, bind it: databricks bundle deployment bind %s %s\n%s", p[2].Key(), id, detail)
	}
	return diag.Diagnostic{
		Severity:  diag.Warning,
		Summary:   field + " cannot be set in bundle configuration; the value is ignored",
		Detail:    detail,
		Locations: v.Locations(),
		Paths:     dyn.ToStructPaths(p),
	}
}

func firstLocation(d diag.Diagnostic) diag.Location {
	if len(d.Locations) == 0 {
		return diag.Location{}
	}
	return d.Locations[0]
}
