package dresources

import (
	"net/http"
	"testing"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/experimental/mocks"
	"github.com/databricks/databricks-sdk-go/service/dashboards"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func TestIsMissingGenieParentPathError(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{
			name: "standard missing error",
			err: &apierr.APIError{
				StatusCode: 404,
				ErrorCode:  "NOT_FOUND",
				Message:    "not found",
			},
			want: true,
		},
		{
			name: "invalid parameter tree node missing error",
			err: &apierr.APIError{
				StatusCode: 400,
				ErrorCode:  "INVALID_PARAMETER_VALUE",
				Message:    "NOT_FOUND: Tree node with path /Workspace/foo does not exist",
			},
			want: true,
		},
		{
			name: "other invalid parameter error",
			err: &apierr.APIError{
				StatusCode: 400,
				ErrorCode:  "INVALID_PARAMETER_VALUE",
				Message:    "some other validation failure",
			},
			want: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, isMissingGenieParentPathError(tt.err))
		})
	}
}

func TestGenieSpaceDoCreateRetriesWhenParentPathLooksMissing(t *testing.T) {
	ctx := t.Context()
	m := mocks.NewMockWorkspaceClient(t)
	r := (&ResourceGenieSpace{}).New(m.WorkspaceClient)

	req := dashboards.GenieCreateSpaceRequest{
		Title:           "test genie space",
		Description:     "test description",
		ParentPath:      "/Workspace/test-parent",
		WarehouseId:     "test-warehouse-id",
		SerializedSpace: "{}",
	}

	m.GetMockGenieAPI().EXPECT().
		CreateSpace(ctx, req).
		Return(nil, &apierr.APIError{
			StatusCode: 400,
			ErrorCode:  "INVALID_PARAMETER_VALUE",
			Message:    "NOT_FOUND: Tree node with path /Workspace/test-parent does not exist",
		}).
		Once()

	m.GetMockWorkspaceAPI().EXPECT().
		MkdirsByPath(ctx, "/Workspace/test-parent").
		Return(nil).
		Once()

	m.GetMockGenieAPI().EXPECT().
		CreateSpace(ctx, req).
		Return(&dashboards.GenieSpace{
			SpaceId:         "space-id",
			Title:           "test genie space",
			Description:     "test description",
			WarehouseId:     "test-warehouse-id",
			SerializedSpace: "{}",
		}, nil).
		Once()

	id, state, err := r.DoCreate(ctx, &resources.GenieSpaceConfig{
		Title:           "test genie space",
		Description:     "test description",
		ParentPath:      "/Workspace/test-parent",
		WarehouseId:     "test-warehouse-id",
		SerializedSpace: "{}",
	})
	require.NoError(t, err)
	assert.Equal(t, "space-id", id)
	require.NotNil(t, state)
	assert.Equal(t, "test genie space", state.Title)
}

func TestGenieSpaceDoUpdateSendsPlannedEtag(t *testing.T) {
	ctx := t.Context()
	m := mocks.NewMockWorkspaceClient(t)
	r := (&ResourceGenieSpace{}).New(m.WorkspaceClient)

	// A schema migration moved the remote etag past the deployed one (etag-6):
	// the update sends the one the plan read, and state keeps the response's.
	entry := &deployplan.PlanEntry{
		Changes: deployplan.Changes{
			"title": {Action: deployplan.Update, Old: "old", New: "new"},
		},
		RemoteState: &resources.GenieSpaceConfig{Etag: "etag-7", SerializedSpace: `{"version":2}`},
	}

	m.GetMockGenieAPI().EXPECT().
		UpdateSpace(ctx, dashboards.GenieUpdateSpaceRequest{
			SpaceId:         "space-id",
			Title:           "new",
			SerializedSpace: `{"version":2}`,
			Etag:            "etag-7",
			ForceSendFields: []string{"Description"},
		}).
		Return(&dashboards.GenieSpace{
			SpaceId:         "space-id",
			Title:           "new",
			SerializedSpace: `{"version":2}`,
			Etag:            "etag-8",
		}, nil).
		Once()

	config := &resources.GenieSpaceConfig{
		Title:           "new",
		SerializedSpace: `{"version":2}`,
		Etag:            "etag-6",
	}
	state, err := r.DoUpdate(ctx, "space-id", config, entry)
	require.NoError(t, err)
	require.NotNil(t, state)
	assert.Equal(t, "etag-8", state.Etag)
	assert.Equal(t, "etag-8", config.Etag)
}

func TestGenieSpaceDoUpdateAlwaysSendsSerializedSpace(t *testing.T) {
	ctx := t.Context()
	m := mocks.NewMockWorkspaceClient(t)
	r := (&ResourceGenieSpace{}).New(m.WorkspaceClient)

	// Even though the plan entry only marks an unrelated field changed, the body
	// is sent so the deploy converges the space to the bundle config.
	entry := &deployplan.PlanEntry{
		Changes: deployplan.Changes{
			"title": {Action: deployplan.Update, Old: "old", New: "new"},
		},
		RemoteState: &resources.GenieSpaceConfig{Etag: "etag-7", SerializedSpace: "{\"converge\":\"me\"}"},
	}

	m.GetMockGenieAPI().EXPECT().
		UpdateSpace(ctx, dashboards.GenieUpdateSpaceRequest{
			SpaceId:         "space-id",
			Title:           "new",
			SerializedSpace: "{\"converge\":\"me\"}",
			Etag:            "etag-7",
			ForceSendFields: []string{"Description"},
		}).
		Return(&dashboards.GenieSpace{
			SpaceId:         "space-id",
			Title:           "new",
			SerializedSpace: "{\"converge\":\"me\"}",
		}, nil).
		Once()

	state, err := r.DoUpdate(ctx, "space-id", &resources.GenieSpaceConfig{
		Title:           "new",
		SerializedSpace: "{\"converge\":\"me\"}",
	}, entry)
	require.NoError(t, err)
	require.NotNil(t, state)
	assert.Equal(t, "{\"converge\":\"me\"}", state.SerializedSpace)
}

func TestGenieSpaceDoUpdateWithoutSerializedSpaceSendsNoEtag(t *testing.T) {
	ctx := t.Context()
	m := mocks.NewMockWorkspaceClient(t)
	r := (&ResourceGenieSpace{}).New(m.WorkspaceClient)

	// The etag covers only serialized_space, and the API rejects it without one.
	m.GetMockGenieAPI().EXPECT().
		UpdateSpace(ctx, dashboards.GenieUpdateSpaceRequest{
			SpaceId:         "space-id",
			Title:           "new",
			ForceSendFields: []string{"Description"},
		}).
		Return(&dashboards.GenieSpace{SpaceId: "space-id", Title: "new"}, nil).
		Once()

	_, err := r.DoUpdate(ctx, "space-id", &resources.GenieSpaceConfig{Title: "new"}, &deployplan.PlanEntry{})
	require.NoError(t, err)
}

func TestGenieSpaceDoUpdateChecksEtagBeforeWriteBelowPlannedExportVersion(test *testing.T) {
	// The plan read version 2, and the API rejects an etag sent with an older
	// serialized_space, which it migrates on write.
	for _, serializedSpace := range []string{`{"version":1}`, `{}`} {
		test.Run(serializedSpace, func(t *testing.T) {
			ctx := t.Context()
			m := mocks.NewMockWorkspaceClient(t)
			r := (&ResourceGenieSpace{}).New(m.WorkspaceClient)
			entry := &deployplan.PlanEntry{RemoteState: &resources.GenieSpaceConfig{Etag: "etag-7", SerializedSpace: `{"version":2,"data_sources":{}}`}}

			m.GetMockGenieAPI().EXPECT().
				GetSpace(ctx, dashboards.GenieGetSpaceRequest{SpaceId: "space-id", IncludeSerializedSpace: true}).
				Return(&dashboards.GenieSpace{SpaceId: "space-id", Etag: "etag-7"}, nil).
				Once()
			m.GetMockGenieAPI().EXPECT().
				UpdateSpace(ctx, dashboards.GenieUpdateSpaceRequest{
					SpaceId:         "space-id",
					Title:           "new",
					SerializedSpace: serializedSpace,
					ForceSendFields: []string{"Description"},
				}).
				Return(&dashboards.GenieSpace{SpaceId: "space-id", Title: "new", Etag: "etag-8"}, nil).
				Once()

			config := &resources.GenieSpaceConfig{Title: "new", SerializedSpace: serializedSpace}
			_, err := r.DoUpdate(ctx, "space-id", config, entry)
			require.NoError(t, err)
			assert.Equal(t, "etag-8", config.Etag)
		})
	}
}

func TestGenieSpaceDoUpdateBelowPlannedExportVersionFailsOnEditSincePlan(t *testing.T) {
	ctx := t.Context()
	m := mocks.NewMockWorkspaceClient(t)
	r := (&ResourceGenieSpace{}).New(m.WorkspaceClient)
	entry := &deployplan.PlanEntry{RemoteState: &resources.GenieSpaceConfig{Etag: "etag-7", SerializedSpace: `{"version":2}`}}

	// No UpdateSpace call is expected: the space changed after the plan.
	m.GetMockGenieAPI().EXPECT().
		GetSpace(ctx, dashboards.GenieGetSpaceRequest{SpaceId: "space-id", IncludeSerializedSpace: true}).
		Return(&dashboards.GenieSpace{SpaceId: "space-id", Etag: "etag-8"}, nil).
		Once()

	config := &resources.GenieSpaceConfig{Title: "new", SerializedSpace: `{"version":1}`}
	_, err := r.DoUpdate(ctx, "space-id", config, entry)
	require.ErrorContains(t, err, "run 'bundle plan' to create a fresh plan")
	assert.Empty(t, config.Etag)
}

func TestGenieSpaceDoUpdateBelowPlannedExportVersionResendsLostWrite(t *testing.T) {
	ctx := t.Context()
	m := mocks.NewMockWorkspaceClient(t)
	r := (&ResourceGenieSpace{}).New(m.WorkspaceClient)
	entry := &deployplan.PlanEntry{RemoteState: &resources.GenieSpaceConfig{Etag: "etag-7", SerializedSpace: `{"version":2}`}}
	config := &resources.GenieSpaceConfig{Title: "new", SerializedSpace: `{"version":1}`}
	request := dashboards.GenieUpdateSpaceRequest{
		SpaceId:         "space-id",
		Title:           "new",
		SerializedSpace: `{"version":1}`,
		ForceSendFields: []string{"Description"},
	}

	// Only the first attempt reads the space: the second one is the engine's
	// retry of a write whose response was lost, and that write moved the etag.
	m.GetMockGenieAPI().EXPECT().
		GetSpace(ctx, dashboards.GenieGetSpaceRequest{SpaceId: "space-id", IncludeSerializedSpace: true}).
		Return(&dashboards.GenieSpace{SpaceId: "space-id", Etag: "etag-7"}, nil).
		Once()
	m.GetMockGenieAPI().EXPECT().
		UpdateSpace(ctx, request).
		Return(nil, &apierr.APIError{StatusCode: http.StatusGatewayTimeout}).
		Once()
	m.GetMockGenieAPI().EXPECT().
		UpdateSpace(ctx, request).
		Return(&dashboards.GenieSpace{SpaceId: "space-id", Title: "new", Etag: "etag-9"}, nil).
		Once()

	_, err := r.DoUpdate(ctx, "space-id", config, entry)
	require.Error(t, err)
	require.True(t, retry.IsTransient(ctx, err), "the engine retries this error")

	_, err = r.DoUpdate(ctx, "space-id", config, entry)
	require.NoError(t, err)
	assert.Equal(t, "etag-9", config.Etag)
}

func TestGenieSpaceDoUpdateWithoutPlannedEtagFails(t *testing.T) {
	ctx := t.Context()
	m := mocks.NewMockWorkspaceClient(t)
	r := (&ResourceGenieSpace{}).New(m.WorkspaceClient)

	config := &resources.GenieSpaceConfig{Title: "new", SerializedSpace: `{"version":2}`, Etag: "etag-6"}
	_, err := r.DoUpdate(ctx, "space-id", config, &deployplan.PlanEntry{
		RemoteState: &resources.GenieSpaceConfig{SerializedSpace: `{"version":2}`},
	})
	require.ErrorContains(t, err, "cannot update Genie space without a planned etag")
}

func TestGenieSpaceDoUpdateRecoversAppliedWrite(t *testing.T) {
	ctx := t.Context()
	m := mocks.NewMockWorkspaceClient(t)
	r := (&ResourceGenieSpace{}).New(m.WorkspaceClient)
	config := &resources.GenieSpaceConfig{
		Title:           "new",
		WarehouseId:     "wh",
		ParentPath:      "/Workspace/Users/me",
		SerializedSpace: `{"version":2,"config":{"sample_questions":[]}}`,
	}
	entry := &deployplan.PlanEntry{RemoteState: &resources.GenieSpaceConfig{Etag: "etag-7", SerializedSpace: `{"version":2}`}}

	m.GetMockGenieAPI().EXPECT().
		UpdateSpace(ctx, mock.MatchedBy(func(req dashboards.GenieUpdateSpaceRequest) bool {
			return req.Etag == "etag-7"
		})).
		Return(nil, &apierr.APIError{StatusCode: http.StatusGatewayTimeout}).
		Once()
	// The read shows the written content in another JSON layout without its empty
	// config section, as the export leaves it out, and the path without /Workspace.
	m.GetMockGenieAPI().EXPECT().
		GetSpace(mock.Anything, dashboards.GenieGetSpaceRequest{SpaceId: "space-id", IncludeSerializedSpace: true}).
		Return(&dashboards.GenieSpace{
			SpaceId:         "space-id",
			Title:           "new",
			WarehouseId:     "wh",
			ParentPath:      "/Users/me",
			SerializedSpace: `{"version": 2}`,
			Etag:            "etag-8",
		}, nil).
		Once()

	state, err := r.DoUpdate(ctx, "space-id", config, entry)
	require.NoError(t, err)
	assert.Equal(t, "etag-8", state.Etag)
	assert.Equal(t, "etag-8", config.Etag)
}

func TestGenieSpaceDoUpdateRecoversMetadataVisibleAfterSerializedSpace(t *testing.T) {
	ctx := env.Set(t.Context(), retry.IntervalMsVariable, "1")
	m := mocks.NewMockWorkspaceClient(t)
	r := (&ResourceGenieSpace{}).New(m.WorkspaceClient)
	config := &resources.GenieSpaceConfig{Title: "new", SerializedSpace: `{"version":2}`}
	entry := &deployplan.PlanEntry{RemoteState: &resources.GenieSpaceConfig{Etag: "etag-7", SerializedSpace: `{"version":2,"text_instructions":"old"}`}}
	getReq := dashboards.GenieGetSpaceRequest{SpaceId: "space-id", IncludeSerializedSpace: true}

	// An SDK retry of an applied write conflicts with its own new etag.
	m.GetMockGenieAPI().EXPECT().
		UpdateSpace(ctx, mock.Anything).
		Return(nil, &apierr.APIError{StatusCode: http.StatusConflict, ErrorCode: "ABORTED"}).
		Once()
	m.GetMockGenieAPI().EXPECT().
		GetSpace(mock.Anything, getReq).
		Return(&dashboards.GenieSpace{SpaceId: "space-id", Title: "old", SerializedSpace: `{"version":2}`, Etag: "etag-8"}, nil).
		Once()
	m.GetMockGenieAPI().EXPECT().
		GetSpace(mock.Anything, getReq).
		Return(&dashboards.GenieSpace{SpaceId: "space-id", Title: "new", SerializedSpace: `{"version":2}`, Etag: "etag-8"}, nil).
		Once()

	state, err := r.DoUpdate(ctx, "space-id", config, entry)
	require.NoError(t, err)
	assert.Equal(t, "new", state.Title)
	assert.Equal(t, "etag-8", config.Etag)
}

func TestGenieSpaceDoUpdateDoesNotAdoptConcurrentEdit(test *testing.T) {
	for _, testCase := range []struct {
		name       string
		updateErr  *apierr.APIError
		wantAdvice bool
	}{
		{
			name:       "etag conflict",
			updateErr:  &apierr.APIError{StatusCode: http.StatusConflict, ErrorCode: "ABORTED"},
			wantAdvice: true,
		},
		{
			name:      "unrecovered transient error",
			updateErr: &apierr.APIError{StatusCode: http.StatusGatewayTimeout, ErrorCode: "DEADLINE_EXCEEDED"},
		},
	} {
		test.Run(testCase.name, func(t *testing.T) {
			ctx := t.Context()
			m := mocks.NewMockWorkspaceClient(t)
			r := (&ResourceGenieSpace{}).New(m.WorkspaceClient)
			config := &resources.GenieSpaceConfig{Title: "new", SerializedSpace: `{"version":2}`}
			entry := &deployplan.PlanEntry{RemoteState: &resources.GenieSpaceConfig{Etag: "etag-7", SerializedSpace: `{"version":2}`}}

			m.GetMockGenieAPI().EXPECT().
				UpdateSpace(ctx, mock.Anything).
				Return(nil, testCase.updateErr).
				Once()
			m.GetMockGenieAPI().EXPECT().
				GetSpace(mock.Anything, dashboards.GenieGetSpaceRequest{SpaceId: "space-id", IncludeSerializedSpace: true}).
				Return(&dashboards.GenieSpace{
					SpaceId:         "space-id",
					Title:           "new",
					SerializedSpace: `{"version":2,"text_instructions":"edited in the UI"}`,
					Etag:            "etag-8",
				}, nil).
				Once()

			_, err := r.DoUpdate(ctx, "space-id", config, entry)
			require.ErrorIs(t, err, testCase.updateErr)
			if testCase.wantAdvice {
				assert.ErrorContains(t, err, "run 'bundle plan' to create a fresh plan")
			} else {
				assert.NotContains(t, err.Error(), "bundle plan")
			}
			assert.Empty(t, config.Etag)
		})
	}
}

func TestGenieSpaceDoUpdateConflictWithUnchangedSerializedSpaceFailsAtOnce(t *testing.T) {
	ctx := t.Context()
	m := mocks.NewMockWorkspaceClient(t)
	r := (&ResourceGenieSpace{}).New(m.WorkspaceClient)
	// Only the title changes, so seeing the planned serialized_space shows nothing about the write.
	config := &resources.GenieSpaceConfig{Title: "new", SerializedSpace: `{"version":2}`}
	entry := &deployplan.PlanEntry{RemoteState: &resources.GenieSpaceConfig{Etag: "etag-7", SerializedSpace: `{"version":2}`}}
	updateErr := &apierr.APIError{StatusCode: http.StatusConflict, ErrorCode: "ABORTED"}

	m.GetMockGenieAPI().EXPECT().
		UpdateSpace(ctx, mock.Anything).
		Return(nil, updateErr).
		Once()
	m.GetMockGenieAPI().EXPECT().
		GetSpace(mock.Anything, dashboards.GenieGetSpaceRequest{SpaceId: "space-id", IncludeSerializedSpace: true}).
		Return(&dashboards.GenieSpace{SpaceId: "space-id", Title: "old", SerializedSpace: `{ "version": 2 }`, Etag: "etag-8"}, nil).
		Once()

	_, err := r.DoUpdate(ctx, "space-id", config, entry)
	require.ErrorIs(t, err, updateErr)
	assert.ErrorContains(t, err, "run 'bundle plan' to create a fresh plan")
}

func TestGenieSpaceOverrideChangeDescEtag(t *testing.T) {
	r := &ResourceGenieSpace{}
	etagPath := structpath.MustParsePath("etag")

	t.Run("Skip when stored matches remote", func(t *testing.T) {
		change := &ChangeDesc{Old: "etag-7", Remote: "etag-7"}
		require.NoError(t, r.OverrideChangeDesc(t.Context(), etagPath, change, nil))
		assert.Equal(t, deployplan.Skip, change.Action)
	})

	t.Run("Update when stored differs from remote", func(t *testing.T) {
		change := &ChangeDesc{Old: "etag-7", Remote: "etag-8"}
		require.NoError(t, r.OverrideChangeDesc(t.Context(), etagPath, change, nil))
		assert.Equal(t, deployplan.Update, change.Action)
	})

	t.Run("Other paths are untouched", func(t *testing.T) {
		titlePath := structpath.MustParsePath("title")
		change := &ChangeDesc{Action: deployplan.Update, Old: "a", Remote: "b"}
		require.NoError(t, r.OverrideChangeDesc(t.Context(), titlePath, change, nil))
		assert.Equal(t, deployplan.Update, change.Action)
	})
}
