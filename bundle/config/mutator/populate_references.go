package mutator

import (
	"context"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config/validate"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/dynref"
)

type populateReferences struct {
	snapshot dynref.Snapshot
}

// PopulateReferences collects which configuration paths took their value from a
// variable reference and includes this as the [config.Root.References] property.
// The snapshot must be taken from the configuration before the initialize phase,
// which resolves the references.
func PopulateReferences(snapshot dynref.Snapshot) bundle.Mutator {
	return &populateReferences{snapshot: snapshot}
}

func (m *populateReferences) Name() string {
	return "PopulateReferences"
}

func (m *populateReferences) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	refs := dynref.Build(b.Config.Value(), m.snapshot, func(p dyn.Path) bool {
		return validate.IsSensitiveLocation(b, p)
	})
	b.Config.References = &refs
	return nil
}
