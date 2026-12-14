package dresources

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestDefaultWarehouseId(t *testing.T) {
	tests := []struct {
		name     string
		ctx      context.Context
		expected string
	}{
		{
			name: "none attached",
			ctx:  t.Context(),
		},
		{
			name:     "attached",
			ctx:      WithDefaultWarehouseId(t.Context(), "abc123"),
			expected: "abc123",
		},
		{
			name:     "innermost wins",
			ctx:      WithDefaultWarehouseId(WithDefaultWarehouseId(t.Context(), "outer"), "inner"),
			expected: "inner",
		},
		{
			// CalculatePlan attaches the config's value even when it is empty, so a config
			// without bundle.default_warehouse_id does not inherit one from the caller's ctx.
			name: "empty overrides",
			ctx:  WithDefaultWarehouseId(WithDefaultWarehouseId(t.Context(), "outer"), ""),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, DefaultWarehouseId(tt.ctx))
		})
	}
}
