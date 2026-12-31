package dresources

import (
	"testing"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/experimental/mocks"
	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/databricks/databricks-sdk-go/service/zeroops"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The object_id reference is synthesized from the resource type, so it is only exercised
// end-to-end by acceptance tests. Pin both the default id field and an override here.
func TestPermissionsPrepareInputConfig(t *testing.T) {
	tests := []struct {
		resourceType string
		resourceKey  string
		expectedRef  string
	}{
		{
			resourceType: "jobs.permissions",
			resourceKey:  "resources.jobs.foo.permissions",
			expectedRef:  "/jobs/${resources.jobs.foo.id}",
		},
		{
			// models use a numeric model_id, not the model name recorded as the CRUD state ID
			resourceType: "models.permissions",
			resourceKey:  "resources.models.foo.permissions",
			expectedRef:  "/registered-models/${resources.models.foo.model_id}",
		},
	}

	for _, tt := range tests {
		t.Run(tt.resourceType, func(t *testing.T) {
			adapter, err := NewAdapter(SupportedResources[tt.resourceType], tt.resourceType, nil)
			require.NoError(t, err)

			input := &[]resources.JobPermission{{Level: "CAN_VIEW", UserName: "alice"}}
			sv, err := adapter.PrepareInputConfig(input, tt.resourceKey)
			require.NoError(t, err)

			assert.Equal(t, &PermissionsState{
				EmbeddedSlice: []StatePermission{{Level: "CAN_VIEW", UserName: "alice"}},
			}, sv.Value)
			assert.Equal(t, map[string]string{"object_id": tt.expectedRef}, sv.Refs)
		})
	}
}

func TestZeroOpsPermissionsDeniedForExistingAgent(t *testing.T) {
	ctx := t.Context()
	m := mocks.NewMockWorkspaceClient(t)
	m.GetMockPermissionsAPI().EXPECT().Get(ctx, iam.GetPermissionRequest{
		RequestObjectType: "zero-ops-agents", RequestObjectId: "monitor",
	}).Return(nil, apierr.ErrPermissionDenied)
	m.GetMockZeroOpsAPI().EXPECT().GetZeroOpsAgent(ctx, zeroops.GetZeroOpsAgentRequest{
		Name: "agents/monitor",
	}).Return(&zeroops.ZeroOpsAgent{Name: "agents/monitor"}, nil)

	r := (&ResourcePermissions{}).New(m.WorkspaceClient)
	_, err := r.DoRead(ctx, "/zero-ops-agents/monitor")
	require.ErrorIs(t, err, apierr.ErrPermissionDenied)
}

// Configure resolves the parent type at init, so an unregistered parent fails before planning.
func TestPermissionsConfigureUnsupportedParent(t *testing.T) {
	_, err := NewAdapter(SupportedResources["jobs.permissions"], "unregistered.permissions", nil)
	assert.ErrorContains(t, err, "unsupported permissions resource type: unregistered")
}

// Resources without PrepareInputConfig get their config through unchanged and add no references.
func TestPrepareInputConfigPassthrough(t *testing.T) {
	adapter, err := NewAdapter(SupportedResources["schemas"], "schemas", nil)
	require.NoError(t, err)

	input := &resources.Schema{Name: "myschema"}
	sv, err := adapter.PrepareInputConfig(input, "resources.schemas.foo")
	require.NoError(t, err)

	assert.Same(t, input, sv.Value)
	assert.Nil(t, sv.Refs)
	assert.False(t, adapter.HasNormalizeResolvedState())
}

func TestPermissionsNormalizeResolvedState(t *testing.T) {
	grants := []StatePermission{
		{Level: "CAN_MANAGE", ServicePrincipalName: "app-a"},
		{Level: "CAN_VIEW", GroupName: "app-a"},
		{Level: "IS_OWNER", ServicePrincipalName: "app-a"},
		{Level: "IS_OWNER", ServicePrincipalName: "app-b"},
		{Level: "CAN_MANAGE", ServicePrincipalName: "app-b"},
		{Level: "CAN_MANAGE", UserName: "aaaaaaaa-bbbb-4ccc-dddd-eeeeeeeeeeee"},
		{Level: "IS_OWNER", ServicePrincipalName: "aaaaaaaa-bbbb-4ccc-dddd-eeeeeeeeeeee"},
	}
	state := &PermissionsState{EmbeddedSlice: append([]StatePermission(nil), grants...)}
	adapter, err := NewAdapter(SupportedResources["jobs.permissions"], "jobs.permissions", nil)
	require.NoError(t, err)
	require.True(t, adapter.HasNormalizeResolvedState())
	unchanged, err := adapter.NormalizeResolvedState(state, []deployplan.DependsOnEntry{{Label: "${resources.jobs.job.id}"}})
	require.NoError(t, err)
	assert.Equal(t, grants, unchanged.(*PermissionsState).EmbeddedSlice)

	result, err := adapter.NormalizeResolvedState(state, []deployplan.DependsOnEntry{{Label: "${resources.service_principals.sp.application_id}"}})
	require.NoError(t, err)
	normalized := result.(*PermissionsState)
	assert.Equal(t, grants, state.EmbeddedSlice)
	assert.Equal(t, []StatePermission{
		{Level: "IS_OWNER", ServicePrincipalName: "app-a"},
		{Level: "CAN_VIEW", GroupName: "app-a"},
		{Level: "IS_OWNER", ServicePrincipalName: "app-b"},
		{Level: "IS_OWNER", ServicePrincipalName: "aaaaaaaa-bbbb-4ccc-dddd-eeeeeeeeeeee"},
	}, normalized.EmbeddedSlice)
}

func TestPermissionsNormalizeServicePrincipalUserName(t *testing.T) {
	const principal = "aaaaaaaa-bbbb-4ccc-dddd-eeeeeeeeeeee"
	input := []resources.JobPermission{
		{Level: "IS_OWNER", UserName: principal},
		{Level: "CAN_VIEW", UserName: "alice@example.test"},
		{Level: "CAN_MANAGE", GroupName: "team"},
		{Level: "CAN_VIEW", ServicePrincipalName: "bbbbbbbb-cccc-4ddd-eeee-ffffffffffff"},
	}
	got, err := toStatePermissions(input)
	require.NoError(t, err)
	want := []StatePermission{
		{Level: "IS_OWNER", ServicePrincipalName: principal},
		{Level: "CAN_VIEW", UserName: "alice@example.test"},
		{Level: "CAN_MANAGE", GroupName: "team"},
		{Level: "CAN_VIEW", ServicePrincipalName: "bbbbbbbb-cccc-4ddd-eeee-ffffffffffff"},
	}
	assert.Equal(t, want, got)
	assert.Equal(t, principal, input[0].UserName)
}

func TestMergePermissionsByPrincipal(t *testing.T) {
	const principal = "aaaaaaaa-bbbb-4ccc-dddd-eeeeeeeeeeee"
	got := MergePermissionsByPrincipal([]resources.Permission{
		{Level: "CAN_VIEW", ServicePrincipalName: principal},
		{Level: "CAN_MANAGE", GroupName: "team"},
		{Level: "CAN_MANAGE", UserName: principal},
		{Level: "CAN_VIEW", GroupName: "team"},
		{Level: "CAN_VIEW", UserName: "alice@example.test"},
	})
	assert.Equal(t, []resources.Permission{
		{Level: "CAN_MANAGE", ServicePrincipalName: principal},
		{Level: "CAN_MANAGE", GroupName: "team"},
		{Level: "CAN_VIEW", UserName: "alice@example.test"},
	}, got)
}
