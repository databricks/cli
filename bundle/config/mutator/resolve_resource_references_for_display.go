package mutator

import (
	"context"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/structs/structpath"
)

type resolveResourceReferencesForDisplay struct{}

// ResolveResourceReferencesForDisplay resolves ${resources.*} references in every
// resource from the config, for read-only commands that display resources (summary,
// open), so names and URLs show values instead of references. Run it after
// statemgmt.Load, which sets the ids of deployed resources.
//
// Display is best effort, so a reference stays as it is when its value is not known
// or not safe to show:
//   - a field that is not set in the config, for example the id of a resource that
//     was never deployed (an implied empty value would turn an id into "");
//   - a sensitive field, such as a secret's value. Sensitive variables can only be
//     used in sensitive fields (validate.SensitiveVariableReferences), so other fields
//     hold no secrets;
//   - a resource that fails to resolve (a reference cycle) or whose resolved values
//     don't fit its type, such as a name in an int field.
func ResolveResourceReferencesForDisplay() bundle.Mutator {
	return &resolveResourceReferencesForDisplay{}
}

func (m *resolveResourceReferencesForDisplay) Name() string {
	return "ResolveResourceReferencesForDisplay"
}

func (m *resolveResourceReferencesForDisplay) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	// A pure reference to a whole resource (len 3) could include its sensitive fields.
	skip := func(reference *structpath.PathNode) bool {
		return reference.Len() < 4 || dresources.IsSensitiveResourceField(reference)
	}
	err := b.Config.ResolveResourceReferencesFromConfig(skip, func(resource, reason string) {
		log.Debugf(ctx, "Not resolving references in %s for display: %s", resource, reason)
	})
	if err != nil {
		log.Debugf(ctx, "Not resolving resource references for display: %s", err)
	}
	return nil
}
