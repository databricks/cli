package direct

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/bundle/direct/dstate"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/experimental/mocks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type bindEtagState struct {
	Name string `json:"name"`
	Etag string `json:"etag,omitempty"`
}

type bindEtagResource struct {
	etag string
}

func (resource *bindEtagResource) New(_ *databricks.WorkspaceClient) *bindEtagResource {
	return resource
}

func (*bindEtagResource) PrepareState(input *resources.Job) *bindEtagState {
	return &bindEtagState{Name: input.Name}
}

func (resource *bindEtagResource) DoRead(_ context.Context, _ string) (*bindEtagState, error) {
	return &bindEtagState{Name: "bound job", Etag: resource.etag}, nil
}

func (resource *bindEtagResource) DoReadEtag(_ context.Context, _ string) (string, error) {
	return resource.etag, nil
}

func (*bindEtagResource) DoCreate(_ context.Context, _ *bindEtagState) (string, *bindEtagState, error) {
	return "", nil, errors.New("unexpected create during binding")
}

func (*bindEtagResource) DoUpdate(_ context.Context, _ string, _ *bindEtagState, _ *deployplan.PlanEntry) (*bindEtagState, error) {
	return nil, errors.New("unexpected update during binding")
}

func TestBindEtagPolicy(test *testing.T) {
	for _, testCase := range []struct {
		name        string
		requireEtag bool
		remoteEtag  string
		wantEtag    string
		wantAction  deployplan.ActionType
	}{
		{
			name:        "nonlisted resource opts in through policy",
			requireEtag: true,
			remoteEtag:  "remote-etag",
			wantEtag:    "remote-etag",
			wantAction:  deployplan.Skip,
		},
		{
			name:       "etag field alone does not opt in",
			remoteEtag: "remote-etag",
			wantAction: deployplan.Update,
		},
		{
			name:       "resource without etag is unchanged",
			wantAction: deployplan.Skip,
		},
	} {
		test.Run(testCase.name, func(test *testing.T) {
			ctx := logdiag.InitContext(test.Context())
			configRoot, diagnostics := config.LoadFromBytes("databricks.yml", []byte(`
resources:
  jobs:
    bound:
      name: bound job
`))
			require.Empty(test, diagnostics)
			adapter, err := dresources.NewAdapter(&bindEtagResource{etag: testCase.remoteEtag}, "jobs", nil)
			require.NoError(test, err)
			etagField, err := structpath.ParsePattern("etag")
			require.NoError(test, err)
			lifecycle := *adapter.ResourceConfig()
			lifecycle.RequireEtag = testCase.requireEtag
			lifecycle.IgnoreLocalChanges = append(slices.Clone(lifecycle.IgnoreLocalChanges), dresources.FieldRule{
				Field:  etagField,
				Reason: "output_only",
			})
			adapter, err = adapter.WithResourceConfig(&lifecycle)
			require.NoError(test, err)
			// The job has no cluster policy, so planning makes no API call.
			client := mocks.NewMockWorkspaceClient(test).WorkspaceClient
			deployment := &DeploymentBundle{Adapters: map[string]*dresources.Adapter{"jobs": adapter}}
			statePath := filepath.Join(test.TempDir(), "state.json")
			const resourceKey = "resources.jobs.bound"

			result, err := deployment.Bind(ctx, client, configRoot, statePath, resourceKey, "123", nil)
			require.NoError(test, err)
			test.Cleanup(result.Cancel)
			assert.Equal(test, testCase.wantAction, result.Action)
			assert.Equal(test, testCase.wantAction != deployplan.Skip, result.HasChanges)
			require.NoError(test, deployment.FinalizeBind(ctx, client, result))

			err = deployment.StateDB.Open(ctx, statePath, dstate.ReadingFile, dstate.WithRecovery(false), dstate.OpenDmsArgs{})
			require.NoError(test, err)
			entry, found := deployment.StateDB.GetResourceEntry(resourceKey)
			require.True(test, found)
			var boundState bindEtagState
			require.NoError(test, json.Unmarshal(entry.State, &boundState))
			assert.Equal(test, testCase.wantEtag, boundState.Etag)
			assert.Equal(test, "123", entry.ID)

			nextPlan, err := deployment.CalculatePlan(ctx, client, configRoot, nil)
			require.NoError(test, err)
			assert.Equal(test, testCase.wantAction, nextPlan.Plan[resourceKey].Action)
			_, err = deployment.StateDB.Finalize(ctx)
			assert.NoError(test, err)
		})
	}
}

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
			err = b.applyBindPlan(t.Context(), nil, &config.Root{}, statePath, tc.plan, nil, "")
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
