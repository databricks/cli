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
		{"inside a string of a dashboard", "resources.dashboards.d.serialized_dashboard", volumePath, `{"a":"`, escaped},
		{"inside a string of a genie space", "resources.genie_spaces.g.serialized_space", volumePath, `{"a":"`, escaped},
		{"inside a string of a policy override", "resources.cluster_policies.p.policy_family_definition_overrides", volumePath, `{"a":{"value":"`, escaped},
		{"outside a string", "resources.dashboards.d.serialized_dashboard", volumePath, `{"a":`, value},
		{"after a closed string", "resources.dashboards.d.serialized_dashboard", volumePath, `{"a":"\"",`, value},
		{"not a JSON field", "resources.dashboards.d.display_name", volumePath, `"`, value},
		{"a resource type without JSON fields", "resources.jobs.j.name", volumePath, `"`, value},
		{"nested inside a field", "resources.dashboards.d.serialized_dashboard.x", volumePath, `"`, value},
		{"a variable", "resources.dashboards.d.serialized_dashboard", "var.layer", `{"a":"`, value},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			at := dyn.MustPathFromString(tt.at)
			assert.Equal(t, tt.want, escapeInJSONField(at, tt.ref, tt.before, value))
		})
	}
}
