// Package rules computes configuration values with rules: plain Go functions, each of which gives
// one field (or one derived value) from the values it reads. The //spec: directives above a
// function say what it computes and where its arguments come from; bundle/internal/rulesgen
// reads them and generates rules_generated.go, which calls the rules in the order their inputs
// require. README.md describes the directives.
package rules

import (
	"context"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/libs/diag"
)

type applyRules struct{}

// Apply runs every rule of the package.
func Apply() bundle.Mutator {
	return &applyRules{}
}

func (m *applyRules) Name() string {
	return "rules.Apply"
}

func (m *applyRules) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	return apply(ctx, b)
}
