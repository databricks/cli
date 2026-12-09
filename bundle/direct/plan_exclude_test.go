package direct

import (
	"testing"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReferenceInvalidated(t *testing.T) {
	for _, tc := range []struct {
		name      string
		action    deployplan.ActionType
		field     string
		stateOnly bool
		gone      bool
		want      bool
	}{
		{
			name:   "create",
			action: deployplan.Create,
			field:  "id",
		},
		{
			name:   "stable ID",
			action: deployplan.Update,
			field:  "id",
		},
		{
			name:   "changed mutable field",
			action: deployplan.Update,
			field:  "comment",
			want:   true,
		},
		{
			name:   "unchanged mutable field",
			action: deployplan.Update,
			field:  "name",
		},
		{
			name:   "delete",
			action: deployplan.Delete,
			field:  "id",
			want:   true,
		},
		{
			name:   "gone delete",
			action: deployplan.Delete,
			field:  "id",
			gone:   true,
		},
		{
			name:      "state only delete",
			action:    deployplan.Delete,
			field:     "id",
			stateOnly: true,
		},
		{
			name:   "recreate",
			action: deployplan.Recreate,
			field:  "volume_id",
			want:   true,
		},
		{
			name:   "renamed ID",
			action: deployplan.UpdateWithID,
			field:  "id",
			want:   true,
		},
		{
			name:   "renamed name",
			action: deployplan.UpdateWithID,
			field:  "name",
			want:   true,
		},
		{
			name:   "stable internal ID",
			action: deployplan.UpdateWithID,
			field:  "volume_id",
		},
		{
			name:      "parent renamed ID",
			action:    deployplan.UpdateWithID,
			field:     "id",
			stateOnly: true,
			want:      true,
		},
		{
			name:      "parent renamed internal ID",
			action:    deployplan.UpdateWithID,
			field:     "volume_id",
			stateOnly: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			adapters, err := dresources.InitAll(nil)
			require.NoError(t, err)
			p := deployplan.NewPlanDirect()
			p.Plan["resources.volumes.v"] = &deployplan.PlanEntry{
				Action: tc.action, StateOnly: tc.stateOnly, Gone: tc.gone,
				Changes: deployplan.Changes{"comment": {Action: deployplan.Update, Old: "before", New: "after"}},
			}
			b := &DeploymentBundle{Plan: p, Adapters: adapters}
			got, err := b.referenceInvalidated(deployplan.DependsOnEntry{Node: "resources.volumes.v", Label: "${resources.volumes.v." + tc.field + "}"})
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestReferenceInvalidated_SnapshotAndOrdering(t *testing.T) {
	for _, action := range []deployplan.ActionType{deployplan.Create, deployplan.Recreate, deployplan.Delete} {
		p := deployplan.NewPlanDirect()
		p.Plan[resources.SnapshotKey] = &deployplan.PlanEntry{Action: action}
		p.Plan["resources.jobs.prerequisite"] = &deployplan.PlanEntry{Action: action}
		b := &DeploymentBundle{Plan: p}
		for _, dep := range []deployplan.DependsOnEntry{
			{Node: resources.SnapshotKey, Label: resources.SnapshotFullPathRef},
			{Node: "resources.jobs.prerequisite", Label: deployplan.LifecycleDependsOnLabel},
		} {
			got, err := b.referenceInvalidated(dep)
			require.NoError(t, err)
			assert.False(t, got)
		}
	}
}
