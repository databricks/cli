package direct

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct/dstate"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The bind plan is made against the state when the prompt opens. If the state changes or vanishes
// before the user approves, applying the plan is refused and the state is left as it is.
func TestApplyBindPlanRefusesAStateChangedSincePlanning(t *testing.T) {
	const boundKey = "resources.fakes.bound"
	path := filepath.Join(t.TempDir(), "resources.json")
	seedDeploymentState(t, path, "resources.fakes.other", "other-id", &emptyIDState{Name: "other"}, nil)

	db := &dstate.DeploymentState{}
	require.NoError(t, db.Open(t.Context(), path, dstate.ReadingFile, dstate.WithRecovery(true), dstate.OpenDmsArgs{}))
	serial, lineage, features := db.GetSerial(), db.Data.Lineage, db.StateFeatures()
	_, err := db.Finalize(t.Context())
	require.NoError(t, err)
	require.NotEmpty(t, lineage)

	bindPlan := func(serial int, lineage string) *deployplan.Plan {
		plan := deployplan.NewPlanDirect()
		plan.Serial = serial
		plan.Lineage = lineage
		plan.Features = features
		plan.Plan[boundKey] = &deployplan.PlanEntry{Action: deployplan.Update, StateOnly: true, ID: "bound-id"}
		return plan
	}

	for name, tc := range map[string]struct {
		plan    *deployplan.Plan
		vanish  bool
		wantErr string
	}{
		"another write since planning": {
			plan:    bindPlan(serial-1, lineage),
			wantErr: "the state has been modified since the plan was created",
		},
		"another deployment's state": {
			plan:    bindPlan(serial, "other-lineage"),
			wantErr: "does not match state lineage",
		},
		"state removed since planning": {
			plan:    bindPlan(serial, lineage),
			vanish:  true,
			wantErr: "does not match state lineage",
		},
	} {
		t.Run(name, func(t *testing.T) {
			statePath := filepath.Join(t.TempDir(), "resources.json")
			before, err := os.ReadFile(path)
			require.NoError(t, err)
			if !tc.vanish {
				require.NoError(t, os.WriteFile(statePath, before, 0o600))
			}

			b := &DeploymentBundle{}
			err = b.applyBindPlan(t.Context(), nil, statePath, tc.plan, nil, "")
			require.ErrorContains(t, err, tc.wantErr)

			if tc.vanish {
				assert.NoFileExists(t, statePath)
				return
			}
			after, err := os.ReadFile(statePath)
			require.NoError(t, err)
			assert.Equal(t, string(before), string(after))
		})
	}
}
