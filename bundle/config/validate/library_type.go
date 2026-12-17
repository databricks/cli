package validate

import (
	"context"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/dynvar"
)

// libraryTypeFields are the fields of compute.Library that say what the library is.
var libraryTypeFields = []string{"whl", "jar", "pypi", "maven", "cran", "requirements", "egg"}

// libraryListPatterns match every list of compute.Library entries in the bundle config.
var libraryListPatterns = []dyn.Pattern{
	dyn.NewPattern(dyn.Key("resources"), dyn.Key("clusters"), dyn.AnyKey(), dyn.Key("libraries"), dyn.AnyIndex()),
	dyn.NewPattern(dyn.Key("resources"), dyn.Key("jobs"), dyn.AnyKey(), dyn.Key("tasks"), dyn.AnyIndex(), dyn.Key("libraries"), dyn.AnyIndex()),
	dyn.NewPattern(dyn.Key("resources"), dyn.Key("jobs"), dyn.AnyKey(), dyn.Key("tasks"), dyn.AnyIndex(), dyn.Key("for_each_task"), dyn.Key("task"), dyn.Key("libraries"), dyn.AnyIndex()),
}

// LibraryType rejects a library entry that sets none of the library types, for example
// because of a typo such as "wheel" for "whl" (only a warning, and the field is dropped).
// The API rejects such an entry, and plan cannot compare cluster libraries without a type:
// they are matched by it.
func LibraryType() bundle.ReadOnlyMutator {
	return &libraryType{}
}

type libraryType struct{ bundle.RO }

func (*libraryType) Name() string {
	return "validate:library_type"
}

func (*libraryType) Apply(_ context.Context, b *bundle.Bundle) diag.Diagnostics {
	var diags diag.Diagnostics

	for _, pattern := range libraryListPatterns {
		_, err := dyn.MapByPattern(b.Config.Value(), pattern, func(p dyn.Path, v dyn.Value) (dyn.Value, error) {
			// A whole-entry reference is checked where the referenced entry is defined.
			if s, ok := v.AsString(); ok && dynvar.IsPureVariableReference(s) {
				return v, nil
			}
			for _, field := range libraryTypeFields {
				if !isMissingOrEmptyString(v.Get(field)) {
					return v, nil
				}
			}
			diags = diags.Append(diag.Diagnostic{
				Severity:  diag.Error,
				Summary:   "library type is required",
				Detail:    "Set one of whl, jar, pypi, maven, cran or requirements",
				Locations: v.Locations(),
				Paths:     dyn.ToStructPaths(p),
			})
			return v, nil
		})
		if err != nil {
			diags = diags.Extend(diag.FromErr(err))
		}
	}

	sortDiagnostics(diags)
	return diags
}
