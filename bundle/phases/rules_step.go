package phases

import (
	"context"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/libs/diag"
)

// rulesStep puts a generated function of bundle/config/rules in a sequence of mutators.
type rulesStep struct {
	name  string
	apply func(context.Context, *bundle.Bundle) diag.Diagnostics
}

func (s rulesStep) Name() string {
	return s.name
}

func (s rulesStep) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	return s.apply(ctx, b)
}
