package direct

import (
	"testing"

	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/httptransport"
	"github.com/stretchr/testify/assert"
)

func TestNodeContext(t *testing.T) {
	tests := []struct {
		name  string
		value string
		want  string
	}{
		{
			name: "off by default",
		},
		{
			name:  "on",
			value: "1",
			want:  "resources.jobs.foo.permissions",
		},
		{
			name:  "only 1 turns it on",
			value: "true",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := t.Context()
			if tt.value != "" {
				ctx = env.Set(ctx, ResourceHeaderEnv, tt.value)
			}
			assert.Equal(t, tt.want, httptransport.ResourceKey(nodeContext(ctx, "resources.jobs.foo.permissions")))
		})
	}
}
