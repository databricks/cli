package validate

import (
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/libs/diag"
	"github.com/stretchr/testify/assert"
)

func TestDefaultWarehouseId(t *testing.T) {
	tests := []struct {
		name      string
		value     string
		summaries []string
	}{
		{
			name: "unset",
		},
		{
			name:  "literal",
			value: "abc123",
		},
		{
			name:  "escaped reference",
			value: "$${var.foo}",
		},
		{
			name:  "resource reference",
			value: "${resources.sql_warehouses.wh.id}",
			summaries: []string{
				"${resources.sql_warehouses.wh.id} cannot be used in default_warehouse_id; it must resolve to a literal warehouse ID",
			},
		},
		{
			name:  "multiple references",
			value: "${artifacts.a.path}-${resources.sql_warehouses.wh.id}",
			summaries: []string{
				"${artifacts.a.path}, ${resources.sql_warehouses.wh.id} cannot be used in default_warehouse_id; it must resolve to a literal warehouse ID",
			},
		},
		{
			name:  "duplicate references",
			value: "${resources.sql_warehouses.wh.id}-${resources.sql_warehouses.wh.id}",
			summaries: []string{
				"${resources.sql_warehouses.wh.id} cannot be used in default_warehouse_id; it must resolve to a literal warehouse ID",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := &bundle.Bundle{
				Config: config.Root{
					Bundle: config.Bundle{
						DefaultWarehouseId: tt.value,
					},
				},
			}

			diags := DefaultWarehouseId().Apply(t.Context(), b)

			var summaries []string
			for _, d := range diags {
				assert.Equal(t, diag.Error, d.Severity)
				summaries = append(summaries, d.Summary)
			}
			assert.Equal(t, tt.summaries, summaries)
		})
	}
}
