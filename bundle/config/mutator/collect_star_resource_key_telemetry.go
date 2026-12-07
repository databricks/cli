package mutator

import (
	"context"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
)

// CollectStarResourceKeyTelemetry records in telemetry whether a resource key contains
// "*". A --select pattern matches such a key like any other, so it may select more than
// that one resource; the bit shows how many bundles have one.
func CollectStarResourceKeyTelemetry() bundle.Mutator {
	return &collectStarResourceKeyTelemetry{}
}

type collectStarResourceKeyTelemetry struct{}

func (*collectStarResourceKeyTelemetry) Name() string {
	return "CollectStarResourceKeyTelemetry"
}

func (*collectStarResourceKeyTelemetry) Apply(_ context.Context, b *bundle.Bundle) diag.Diagnostics {
	_, err := dyn.MapByPattern(
		b.Config.Value(),
		dyn.NewPattern(dyn.Key("resources"), dyn.AnyKey(), dyn.AnyKey()),
		func(p dyn.Path, v dyn.Value) (dyn.Value, error) {
			if strings.Contains(p[len(p)-1].Key(), "*") {
				b.Telemetry.ResourceKeyHasStar = true
			}
			return v, nil
		},
	)
	return diag.FromErr(err)
}
