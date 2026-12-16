package dresources

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/common/types/fieldmask"
	"github.com/databricks/databricks-sdk-go/experimental/mocks"
	"github.com/databricks/databricks-sdk-go/service/genieagents"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func TestGenieAgentDoReadEtag(t *testing.T) {
	for _, tc := range []struct {
		name      string
		remote    *genieagents.GenieAgent
		readErr   error
		want      string
		wantErr   error
		wantError string
	}{
		{
			name:   "one GET returns the definition etag",
			remote: &genieagents.GenieAgent{Name: "agents/agent-id", Etag: "etag-1"},
			want:   "etag-1",
		},
		{
			name:      "missing etag fails closed",
			remote:    &genieagents.GenieAgent{Name: "agents/agent-id"},
			wantError: "remote state etag is missing or empty",
		},
		{
			name:    "missing agent error is preserved",
			readErr: apierr.ErrNotFound,
			wantErr: apierr.ErrNotFound,
		},
		{
			name:    "read failure is preserved",
			readErr: apierr.ErrPermissionDenied,
			wantErr: apierr.ErrPermissionDenied,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			clientMock := mocks.NewMockWorkspaceClient(t)
			agents := clientMock.GetMockGenieAgentsAPI()
			agents.EXPECT().GetGenieAgent(ctx, genieagents.GetGenieAgentRequest{Name: "agents/agent-id"}).Return(tc.remote, tc.readErr).Once()
			resource := (&ResourceGenieAgent{}).New(clientMock.WorkspaceClient)

			etag, err := resource.DoReadEtag(ctx, "agent-id")
			assert.Equal(t, tc.want, etag)
			switch {
			case tc.wantErr != nil:
				require.ErrorIs(t, err, tc.wantErr)
			case tc.wantError != "":
				require.ErrorContains(t, err, tc.wantError)
			default:
				require.NoError(t, err)
			}
			assert.Len(t, agents.Calls, 1)
		})
	}
}

// The plan-time token guards updates; the deployed token is saved separately.
func TestGenieAgentDoUpdateSendsPlannedEtag(t *testing.T) {
	ctx := t.Context()
	m := mocks.NewMockWorkspaceClient(t)
	r := (&ResourceGenieAgent{}).New(m.WorkspaceClient)

	config := &resources.GenieAgentConfig{
		DisplayName: "new",
		WarehouseId: "wh",
		Etag:        "deployed-etag",
	}
	entry := &deployplan.PlanEntry{
		RemoteState: &resources.GenieAgentConfig{Etag: "etag-3"},
	}

	m.GetMockGenieAgentsAPI().EXPECT().
		UpdateGenieAgent(ctx, genieagents.UpdateGenieAgentRequest{
			Etag:       "etag-3",
			GenieAgent: config.GenieAgent,
			Name:       "agents/agent-id",
			UpdateMask: fieldmask.FieldMask{Paths: []string{"*"}},
		}).
		Return(&genieagents.GenieAgent{Name: "agents/agent-id", DisplayName: "new", Etag: "etag-4"}, nil).
		Once()

	remote, err := r.DoUpdate(ctx, "agent-id", config, entry)
	require.NoError(t, err)
	require.Equal(t, "agent-id", remote.GenieAgentId)
	require.Equal(t, "new", remote.DisplayName)
	require.Equal(t, "etag-4", config.Etag)
}

func TestGenieAgentDoUpdateWithoutPlannedEtagFails(t *testing.T) {
	ctx := t.Context()
	m := mocks.NewMockWorkspaceClient(t)
	r := (&ResourceGenieAgent{}).New(m.WorkspaceClient)

	config := &resources.GenieAgentConfig{DisplayName: "new", WarehouseId: "wh"}
	_, err := r.DoUpdate(ctx, "agent-id", config, &deployplan.PlanEntry{})
	require.ErrorContains(t, err, "cannot update Genie Agent without a planned etag")
}

func TestGenieAgentDoUpdateRecoversAppliedWrite(t *testing.T) {
	ctx := t.Context()
	m := mocks.NewMockWorkspaceClient(t)
	r := (&ResourceGenieAgent{}).New(m.WorkspaceClient)
	config := &resources.GenieAgentConfig{DisplayName: "new", WarehouseId: "wh"}
	entry := &deployplan.PlanEntry{RemoteState: &resources.GenieAgentConfig{Etag: "etag-3"}}
	updateErr := &apierr.APIError{StatusCode: http.StatusGatewayTimeout}

	m.GetMockGenieAgentsAPI().EXPECT().
		UpdateGenieAgent(ctx, genieagents.UpdateGenieAgentRequest{
			Etag:       "etag-3",
			GenieAgent: config.GenieAgent,
			Name:       "agents/agent-id",
			UpdateMask: fieldmask.FieldMask{Paths: []string{"*"}},
		}).
		Return(nil, updateErr).
		Once()
	m.GetMockGenieAgentsAPI().EXPECT().
		GetGenieAgent(mock.Anything, genieagents.GetGenieAgentRequest{Name: "agents/agent-id"}).
		Return(&genieagents.GenieAgent{Name: "agents/agent-id", DisplayName: "new", WarehouseId: "wh", Etag: "etag-4"}, nil).
		Once()

	remote, err := r.DoUpdate(ctx, "agent-id", config, entry)
	require.NoError(t, err)
	require.Equal(t, "etag-4", config.Etag)
	require.Equal(t, "etag-4", remote.Etag)
}

func TestGenieAgentDoUpdateDoesNotAdoptConcurrentEdit(test *testing.T) {
	for _, testCase := range []struct {
		name         string
		updateErr    *apierr.APIError
		recoveryRead bool
		wantAdvice   bool
	}{
		{
			name:         "etag conflict",
			updateErr:    &apierr.APIError{StatusCode: http.StatusConflict, ErrorCode: "ABORTED"},
			recoveryRead: true,
			wantAdvice:   true,
		},
		{
			name:         "unrecovered transient error",
			updateErr:    &apierr.APIError{StatusCode: http.StatusGatewayTimeout, ErrorCode: "DEADLINE_EXCEEDED"},
			recoveryRead: true,
		},
		{
			name:      "permanent error",
			updateErr: &apierr.APIError{StatusCode: http.StatusBadRequest, ErrorCode: "INVALID_PARAMETER_VALUE"},
		},
	} {
		test.Run(testCase.name, func(test *testing.T) {
			ctx := test.Context()
			clientMock := mocks.NewMockWorkspaceClient(test)
			agents := clientMock.GetMockGenieAgentsAPI()
			resource := (&ResourceGenieAgent{}).New(clientMock.WorkspaceClient)
			config := &resources.GenieAgentConfig{DisplayName: "new", WarehouseId: "wh", Etag: "deployed-etag"}
			entry := &deployplan.PlanEntry{RemoteState: &resources.GenieAgentConfig{Etag: "planned-etag"}}
			agents.EXPECT().UpdateGenieAgent(ctx, genieagents.UpdateGenieAgentRequest{
				Etag:       "planned-etag",
				GenieAgent: config.GenieAgent,
				Name:       "agents/agent-id",
				UpdateMask: fieldmask.FieldMask{Paths: []string{"*"}},
			}).Return(nil, testCase.updateErr).Once()
			if testCase.recoveryRead {
				// A changed etag means a changed definition, so the other writer edited it.
				agents.EXPECT().GetGenieAgent(mock.Anything, genieagents.GetGenieAgentRequest{Name: "agents/agent-id"}).
					Return(&genieagents.GenieAgent{Name: "agents/agent-id", DisplayName: "other", WarehouseId: "wh", Etag: "other-etag", Definition: genieAgentTestDefinition("other")}, nil).Once()
			}

			remote, err := resource.DoUpdate(ctx, "agent-id", config, entry)
			require.ErrorIs(test, err, testCase.updateErr)
			apiErr, ok := errors.AsType[*apierr.APIError](err)
			require.True(test, ok)
			assert.Same(test, testCase.updateErr, apiErr)
			if testCase.wantAdvice {
				assert.ErrorContains(test, err, "inspect the remote resource")
				assert.ErrorContains(test, err, "run 'bundle plan' to create a fresh plan")
			} else {
				assert.Same(test, testCase.updateErr, err)
			}
			assert.Nil(test, remote)
			assert.Equal(test, "deployed-etag", config.Etag)
		})
	}
}

func TestGenieAgentDoUpdatePreservesOriginalErrorWhenRecoveryReadFails(t *testing.T) {
	ctx := t.Context()
	m := mocks.NewMockWorkspaceClient(t)
	r := (&ResourceGenieAgent{}).New(m.WorkspaceClient)
	config := &resources.GenieAgentConfig{DisplayName: "new", WarehouseId: "wh"}
	entry := &deployplan.PlanEntry{RemoteState: &resources.GenieAgentConfig{Etag: "etag-3"}}
	updateErr := &apierr.APIError{StatusCode: http.StatusGatewayTimeout}
	readErr := errors.New("read failed")

	m.GetMockGenieAgentsAPI().EXPECT().
		UpdateGenieAgent(ctx, genieagents.UpdateGenieAgentRequest{
			Etag:       "etag-3",
			GenieAgent: config.GenieAgent,
			Name:       "agents/agent-id",
			UpdateMask: fieldmask.FieldMask{Paths: []string{"*"}},
		}).
		Return(nil, updateErr).
		Once()
	m.GetMockGenieAgentsAPI().EXPECT().
		GetGenieAgent(mock.Anything, genieagents.GetGenieAgentRequest{Name: "agents/agent-id"}).
		Return(nil, readErr).
		Once()

	_, err := r.DoUpdate(ctx, "agent-id", config, entry)
	require.ErrorIs(t, err, updateErr)
}

func genieAgentTestDefinition(instruction string) genieagents.GenieAgentDefinition {
	return genieagents.GenieAgentDefinition{
		Instructions: &genieagents.GenieAgentInstructions{
			TextInstruction: &genieagents.GenieAgentTextInstruction{Content: instruction},
		},
	}
}

// The agent's etag covers only its definition, and a read can show the new
// definition before the metadata written with it.
func TestGenieAgentDoUpdateRecoversMetadataVisibleAfterDefinition(t *testing.T) {
	ctx := env.Set(t.Context(), retry.IntervalMsVariable, "1")
	m := mocks.NewMockWorkspaceClient(t)
	r := (&ResourceGenieAgent{}).New(m.WorkspaceClient)
	config := &resources.GenieAgentConfig{}
	config.DisplayName = "new"
	config.WarehouseId = "wh"
	config.Definition = genieAgentTestDefinition("desired")
	entry := &deployplan.PlanEntry{RemoteState: &resources.GenieAgentConfig{Etag: "etag-3"}}
	updateErr := &apierr.APIError{StatusCode: http.StatusConflict, ErrorCode: "ABORTED"}

	m.GetMockGenieAgentsAPI().EXPECT().
		UpdateGenieAgent(ctx, genieagents.UpdateGenieAgentRequest{
			Etag:       "etag-3",
			GenieAgent: config.GenieAgent,
			Name:       "agents/agent-id",
			UpdateMask: fieldmask.FieldMask{Paths: []string{"*"}},
		}).
		Return(nil, updateErr).
		Once()
	m.GetMockGenieAgentsAPI().EXPECT().
		GetGenieAgent(mock.Anything, genieagents.GetGenieAgentRequest{Name: "agents/agent-id"}).
		Return(&genieagents.GenieAgent{Name: "agents/agent-id", DisplayName: "old", WarehouseId: "wh", Etag: "etag-4", Definition: genieAgentTestDefinition("desired")}, nil).
		Twice()
	m.GetMockGenieAgentsAPI().EXPECT().
		GetGenieAgent(mock.Anything, genieagents.GetGenieAgentRequest{Name: "agents/agent-id"}).
		Return(&genieagents.GenieAgent{Name: "agents/agent-id", DisplayName: "new", WarehouseId: "wh", Etag: "etag-4", Definition: genieAgentTestDefinition("desired")}, nil).
		Once()

	remote, err := r.DoUpdate(ctx, "agent-id", config, entry)
	require.NoError(t, err)
	require.Equal(t, "etag-4", config.Etag)
	require.Equal(t, "new", remote.DisplayName)
}

func TestGenieAgentDoUpdateFailsWhenMetadataNeverMatches(t *testing.T) {
	ctx, cancel := context.WithTimeout(env.Set(t.Context(), retry.IntervalMsVariable, "1"), 200*time.Millisecond)
	defer cancel()
	m := mocks.NewMockWorkspaceClient(t)
	r := (&ResourceGenieAgent{}).New(m.WorkspaceClient)
	config := &resources.GenieAgentConfig{}
	config.DisplayName = "new"
	config.WarehouseId = "wh"
	config.Etag = "deployed-etag"
	config.Definition = genieAgentTestDefinition("desired")
	entry := &deployplan.PlanEntry{RemoteState: &resources.GenieAgentConfig{Etag: "etag-3"}}
	updateErr := &apierr.APIError{StatusCode: http.StatusConflict, ErrorCode: "ABORTED"}

	m.GetMockGenieAgentsAPI().EXPECT().
		UpdateGenieAgent(ctx, genieagents.UpdateGenieAgentRequest{
			Etag:       "etag-3",
			GenieAgent: config.GenieAgent,
			Name:       "agents/agent-id",
			UpdateMask: fieldmask.FieldMask{Paths: []string{"*"}},
		}).
		Return(nil, updateErr).
		Once()
	// A concurrent metadata edit keeps the etag, so it looks like metadata that is not visible yet.
	m.GetMockGenieAgentsAPI().EXPECT().
		GetGenieAgent(mock.Anything, genieagents.GetGenieAgentRequest{Name: "agents/agent-id"}).
		Return(&genieagents.GenieAgent{Name: "agents/agent-id", DisplayName: "concurrent", WarehouseId: "wh", Etag: "etag-4", Definition: genieAgentTestDefinition("desired")}, nil)

	remote, err := r.DoUpdate(ctx, "agent-id", config, entry)
	require.ErrorIs(t, err, updateErr)
	assert.ErrorContains(t, err, "run 'bundle plan' to create a fresh plan")
	assert.Nil(t, remote)
	assert.Equal(t, "deployed-etag", config.Etag)
}

// User-authored server fields must not reach the local diff.
func TestGenieAgentPrepareStateZeroesServerDerivedFields(t *testing.T) {
	input := &resources.GenieAgent{
		GenieAgentId:        "agent-id",
		Name:                "agents/agent-id",
		Etag:                "etag-3",
		EffectiveParentPath: "/Users/someone",
		DisplayName:         "name",
	}

	state := (&ResourceGenieAgent{}).PrepareState(input)
	require.Empty(t, state.Name)
	require.Empty(t, state.Etag)
	require.Empty(t, state.EffectiveParentPath)
	require.Nil(t, state.CreateTime)
	require.Nil(t, state.UpdateTime)
	require.Equal(t, "name", state.DisplayName)
	require.Equal(t, "agent-id", state.GenieAgentId)
}

func TestResponseToGenieAgentConfigParentPath(t *testing.T) {
	for _, tc := range []struct {
		name, echoed, effective, want string
	}{
		{"unmanaged", "", "/Users/moved", ""},
		{"moved", "/Workspace/Users/original", "/Users/moved", "/Workspace/Users/moved"},
		{"prefixed", "/Workspace/Users/original", "/Workspace/Users/moved", "/Workspace/Users/moved"},
		{"no effective path", "/Workspace/Users/original", "", "/Workspace/Users/original"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			agent := &genieagents.GenieAgent{ParentPath: tc.echoed, EffectiveParentPath: tc.effective}
			config := responseToGenieAgentConfig(agent)
			require.Equal(t, tc.want, config.ParentPath)
			require.Equal(t, tc.echoed, agent.ParentPath)
		})
	}
}

func TestGenieAgentPrepareStateParentPath(t *testing.T) {
	for _, parentPath := range []string{"", "/Users/someone", "/Workspace/Users/someone"} {
		t.Run(parentPath, func(t *testing.T) {
			state := (&ResourceGenieAgent{}).PrepareState(&resources.GenieAgent{ParentPath: parentPath})
			if parentPath == "" {
				require.Empty(t, state.ParentPath)
			} else {
				require.Equal(t, "/Workspace/Users/someone", state.ParentPath)
			}
		})
	}
}

func TestGenieAgentDoCreatePersistsEtag(t *testing.T) {
	ctx := t.Context()
	m := mocks.NewMockWorkspaceClient(t)
	r := (&ResourceGenieAgent{}).New(m.WorkspaceClient)
	config := &resources.GenieAgentConfig{DisplayName: "new", WarehouseId: "wh"}
	m.GetMockGenieAgentsAPI().EXPECT().CreateGenieAgent(ctx, genieagents.CreateGenieAgentRequest{
		GenieAgent: config.GenieAgent,
	}).Return(&genieagents.GenieAgent{Name: "agents/agent-id", Etag: "etag-1"}, nil).Once()
	id, _, err := r.DoCreate(ctx, config)
	require.NoError(t, err)
	require.Equal(t, "agent-id", id)
	require.Equal(t, "etag-1", config.Etag)
}
