package mutator

import (
	"context"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config/reftable"
	"github.com/databricks/cli/bundle/config/validate"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
)

type populateReferences struct {
	snapshot reftable.Snapshot
}

// PopulateReferences collects which configuration paths were written with a
// ${...} reference and includes this as the [config.Root.ReferenceTable] property.
// The snapshot must be taken from the configuration before the initialize phase,
// which resolves the references.
func PopulateReferences(snapshot reftable.Snapshot) bundle.Mutator {
	return &populateReferences{snapshot: snapshot}
}

func (m *populateReferences) Name() string {
	return "PopulateReferences"
}

func (m *populateReferences) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	refs := reftable.Build(b.Config.View(), m.snapshot, func(p *structpath.PathNode) bool {
		return validate.IsSensitiveLocation(b, p)
	})
	b.Config.ReferenceTable = &refs
	return nil
}
