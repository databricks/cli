package mutator

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/validate"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structvar"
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
	variableValue, inlined := targetVariableValue(ctx, b, m.name, b.Config.View())
	mergeDiags, err := b.Config.MergeTargetOverrides(m.name, variableValue)
	diags = diags.Extend(mergeDiags)
	if err == nil {
		err = checkInlinedNotSensitive(b.Config.View(), *inlined)
		if err != nil {
			// The configuration is rendered on error too (validate -o json); keep the
			// sensitive value out of it.
			if restoreErr := b.Config.RestoreInlinedReferences(); restoreErr != nil {
				err = errors.Join(err, restoreErr)
			}
		}
	}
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
	// Delete (not just clear) them so their locations go too.
	// An "environments" written as a reference is kept: resolving it reports the
	// reference (it can only resolve to something that is not targets).
	for _, k := range []string{"targets", "environments"} {
		p := structpath.NewPath(nil, k)
		if k == "environments" && b.Config.IsReferenceAt(p) {
			continue
		}
		if err := b.Config.Delete(p); err != nil {
			return diag.FromErr(err)
		}
	}

	return diags
}

// targetVariableValue returns the value SetVariables assigns to a variable of the
// target, for target overrides of values set to a complex variable.
// root is the configuration; it is read before the target is merged. It also returns the
// names of the variables whose values it returned.
func targetVariableValue(ctx context.Context, b *bundle.Bundle, target string, root structvar.View) (config.VariableValueFunc, *[]string) {
	var inlined []string
	readFile := sync.OnceValues(func() (structvar.View, error) {
		v, diags := readVariablesFromFile(b, target)
		return v, diags.Error()
	})
	mayRunPython := pythonConfigured(root.Written())
	sensitive := sync.OnceValue(func() map[string]bool {
		out := validate.SensitiveVariables(root)
		maps.Copy(out, validate.SensitiveVariables(root.Get("targets").Get(target)))
		return out
	})
	return func(name string, definition structvar.View) (structvar.View, error) {
		if sensitive()[name] {
			return structvar.View{}, config.ErrSensitiveVariable
		}
		if mayRunPython {
			return structvar.View{}, config.ErrSensitivityUnknown
		}
		// SetVariables assigns the value in a configuration of its own: the variable's
		// definition stays as it is.
		var scratch config.Root
		variablePath := structpath.NewPath(nil, "variables", name)
		if err := scratch.Assign(variablePath, definition); err != nil {
			return structvar.View{}, err
		}
		file, err := readFile()
		if err != nil {
			return structvar.View{}, err
		}
		if err := setVariable(ctx, &scratch, scratch.Variables[name], name, file.Get(name)); err != nil {
			return structvar.View{}, err
		}
		inlined = append(inlined, name)
		return scratch.View().Lookup(structpath.NewStringKey(variablePath, "value")), nil
	}, &inlined
}

// checkInlinedNotSensitive rejects a variable whose value was inlined but that the merged
// configuration makes sensitive: an inlined value can hold the reference from a sensitive
// field (a complex variable's value with a secret's value: ${var.creds.token}), which
// was not in a resource before the merge.
func checkInlinedNotSensitive(root structvar.View, inlined []string) error {
	if len(inlined) == 0 {
		return nil
	}
	sensitive := validate.SensitiveVariables(root)
	for _, name := range inlined {
		if sensitive[name] {
			return fmt.Errorf("cannot merge a target override into the value of ${var.%s}: the merged configuration makes it a sensitive variable", name)
		}
	}
	return nil
}

// pythonConfigured reports whether the bundle may run Python code (python or
// experimental.python, which targets cannot set). root is the written configuration. It
// fails closed, so it is true for every bundle the Python mutator runs for and some it does
// not: a reference is resolved only after target selection and may enable Python, so it
// counts, and so does experimental itself being a reference.
func pythonConfigured(root structvar.View) bool {
	if mayEnablePython(root.Get("python")) {
		return true
	}
	experimental := root.Get("experimental")
	if experimental.Kind() == structvar.KindMap {
		return mayEnablePython(experimental.Get("python"))
	}
	return mayEnablePython(experimental)
}

// mayEnablePython reports whether v can enable Python: anything but absent, null or an
// empty map.
func mayEnablePython(v structvar.View) bool {
	switch v.Kind() {
	case structvar.KindInvalid, structvar.KindNil:
		return false
	case structvar.KindMap:
		for range v.MapItems() {
			return true
		}
		return false
	default:
		// Loading drops other kinds for these fields, so this is a ${...} reference.
		return true
	}
}
