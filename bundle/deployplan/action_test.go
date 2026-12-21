package deployplan_test

import (
	"testing"

	"github.com/databricks/cli/bundle/deployplan"
	"github.com/stretchr/testify/assert"
)

func TestAppliedLine(testingT *testing.T) {
	for _, test := range []struct {
		name        string
		resourceKey string
		action      deployplan.ActionType
		want        string
	}{
		{
			name:        "prefixed resource",
			resourceKey: "resources.jobs.example",
			action:      deployplan.Create,
			want:        "Created jobs.example",
		},
		{
			name:        "unprefixed resource",
			resourceKey: "jobs.example",
			action:      deployplan.Delete,
			want:        "Deleted jobs.example",
		},
		{
			name:        "child resource",
			resourceKey: "resources.jobs.example.permissions",
			action:      deployplan.Update,
			want:        "Updated jobs.example.permissions",
		},
	} {
		testingT.Run(test.name, func(testingT *testing.T) {
			assert.Equal(testingT, test.want, deployplan.AppliedLine(test.resourceKey, test.action))
		})
	}
}

func TestRemovedFromStateLine(testingT *testing.T) {
	for _, test := range []struct {
		name        string
		resourceKey string
		want        string
	}{
		{
			name:        "prefixed resource",
			resourceKey: "resources.jobs.example",
			want:        "Removed jobs.example from state",
		},
		{
			name:        "unprefixed resource",
			resourceKey: "jobs.example",
			want:        "Removed jobs.example from state",
		},
		{
			name:        "child resource",
			resourceKey: "resources.jobs.example.permissions",
			want:        "Removed jobs.example.permissions from state",
		},
	} {
		testingT.Run(test.name, func(testingT *testing.T) {
			assert.Equal(testingT, test.want, deployplan.RemovedFromStateLine(test.resourceKey))
		})
	}
}

func TestIsChildResource(t *testing.T) {
	tests := map[string]bool{
		"resources.jobs.foo":                false,
		"resources.jobs.foo.permissions":    true,
		"resources.schemas.foo.grants":      true,
		"resources.jobs.a.b":                false,
		"resources.jobs.permissions":        false,
		"resources.jobs.a.b.permissions":    true,
		"resources.jobs.foo[x].permissions": true,
	}
	for key, want := range tests {
		assert.Equal(t, want, deployplan.Action{ResourceKey: key}.IsChildResource(), key)
	}
}
