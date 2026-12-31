package mutator

import (
	"testing"

	"github.com/databricks/cli/libs/dyn"
	"github.com/stretchr/testify/assert"
)

func TestEscapeInJSONField(t *testing.T) {
	const value = `my"vol<`
	const escaped = `my\"vol<`
	const volumePath = "resources.volumes.v.volume_path"

	tests := []struct {
		name   string
		at     string
		ref    string
		before string
		want   string
	}{
		{
			name:   "inside a string of a dashboard",
			at:     "resources.dashboards.d.serialized_dashboard",
			ref:    volumePath,
			before: `{"a":"`,
			want:   escaped,
		},
		{
			name:   "inside a string of a genie space",
			at:     "resources.genie_spaces.g.serialized_space",
			ref:    volumePath,
			before: `{"a":"`,
			want:   escaped,
		},
		{
			name:   "inside a string of a policy override",
			at:     "resources.cluster_policies.p.policy_family_definition_overrides",
			ref:    volumePath,
			before: `{"a":{"value":"`,
			want:   escaped,
		},
		{
			name:   "outside a string",
			at:     "resources.dashboards.d.serialized_dashboard",
			ref:    volumePath,
			before: `{"a":`,
			want:   value,
		},
		{
			name:   "after a closed string",
			at:     "resources.dashboards.d.serialized_dashboard",
			ref:    volumePath,
			before: `{"a":"\"",`,
			want:   value,
		},
		{
			name:   "not a JSON field",
			at:     "resources.dashboards.d.display_name",
			ref:    volumePath,
			before: `"`,
			want:   value,
		},
		{
			name:   "a resource type without JSON fields",
			at:     "resources.jobs.j.name",
			ref:    volumePath,
			before: `"`,
			want:   value,
		},
		{
			name:   "nested inside a field",
			at:     "resources.dashboards.d.serialized_dashboard.x",
			ref:    volumePath,
			before: `"`,
			want:   value,
		},
		{
			name:   "a variable",
			at:     "resources.dashboards.d.serialized_dashboard",
			ref:    "var.layer",
			before: `{"a":"`,
			want:   value,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			at := dyn.MustPathFromString(tt.at)
			assert.Equal(t, tt.want, escapeInJSONField(at, tt.ref, tt.before, value))
		})
	}
}
