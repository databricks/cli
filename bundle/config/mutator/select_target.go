package mutator

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/variable"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/convert"
)

type selectTarget struct {
	name string
}

// SelectTarget merges the specified target into the root configuration.
// After merging, it removes the 'Targets' section from the configuration.
func SelectTarget(name string) bundle.Mutator {
	return &selectTarget{
		name: name,
	}
}

func (m *selectTarget) Name() string {
	return fmt.Sprintf("SelectTarget(%s)", m.name)
}

func (m *selectTarget) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	if b.Config.Targets == nil {
		return diag.Errorf("no targets defined")
	}

	// Get specified target
	target, ok := b.Config.Targets[m.name]
	if !ok {
		return diag.Diagnostics{{
			Severity: diag.Error,
			Summary:  fmt.Sprintf("%s: no such target. Available targets: %s", m.name, strings.Join(slices.Sorted(maps.Keys(b.Config.Targets)), ", ")),
			ID:       diag.NoSuchTarget,
		}}
	}

	diags := slices.Clone(b.TargetComputeIdWarnings[m.name])

	// Merge specified target into root configuration structure.
	mergeDiags, err := b.Config.MergeTargetOverrides(m.name, targetVariableValue(ctx, b, m.name))
	diags = diags.Extend(mergeDiags)
	if err != nil {
		return diags.Extend(diag.FromErr(fmt.Errorf("failed to perform target override for target=%s: %w", m.name, err)))
	}

	// Store specified target in configuration for reference.
	b.Target = target
	b.Config.Bundle.Target = m.name

	// We do this for backward compatibility.
	// TODO: remove when Environments section is not supported anymore.
	b.Config.Bundle.Environment = b.Config.Bundle.Target

	// Record number of targets in the bundle. This is then used downstream during
	// telemetry upload. This value is always >= 1 since if no targets are defined
	// in YAML, we create a "default" placeholder target upstream.
	b.Metrics.TargetCount = int64(len(b.Config.Targets))

	// Cleanup the original targets and environments sections since they
	// show up in the JSON output of the 'summary' and 'validate' commands.
	b.Config.Targets = nil
	b.Config.Environments = nil

	return diags
}

// targetVariableValue returns the value SetVariables assigns to a variable of the
// target, for target overrides of values set to a complex variable.
func targetVariableValue(ctx context.Context, b *bundle.Bundle, target string) config.VariableValueFunc {
	readFile := sync.OnceValues(func() (dyn.Value, error) {
		v, diags := readVariablesFromFile(b, target)
		return v, diags.Error()
	})
	return func(name string, definition dyn.Value) (dyn.Value, error) {
		var v variable.Variable
		if err := convert.ToTyped(&v, definition); err != nil {
			return dyn.InvalidValue, err
		}
		file, err := readFile()
		if err != nil {
			return dyn.InvalidValue, err
		}
		fileDefault, _ := dyn.Get(file, name)
		definition, err = setVariable(ctx, definition, &v, name, fileDefault)
		if err != nil {
			return dyn.InvalidValue, err
		}
		return definition.Get("value"), nil
	}
}
