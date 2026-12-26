package dresources

import (
	"net/http"
	"testing"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/libs/structs/structdiff"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/databricks/databricks-sdk-go/experimental/mocks"
	"github.com/databricks/databricks-sdk-go/listing"
	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func TestServicePrincipalPermissionsConversion(t *testing.T) {
	const uuid = "aaaaaaaa-bbbb-4ccc-dddd-eeeeeeeeeeee"
	tests := []struct {
		name       string
		permission resources.ServicePrincipalPermission
		want       ServicePrincipalGrant
		wantErr    bool
	}{
		{
			name:       "user role",
			permission: resources.ServicePrincipalPermission{Level: resources.ServicePrincipalPermissionCanUse, UserName: "user@example.test"},
			want:       ServicePrincipalGrant{Principal: "users/user@example.test", CanUse: true},
		},
		{
			name:       "manager includes user",
			permission: resources.ServicePrincipalPermission{Level: resources.ServicePrincipalPermissionCanManage, UserName: "user@example.test"},
			want:       ServicePrincipalGrant{Principal: "users/user@example.test", CanUse: true, CanManage: true},
		},
		{
			name:       "account group",
			permission: resources.ServicePrincipalPermission{Level: resources.ServicePrincipalPermissionCanUse, GroupName: "team"},
			want:       ServicePrincipalGrant{Principal: "groups/team", CanUse: true},
		},
		{
			name:       "UUID user name",
			permission: resources.ServicePrincipalPermission{Level: resources.ServicePrincipalPermissionCanUse, UserName: uuid},
			want:       ServicePrincipalGrant{Principal: "servicePrincipals/" + uuid, CanUse: true},
		},
		{
			name:       "missing principal",
			permission: resources.ServicePrincipalPermission{Level: resources.ServicePrincipalPermissionCanUse},
			wantErr:    true,
		},
		{
			name:       "multiple principals",
			permission: resources.ServicePrincipalPermission{Level: resources.ServicePrincipalPermissionCanUse, UserName: "user@example.test", GroupName: "team"},
			wantErr:    true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			input := []resources.ServicePrincipalPermission{tc.permission}
			sv, err := (&ResourceServicePrincipalPermissions{}).PrepareInputConfig(&input, "resources.service_principals.sp.permissions")
			if tc.wantErr {
				require.ErrorContains(t, err, "must specify exactly one principal")
				return
			}
			require.NoError(t, err)
			state := sv.Value.(*ServicePrincipalPermissionsState)
			require.Equal(t, []ServicePrincipalGrant{tc.want}, state.EmbeddedSlice)
			assert.Equal(t, "${resources.service_principals.sp.application_id}", sv.Refs["application_id"])
		})
	}
}

func TestServicePrincipalPermissionsReference(t *testing.T) {
	input := []resources.ServicePrincipalPermission{{
		Level:                resources.ServicePrincipalPermissionCanUse,
		ServicePrincipalName: "${resources.service_principals.other.application_id}",
	}}
	sv, err := (&ResourceServicePrincipalPermissions{}).PrepareInputConfig(&input, "resources.service_principals.sp.permissions")
	require.NoError(t, err)
	require.Equal(t, "servicePrincipals/${resources.service_principals.other.application_id}", sv.Refs["[0].principal"])
	require.NoError(t, sv.ResolveRef("${resources.service_principals.other.application_id}", "app-id"))
	require.Equal(t, "servicePrincipals/app-id", sv.Value.(*ServicePrincipalPermissionsState).EmbeddedSlice[0].Principal)
}

func TestServicePrincipalPermissionsNormalizeResolvedState(t *testing.T) {
	state := &ServicePrincipalPermissionsState{EmbeddedSlice: []ServicePrincipalGrant{
		{Principal: "servicePrincipals/a", CanUse: true},
		{Principal: "groups/team", CanUse: true},
		{Principal: "servicePrincipals/a", CanUse: true, CanManage: true},
		{Principal: "servicePrincipals/b", CanUse: true, CanManage: true},
		{Principal: "servicePrincipals/b", CanUse: true},
		{Principal: "servicePrincipals/${resources.service_principals.pending.application_id}", CanUse: true},
		{Principal: "servicePrincipals/${resources.service_principals.pending.application_id}", CanUse: true, CanManage: true},
	}}
	normalized := (&ResourceServicePrincipalPermissions{}).NormalizeResolvedState(state, nil)
	require.Len(t, state.EmbeddedSlice, 7)
	assert.Equal(t, []ServicePrincipalGrant{
		{Principal: "servicePrincipals/a", CanUse: true, CanManage: true},
		{Principal: "groups/team", CanUse: true},
		{Principal: "servicePrincipals/b", CanUse: true, CanManage: true},
		{Principal: "servicePrincipals/${resources.service_principals.pending.application_id}", CanUse: true},
		{Principal: "servicePrincipals/${resources.service_principals.pending.application_id}", CanUse: true, CanManage: true},
	}, normalized.EmbeddedSlice)
}

func TestServicePrincipalPermissionsManagerOnlyDrift(t *testing.T) {
	remote := servicePrincipalPermissionsFromRules("app", []iam.GrantRule{{Role: servicePrincipalManagerRole, Principals: []string{"users/user@example.test"}}})
	desired := &ServicePrincipalPermissionsState{ApplicationID: "app", EmbeddedSlice: []ServicePrincipalGrant{{Principal: "users/user@example.test", CanUse: true, CanManage: true}}}
	changes, err := structdiff.GetStructDiff(remote, desired, (&ResourceServicePrincipalPermissions{}).KeyedSlices())
	require.NoError(t, err)
	require.Len(t, changes, 1)
	assert.Equal(t, "[principal='users/user@example.test'].can_use", changes[0].Path.String())
}

func TestServicePrincipalPermissionsPreserveUnknownRoles(t *testing.T) {
	unknown := iam.GrantRule{Role: "roles/other", Principals: []string{"groups/z", "groups/a"}}
	rules := servicePrincipalRules([]ServicePrincipalGrant{{Principal: "users/user@example.test", CanUse: true}}, []iam.GrantRule{unknown})
	require.Equal(t, []iam.GrantRule{{Role: servicePrincipalUserRole, Principals: []string{"users/user@example.test"}}, unknown}, rules)
}

func TestServicePrincipalPermissionsConflict(t *testing.T) {
	const name = "accounts/account/servicePrincipals/app/ruleSets/default"
	tests := []struct {
		name           string
		alreadyApplied bool
		unknownChanged bool
	}{
		{
			name: "different rules",
		},
		{
			name:           "already applied",
			alreadyApplied: true,
		},
		{
			name:           "unknown role changed",
			alreadyApplied: true,
			unknownChanged: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := mocks.NewMockWorkspaceClient(t)
			api := m.GetMockAccountAccessControlProxyAPI()
			initial := &iam.RuleSetResponse{Name: name, Etag: "old", GrantRules: []iam.GrantRule{{Role: "roles/other", Principals: []string{"groups/team"}}}}
			desired := []ServicePrincipalGrant{{Principal: "users/user@example.test", CanUse: true}}
			wantRules := servicePrincipalRules(desired, initial.GrantRules)
			latest := &iam.RuleSetResponse{Name: name, Etag: "new", GrantRules: initial.GrantRules}
			if tc.alreadyApplied {
				latest.GrantRules = append([]iam.GrantRule{}, wantRules...)
			}
			if tc.unknownChanged {
				latest.GrantRules[len(latest.GrantRules)-1] = iam.GrantRule{Role: "roles/other", Principals: []string{"groups/another"}}
			}
			api.EXPECT().GetRuleSet(mock.Anything, iam.GetRuleSetRequest{Name: name}).Return(initial, nil).Once()
			api.EXPECT().UpdateRuleSet(mock.Anything, iam.UpdateRuleSetRequest{Name: name, RuleSet: iam.RuleSetUpdateRequest{Name: name, Etag: "old", GrantRules: wantRules}}).
				Return(nil, &apierr.APIError{StatusCode: http.StatusConflict, Message: "conflict"}).Once()
			api.EXPECT().GetRuleSet(mock.Anything, iam.GetRuleSetRequest{Name: name}).Return(latest, nil).Once()
			err := (&ResourceServicePrincipalPermissions{client: m.WorkspaceClient}).setRules(t.Context(), name, &ServicePrincipalPermissionsState{EmbeddedSlice: desired})
			if tc.alreadyApplied {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, "conflict")
			}
		})
	}
}

func TestServicePrincipalPermissionsDeletedPrincipal(t *testing.T) {
	const name = "accounts/account/servicePrincipals/app/ruleSets/default"
	tests := []struct {
		name       string
		status     int
		present    bool
		wantAbsent bool
	}{
		{
			name:       "400 and absent",
			status:     http.StatusBadRequest,
			wantAbsent: true,
		},
		{
			name:    "403 and present",
			status:  http.StatusForbidden,
			present: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := mocks.NewMockWorkspaceClient(t)
			initial := &apierr.APIError{StatusCode: tc.status, Message: "rule set unavailable"}
			m.GetMockAccountAccessControlProxyAPI().EXPECT().GetRuleSet(mock.Anything, iam.GetRuleSetRequest{Name: name}).Return(nil, initial).Once()
			var found listing.SliceIterator[iam.ServicePrincipal]
			if tc.present {
				found = append(found, iam.ServicePrincipal{ApplicationId: "app"})
			}
			m.GetMockServicePrincipalsV2API().EXPECT().List(mock.Anything, iam.ListServicePrincipalsRequest{Filter: `applicationId eq "app"`, Count: 1}).Return(&found).Once()
			_, err := (&ResourceServicePrincipalPermissions{client: m.WorkspaceClient}).DoRead(t.Context(), name)
			if tc.wantAbsent {
				require.ErrorIs(t, err, apierr.ErrNotFound)
			} else {
				require.Same(t, initial, err)
			}
		})
	}
}

func TestServicePrincipalPermissionsAccountID(t *testing.T) {
	m := mocks.NewMockWorkspaceClient(t)
	m.WorkspaceClient.Config = &config.Config{}
	r := &ResourceServicePrincipalPermissions{client: m.WorkspaceClient}
	state := &ServicePrincipalPermissionsState{ApplicationID: "app"}
	_, _, err := r.DoCreate(t.Context(), state)
	require.ErrorContains(t, err, "workspace.account_id or DATABRICKS_ACCOUNT_ID")
	_, _, err = r.DoUpdateWithID(t.Context(), "old", state, nil)
	require.ErrorContains(t, err, "workspace.account_id or DATABRICKS_ACCOUNT_ID")

	const storedID = "accounts/account/servicePrincipals/app/ruleSets/default"
	api := m.GetMockAccountAccessControlProxyAPI()
	api.EXPECT().GetRuleSet(mock.Anything, iam.GetRuleSetRequest{Name: storedID}).
		Return(&iam.RuleSetResponse{Name: storedID, Etag: "etag"}, nil).Twice()
	api.EXPECT().UpdateRuleSet(mock.Anything, iam.UpdateRuleSetRequest{
		Name:    storedID,
		RuleSet: iam.RuleSetUpdateRequest{Name: storedID, Etag: "etag"},
	}).Return(&iam.RuleSetResponse{}, nil).Once()
	_, err = r.DoRead(t.Context(), storedID)
	require.NoError(t, err)
	_, err = r.DoUpdate(t.Context(), storedID, state, nil)
	require.NoError(t, err)
}
