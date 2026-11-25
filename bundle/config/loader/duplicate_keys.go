package loader

import (
	"slices"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/libs/diag"
)

// markDuplicateKeys records in telemetry whether loading a file reported a
// duplicate key.
func markDuplicateKeys(b *bundle.Bundle, diags diag.Diagnostics) {
	if slices.ContainsFunc(diags, func(d diag.Diagnostic) bool { return d.ID == diag.YAMLDuplicateKey }) {
		b.Telemetry.YAMLDuplicateKeys = true
	}
}
