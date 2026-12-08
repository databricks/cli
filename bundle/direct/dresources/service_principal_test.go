package dresources

import (
	"testing"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/libs/structs/structdiff"
	"github.com/databricks/cli/libs/structs/structpath"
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

func TestServicePrincipalPrepareStateDropsEmptyEntitlements(t *testing.T) {
	var input resources.ServicePrincipal
	input.DisplayName = "sp"
	input.Entitlements = []resources.ServicePrincipalEntitlement{}

	state := (&ResourceServicePrincipal{}).PrepareState(&input)
	assert.Nil(t, state.Entitlements)
	assert.NotNil(t, input.Entitlements, "the config itself is left as written")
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
