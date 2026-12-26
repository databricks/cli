package mutator

import (
	"context"
	"fmt"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config/variable"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/log"
	"golang.org/x/sync/errgroup"
)

type resolveLookupVariables struct{}

func ResolveLookupVariables() bundle.Mutator {
	return &resolveLookupVariables{}
}

func (m *resolveLookupVariables) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	errs, errCtx := errgroup.WithContext(ctx)

	// Lookups still pending before resolution. Checking HasValue after Wait tells which
	// ones the lookup supplied, without writing to shared state from the goroutines.
	var pending []string
	for k := range b.Config.Variables {
		v := b.Config.Variables[k]
		if v == nil || v.Lookup == nil {
			continue
		}

		if v.HasValue() {
			log.Debugf(ctx, "Ignoring '%s' lookup for the variable '%s' because the value is set", v.Lookup, k)
			continue
		}

		pending = append(pending, k)
		errs.Go(func() error {
			id, err := v.Lookup.Resolve(errCtx, b.WorkspaceClient(errCtx))
			if err != nil {
				return fmt.Errorf("failed to resolve %s, err: %w", v.Lookup, err)
			}

			return v.Set(id)
		})
	}

	// Note, diags are lost from all goroutines except the first one to return diag
	err := errs.Wait()
	for _, k := range pending {
		if !b.Config.Variables[k].HasValue() {
			continue
		}
		lookup, _ := dyn.GetByPath(b.Config.Value(), dyn.NewPath(dyn.Key("variables"), dyn.Key(k), dyn.Key("lookup")))
		p := variable.Provenance{Winner: variable.OriginAt(variable.OriginLookup, lookup)}
		// Only the target merge saw the bundle default that a target's lookup replaced.
		if t := b.Config.TargetOverrideProvenance(k); t != nil {
			p.ReplacedDefault = t.ReplacedDefault
		}
		b.Config.RecordVariableProvenance(k, p)
	}
	return diag.FromErr(err)
}

func (*resolveLookupVariables) Name() string {
	return "ResolveLookupVariables"
}
