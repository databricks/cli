package dresources

import (
	"encoding/json"
	"fmt"
	"reflect"
	"sync/atomic"
	"testing"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/libs/structs/structdiff"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structvar"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestServicePrincipalEntitlementsOrderInsensitive(t *testing.T) {
	keys := (&ResourceServicePrincipal{}).KeyedSlices()

	config := &resources.ServicePrincipalConfig{
		DisplayName: "sp",
		Entitlements: []resources.ServicePrincipalEntitlement{
			{Value: "workspace-access"},
			{Value: "allow-cluster-create"},
		},
	}
	remote := &resources.ServicePrincipalConfig{
		DisplayName: "sp",
		Entitlements: []resources.ServicePrincipalEntitlement{
			{Value: "allow-cluster-create"},
			{Value: "workspace-access"},
		},
	}
	changes, err := structdiff.GetStructDiff(config, remote, keys)
	require.NoError(t, err)
	assert.Empty(t, changes)
}

func TestServicePrincipalOverrideChangeDesc(t *testing.T) {
	inactive := false
	granted := resources.ServicePrincipalEntitlement{Value: "allow-cluster-create"}
	listed := []resources.ServicePrincipalEntitlement{{Value: "workspace-access"}}

	tests := []struct {
		name   string
		path   string
		change ChangeDesc
		action deployplan.ActionType
		reason string
	}{
		{
			name:   "removed application_id keeps the principal",
			path:   "application_id",
			change: ChangeDesc{Action: deployplan.Recreate, Old: "app-id", New: "", Remote: "app-id"},
			action: deployplan.Skip,
			reason: deployplan.ReasonUnmanaged,
		},
		{
			name:   "changed application_id recreates",
			path:   "application_id",
			change: ChangeDesc{Action: deployplan.Recreate, Old: "app-id", New: "other-id", Remote: "app-id"},
			action: deployplan.Recreate,
		},
		{
			name:   "removed active is unmanaged",
			path:   "active",
			change: ChangeDesc{Action: deployplan.Update, Old: &inactive, New: nil, Remote: &inactive},
			action: deployplan.Skip,
			reason: deployplan.ReasonUnmanaged,
		},
		{
			name:   "active set to false stays managed",
			path:   "active",
			change: ChangeDesc{Action: deployplan.Update, Old: nil, New: &inactive, Remote: nil},
			action: deployplan.Update,
		},
		{
			name:   "no entitlements in the config is unmanaged",
			path:   "entitlements",
			change: ChangeDesc{Action: deployplan.Update, Old: listed, New: nil, Remote: listed},
			action: deployplan.Skip,
			reason: deployplan.ReasonUnmanaged,
		},
		{
			name:   "empty entitlements stay managed",
			path:   "entitlements",
			change: ChangeDesc{Action: deployplan.Update, Old: listed, New: []resources.ServicePrincipalEntitlement{}, Remote: listed},
			action: deployplan.Update,
		},
		{
			name:   "listed entitlements stay managed",
			path:   "entitlements",
			change: ChangeDesc{Action: deployplan.Update, Old: nil, New: listed, Remote: nil},
			action: deployplan.Update,
		},
		{
			// A per-entitlement entry only exists when the config lists entitlements, so one that
			// only the workspace has is a removal to apply, not an unmanaged field.
			name:   "entitlement granted outside the bundle is removed",
			path:   "entitlements[value='allow-cluster-create']",
			change: ChangeDesc{Action: deployplan.Update, Old: nil, New: nil, Remote: granted},
			action: deployplan.Update,
		},
		{
			name:   "display_name is always managed",
			path:   "display_name",
			change: ChangeDesc{Action: deployplan.Update, Old: "a", New: "", Remote: "a"},
			action: deployplan.Update,
		},
	}

	r := &ResourceServicePrincipal{}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			change := tt.change
			require.NoError(t, r.OverrideChangeDesc(t.Context(), structpath.MustParsePath(tt.path), &change, nil))
			assert.Equal(t, tt.action, change.Action)
			assert.Equal(t, tt.reason, change.Reason)
		})
	}
}

func TestServicePrincipalUpdateOperations(t *testing.T) {
	active := false
	entitlements := []resources.ServicePrincipalEntitlement{{Value: "workspace-access"}}
	tests := []struct {
		name   string
		config *resources.ServicePrincipalConfig
		want   []iam.Patch
	}{
		{
			name: "no active, no entitlements",
			config: &resources.ServicePrincipalConfig{
				DisplayName: "sp",
			},
			want: []iam.Patch{
				{Op: iam.PatchOpReplace, Path: "displayName", Value: "sp"},
			},
		},
		{
			name: "active set, no entitlements",
			config: &resources.ServicePrincipalConfig{
				DisplayName: "sp",
				Active:      &active,
			},
			want: []iam.Patch{
				{Op: iam.PatchOpReplace, Path: "displayName", Value: "sp"},
				{Op: iam.PatchOpReplace, Path: "active", Value: false},
			},
		},
		{
			name: "no active, entitlements set",
			config: &resources.ServicePrincipalConfig{
				DisplayName:  "sp",
				Entitlements: entitlements,
			},
			want: []iam.Patch{
				{Op: iam.PatchOpReplace, Path: "displayName", Value: "sp"},
				{Op: iam.PatchOpReplace, Path: "entitlements", Value: []iam.ComplexValue{{Value: "workspace-access"}}},
			},
		},
		{
			name: "empty entitlements are sent",
			config: &resources.ServicePrincipalConfig{
				DisplayName: "sp", Entitlements: []resources.ServicePrincipalEntitlement{},
			},
			want: []iam.Patch{
				{Op: iam.PatchOpReplace, Path: "displayName", Value: "sp"},
				{Op: iam.PatchOpReplace, Path: "entitlements", Value: []iam.ComplexValue{}},
			},
		},
		{
			name: "active and entitlements set",
			config: &resources.ServicePrincipalConfig{
				DisplayName:  "sp",
				Active:       &active,
				Entitlements: entitlements,
			},
			want: []iam.Patch{
				{Op: iam.PatchOpReplace, Path: "displayName", Value: "sp"},
				{Op: iam.PatchOpReplace, Path: "entitlements", Value: []iam.ComplexValue{{Value: "workspace-access"}}},
				{Op: iam.PatchOpReplace, Path: "active", Value: false},
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, servicePrincipalUpdateOperations(tc.config))
		})
	}
}

func TestServicePrincipalUpdateChecksDisplayName(t *testing.T) {
	for _, applied := range []bool{false, true} {
		t.Run(fmt.Sprintf("applied=%t", applied), func(t *testing.T) {
			server := testserver.New(t)
			server.Handle("PATCH", "/api/2.0/preview/scim/v2/ServicePrincipals/{id}", func(req testserver.Request) any {
				return testserver.Response{}
			})
			server.Handle("GET", "/api/2.0/preview/scim/v2/ServicePrincipals/{id}", func(req testserver.Request) any {
				name := "old"
				if applied {
					name = "new"
				}
				return iam.ServicePrincipal{DisplayName: name}
			})
			testserver.AddDefaultHandlers(server)
			client, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "testtoken"})
			require.NoError(t, err)
			entry := &PlanEntry{
				Changes:     deployplan.Changes{"display_name": {Action: deployplan.Update}},
				RemoteState: &resources.ServicePrincipalConfig{DisplayName: "old"},
			}
			remote, err := (&ResourceServicePrincipal{client: client}).DoUpdate(t.Context(), "123", &resources.ServicePrincipalConfig{DisplayName: "new"}, entry)
			if applied {
				require.NoError(t, err)
				require.Equal(t, "new", remote.DisplayName)
			} else {
				require.EqualError(t, err, `the workspace did not apply the requested display name "new": identity-federated workspaces manage service principal display names at the account level; set display_name back to "old" or rename the principal at the account level`)
				require.Nil(t, remote)
			}
		})
	}
}

func TestServicePrincipalUpdateWithoutDisplayNameChange(t *testing.T) {
	active, inactive := true, false
	oldEntitlements := []resources.ServicePrincipalEntitlement{{Value: "workspace-access"}}
	tests := []struct {
		name    string
		config  *resources.ServicePrincipalConfig
		changes deployplan.Changes
		want    *resources.ServicePrincipalConfig
	}{
		{
			name: "active only preserves entitlements",
			config: &resources.ServicePrincipalConfig{
				DisplayName: "sp",
				Active:      &inactive,
			},
			changes: deployplan.Changes{
				"active":       {Action: deployplan.Update},
				"display_name": {Action: deployplan.Skip},
			},
			want: &resources.ServicePrincipalConfig{
				DisplayName:   "sp",
				ApplicationId: "app-id",
				Active:        &inactive,
				Entitlements:  oldEntitlements,
			},
		},
		{
			name: "empty entitlements preserve active",
			config: &resources.ServicePrincipalConfig{
				DisplayName:  "sp",
				Entitlements: []resources.ServicePrincipalEntitlement{},
			},
			changes: deployplan.Changes{"entitlements": {Action: deployplan.Update}},
			want: &resources.ServicePrincipalConfig{
				DisplayName:   "sp",
				ApplicationId: "app-id",
				Active:        &active,
				Entitlements:  []resources.ServicePrincipalEntitlement{},
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := testserver.New(t)
			server.Handle("PATCH", "/api/2.0/preview/scim/v2/ServicePrincipals/{id}", func(req testserver.Request) any {
				return testserver.Response{}
			})
			server.Handle("GET", "/api/2.0/preview/scim/v2/ServicePrincipals/{id}", func(req testserver.Request) any {
				return testserver.Response{StatusCode: 400}
			})
			testserver.AddDefaultHandlers(server)
			client, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "testtoken"})
			require.NoError(t, err)
			prior := &resources.ServicePrincipalConfig{
				DisplayName:   "sp",
				ApplicationId: "app-id",
				Active:        &active,
				Entitlements:  oldEntitlements,
			}
			entry := &PlanEntry{Changes: tc.changes, RemoteState: prior}
			remote, err := (&ResourceServicePrincipal{client: client}).DoUpdate(t.Context(), "123", tc.config, entry)
			require.NoError(t, err)
			assert.Equal(t, tc.want, remote)
			assert.Equal(t, "app-id", tc.config.ApplicationId)
			assert.Equal(t, oldEntitlements, prior.Entitlements)
			assert.True(t, *prior.Active)
		})
	}
}

func TestServicePrincipalUpdateWithoutPlannedRemoteState(t *testing.T) {
	tests := []struct {
		name  string
		prior any
	}{
		{
			name: "missing remote state",
		},
		{
			name:  "typed nil remote state",
			prior: (*resources.ServicePrincipalConfig)(nil),
		},
		{
			name:  "unexpected remote state type",
			prior: &resources.Permission{},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var reads atomic.Int32
			server := testserver.New(t)
			server.Handle("PATCH", "/api/2.0/preview/scim/v2/ServicePrincipals/{id}", func(req testserver.Request) any {
				return testserver.Response{}
			})
			server.Handle("GET", "/api/2.0/preview/scim/v2/ServicePrincipals/{id}", func(req testserver.Request) any {
				reads.Add(1)
				return iam.ServicePrincipal{DisplayName: "sp", ApplicationId: "app-id"}
			})
			testserver.AddDefaultHandlers(server)
			client, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "testtoken"})
			require.NoError(t, err)
			inactive := false
			config := &resources.ServicePrincipalConfig{DisplayName: "sp", Active: &inactive}
			entry := &PlanEntry{Changes: deployplan.Changes{"active": {Action: deployplan.Update}}, RemoteState: tc.prior}
			remote, err := (&ResourceServicePrincipal{client: client}).DoUpdate(t.Context(), "123", config, entry)
			require.NoError(t, err)
			assert.Equal(t, int32(1), reads.Load())
			assert.Equal(t, "app-id", remote.ApplicationId)
			assert.Equal(t, "app-id", config.ApplicationId)
		})
	}
}

func TestServicePrincipalEmptyEntitlements(t *testing.T) {
	_, client := setupTestServerClient(t)
	r := (&ResourceServicePrincipal{}).New(client)
	ctx := t.Context()

	without := &resources.ServicePrincipalConfig{DisplayName: "default"}
	id, _, err := r.DoCreate(ctx, without)
	require.NoError(t, err)
	remote, err := r.DoRead(ctx, id)
	require.NoError(t, err)
	require.Equal(t, []resources.ServicePrincipalEntitlement{{Value: "workspace-access"}}, remote.Entitlements)
	withoutRemote := remote

	empty := &resources.ServicePrincipalConfig{DisplayName: "empty", Entitlements: []resources.ServicePrincipalEntitlement{}}
	emptyID, _, err := r.DoCreate(ctx, empty)
	require.NoError(t, err)
	remote, err = r.DoRead(ctx, emptyID)
	require.NoError(t, err)
	require.Empty(t, remote.Entitlements)

	without.Entitlements = []resources.ServicePrincipalEntitlement{}
	entry := &PlanEntry{
		Changes:     deployplan.Changes{"entitlements": {Action: deployplan.Update}},
		RemoteState: withoutRemote,
	}
	_, err = r.DoUpdate(ctx, id, without, entry)
	require.NoError(t, err)
	remote, err = r.DoRead(ctx, id)
	require.NoError(t, err)
	require.Empty(t, remote.Entitlements)
}

func TestServicePrincipalEntitlementsSerialization(t *testing.T) {
	for _, entitlements := range [][]resources.ServicePrincipalEntitlement{nil, {}} {
		input := &resources.ServicePrincipalConfig{DisplayName: "sp", Entitlements: entitlements}
		data, err := json.Marshal(input)
		require.NoError(t, err)
		var state resources.ServicePrincipalConfig
		require.NoError(t, json.Unmarshal(data, &state))
		require.Equal(t, entitlements, state.Entitlements)

		plan, err := structvar.NewStructVar(input, nil).ToJSON()
		require.NoError(t, err)
		decoded, err := plan.ToStructVar(reflect.TypeFor[*resources.ServicePrincipalConfig]())
		require.NoError(t, err)
		require.Equal(t, entitlements, decoded.Value.(*resources.ServicePrincipalConfig).Entitlements)
	}
}
