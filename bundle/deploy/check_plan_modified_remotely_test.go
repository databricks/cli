package deploy

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct/dstate"
	"github.com/databricks/cli/libs/exitcode"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCheckPlanModifiedRemotely(t *testing.T) {
	for _, tc := range []struct {
		name string
		// resource defaults to a Genie Agent.
		resource string
		// entry is the resource's plan entry; nil leaves the resource out of the plan.
		entry     *deployplan.PlanEntry
		force     bool
		baseline  string
		wantError string
	}{
		{
			name: "saved snapshot",
			entry: &deployplan.PlanEntry{
				Action:      deployplan.Update,
				RemoteState: map[string]any{"etag": "v2"},
			},
			baseline:  "v1",
			wantError: "has been modified remotely",
		},
		{
			name: "typed snapshot",
			entry: &deployplan.PlanEntry{
				Action:      deployplan.Update,
				RemoteState: &resources.GenieAgentConfig{Etag: "v2"},
			},
			baseline:  "v1",
			wantError: "has been modified remotely",
		},
		{
			name: "force acknowledges drift",
			entry: &deployplan.PlanEntry{
				Action:      deployplan.Update,
				RemoteState: map[string]any{"etag": "v2"},
			},
			force:    true,
			baseline: "v1",
		},
		{
			name: "missing snapshot even with force",
			entry: &deployplan.PlanEntry{
				Action: deployplan.Update,
			},
			force:     true,
			baseline:  "v1",
			wantError: "missing its remote etag",
		},
		{
			name: "missing snapshot etag",
			entry: &deployplan.PlanEntry{
				Action:      deployplan.Update,
				RemoteState: map[string]any{},
			},
			baseline:  "v1",
			wantError: "missing its remote etag",
		},
		{
			name: "legacy baseline",
			entry: &deployplan.PlanEntry{
				Action:      deployplan.Update,
				RemoteState: map[string]any{"etag": "v2"},
			},
		},
		{
			name: "same baseline",
			entry: &deployplan.PlanEntry{
				Action:      deployplan.Update,
				RemoteState: map[string]any{"etag": "v1"},
			},
			baseline: "v1",
		},
		{
			name: "destroy",
			entry: &deployplan.PlanEntry{
				Action: deployplan.Delete,
			},
			baseline: "v1",
		},
		{
			name: "create",
			entry: &deployplan.PlanEntry{
				Action: deployplan.Create,
			},
		},
		{
			name: "recreate",
			entry: &deployplan.PlanEntry{
				Action:      deployplan.Recreate,
				RemoteState: map[string]any{"etag": "v2"},
			},
			baseline:  "v1",
			wantError: "has been modified remotely",
		},
		{
			name: "state only",
			entry: &deployplan.PlanEntry{
				Action:    deployplan.Update,
				StateOnly: true,
			},
			baseline: "v1",
		},
		{
			name:     "unselected resource",
			baseline: "v1",
		},
		{
			name:     "other etag policy",
			resource: "resources.genie_spaces.space",
			entry: &deployplan.PlanEntry{
				Action:      deployplan.Update,
				RemoteState: map[string]any{"etag": "v2"},
			},
			baseline: "v1",
		},
		{
			name:     "subresource",
			resource: "resources.genie_agents.agent.permissions",
			entry: &deployplan.PlanEntry{
				Action: deployplan.Update,
			},
			baseline: "v1",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			key := tc.resource
			if key == "" {
				key = "resources.genie_agents.agent"
			}
			b := &bundle.Bundle{Config: config.Root{Bundle: config.Bundle{Force: tc.force}}}
			data := dstate.NewDatabase("lineage", 1)
			baseline, err := json.Marshal(map[string]string{"etag": tc.baseline})
			require.NoError(t, err)
			data.State[key] = dstate.ResourceEntry{ID: "id", State: baseline}
			b.DeploymentBundle.StateDB.OpenWithData(filepath.Join(t.TempDir(), "resources.json"), data)
			plan := deployplan.NewPlanDirect()
			if tc.entry != nil {
				plan.Plan[key] = tc.entry
			}
			// Config deliberately has no resource: saved-plan checks must follow
			// the selected plan rather than the current authored bundle.
			diags := CheckPlanModifiedRemotely(plan).Apply(t.Context(), b)
			if tc.wantError == "" {
				assert.Empty(t, diags)
			} else if assert.Len(t, diags, 1) {
				assert.Contains(t, diags[0].Summary, tc.wantError)
				// A missing or changed etag is not a configuration that does not validate, though the diagnostic
				// points into it.
				require.Error(t, diags[0].Err)
				assert.Equal(t, exitcode.Failure, exitcode.FromError(diags[0].Err))
			}
		})
	}
}
