package validate

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/dynvar"
)

type defaultWarehouseId struct{}

// DefaultWarehouseId rejects ${...} references that remain in bundle.default_warehouse_id after
// variable resolution, such as ${resources.sql_warehouses.<key>.id} or ${artifacts.*}. The
// warehouse is attached to the deployment before any resource is planned, so it must resolve
// during initialization; ${resources.*} is never resolved in bundle settings, and ${artifacts.*}
// is only resolved later in phases.Build.
func DefaultWarehouseId() bundle.Mutator {
	return &defaultWarehouseId{}
}

func (m *defaultWarehouseId) Name() string {
	return "validate:default_warehouse_id"
}

func (m *defaultWarehouseId) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	ref, ok := dynvar.NewRef(dyn.V(b.Config.Bundle.DefaultWarehouseId))
	if !ok {
		return nil
	}

	p := dyn.NewPath(dyn.Key("bundle"), dyn.Key("default_warehouse_id"))
	v, _ := dyn.GetByPath(b.Config.Value(), p)

	var seen []string
	for _, refPath := range ref.References() {
		formatted := fmt.Sprintf("${%s}", refPath)
		if !slices.Contains(seen, formatted) {
			seen = append(seen, formatted)
		}
	}

	return diag.Diagnostics{{
		Severity: diag.Error,
		Summary:  strings.Join(seen, ", ") + " cannot be used in default_warehouse_id; it must resolve to a literal warehouse ID",
		Detail: `Set bundle.default_warehouse_id or targets.<name>.default_warehouse_id to a literal
warehouse ID, or to a variable that resolves during initialization (for example,
using lookup.warehouse):

  variables:
    warehouse_id:
      lookup:
        warehouse: "<warehouse name>"

  bundle:
    default_warehouse_id: ${var.warehouse_id}`,
		Locations: v.Locations(),
		Paths:     dyn.ToStructPaths(p),
	}}
}
