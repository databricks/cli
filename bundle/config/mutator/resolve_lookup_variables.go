package mutator

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config/variable"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/fakeworkspace"
	"github.com/databricks/cli/libs/log"
	"golang.org/x/sync/errgroup"
)

type resolveLookupVariables struct{}

func ResolveLookupVariables() bundle.Mutator {
	return &resolveLookupVariables{}
}

func (m *resolveLookupVariables) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	if err := assumeLookedUpObjects(ctx, b); err != nil {
		return diag.FromErr(err)
	}

	errs, errCtx := errgroup.WithContext(ctx)

	for k := range b.Config.Variables {
		v := b.Config.Variables[k]
		if v == nil || v.Lookup == nil {
			continue
		}

		if v.HasValue() {
			log.Debugf(ctx, "Ignoring '%s' lookup for the variable '%s' because the value is set", v.Lookup, k)
			continue
		}

		errs.Go(func() error {
			id, err := v.Lookup.Resolve(errCtx, b.WorkspaceClient(errCtx))
			if err != nil {
				return fmt.Errorf("failed to resolve %s, err: %w", v.Lookup, err)
			}

			return v.Set(id)
		})
	}

	// Note, diags are lost from all goroutines except the first one to return diag
	return diag.FromErr(errs.Wait())
}

// assumeLookedUpObjects lets the built-in fake workspace, which starts empty, assume that the
// objects the lookups name exist, and say so. It runs before the lookups, one variable at a
// time in the order of their names, so that what it prints is the same on every run.
func assumeLookedUpObjects(ctx context.Context, b *bundle.Bundle) error {
	if !fakeworkspace.GetMode(ctx).IsInternal() {
		return nil
	}
	var lookups []*variable.Variable
	for _, k := range slices.Sorted(maps.Keys(b.Config.Variables)) {
		v := b.Config.Variables[k]
		if v != nil && v.Lookup != nil && !v.HasValue() {
			lookups = append(lookups, v)
		}
	}
	if len(lookups) == 0 {
		return nil
	}
	// The client opens the fake.
	if _, err := b.WorkspaceClientE(ctx); err != nil {
		return nil //nolint:nilerr // The lookups build the client too, and report why it cannot be.
	}
	for _, v := range lookups {
		kind, name := v.Lookup.KindAndName()
		if kind == "" {
			continue
		}
		if err := fakeworkspace.Assume(ctx, b.FakeWorkspace(), kind, name); err != nil {
			return fmt.Errorf("failed to resolve %s, err: %w", v.Lookup, err)
		}
	}
	return nil
}

func (*resolveLookupVariables) Name() string {
	return "ResolveLookupVariables"
}
