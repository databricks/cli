package resourcemutator

import (
	"slices"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCollapsePermissions(t *testing.T) {
	tests := []struct {
		name        string
		input       []resources.SecretScopePermission
		expected    []resources.SecretScopePermission
		expectError bool
	}{
		{
			name: "no duplicates",
			input: []resources.SecretScopePermission{
				{UserName: "user1", Level: resources.SecretScopePermissionLevelManage},
				{UserName: "user2", Level: resources.SecretScopePermissionLevelWrite},
			},
			expected: []resources.SecretScopePermission{
				{UserName: "user1", Level: resources.SecretScopePermissionLevelManage},
				{UserName: "user2", Level: resources.SecretScopePermissionLevelWrite},
			},
			expectError: false,
		},
		{
			name: "duplicate user - keep highest (MANAGE over WRITE)",
			input: []resources.SecretScopePermission{
				{UserName: "user1", Level: resources.SecretScopePermissionLevelWrite},
				{UserName: "user1", Level: resources.SecretScopePermissionLevelManage},
			},
			expected: []resources.SecretScopePermission{
				{UserName: "user1", Level: resources.SecretScopePermissionLevelManage},
			},
			expectError: false,
		},
		{
			name: "duplicate user - keep highest (MANAGE over READ)",
			input: []resources.SecretScopePermission{
				{UserName: "user1", Level: resources.SecretScopePermissionLevelRead},
				{UserName: "user1", Level: resources.SecretScopePermissionLevelManage},
			},
			expected: []resources.SecretScopePermission{
				{UserName: "user1", Level: resources.SecretScopePermissionLevelManage},
			},
			expectError: false,
		},
		{
			name: "duplicate user - keep highest (WRITE over READ)",
			input: []resources.SecretScopePermission{
				{UserName: "user1", Level: resources.SecretScopePermissionLevelRead},
				{UserName: "user1", Level: resources.SecretScopePermissionLevelWrite},
			},
			expected: []resources.SecretScopePermission{
				{UserName: "user1", Level: resources.SecretScopePermissionLevelWrite},
			},
			expectError: false,
		},
		{
			name: "duplicate group - keep highest",
			input: []resources.SecretScopePermission{
				{GroupName: "group1", Level: resources.SecretScopePermissionLevelRead},
				{GroupName: "group1", Level: resources.SecretScopePermissionLevelManage},
			},
			expected: []resources.SecretScopePermission{
				{GroupName: "group1", Level: resources.SecretScopePermissionLevelManage},
			},
			expectError: false,
		},
		{
			name: "duplicate service principal - keep highest",
			input: []resources.SecretScopePermission{
				{ServicePrincipalName: "sp1", Level: resources.SecretScopePermissionLevelWrite},
				{ServicePrincipalName: "sp1", Level: resources.SecretScopePermissionLevelManage},
			},
			expected: []resources.SecretScopePermission{
				{ServicePrincipalName: "sp1", Level: resources.SecretScopePermissionLevelManage},
			},
			expectError: false,
		},
		{
			name: "multiple duplicates across different principal types",
			input: []resources.SecretScopePermission{
				{UserName: "user1", Level: resources.SecretScopePermissionLevelRead},
				{UserName: "user1", Level: resources.SecretScopePermissionLevelManage},
				{GroupName: "group1", Level: resources.SecretScopePermissionLevelWrite},
				{GroupName: "group1", Level: resources.SecretScopePermissionLevelRead},
				{ServicePrincipalName: "sp1", Level: resources.SecretScopePermissionLevelRead},
				{ServicePrincipalName: "sp1", Level: resources.SecretScopePermissionLevelWrite},
			},
			expected: []resources.SecretScopePermission{
				{UserName: "user1", Level: resources.SecretScopePermissionLevelManage},
				{GroupName: "group1", Level: resources.SecretScopePermissionLevelWrite},
				{ServicePrincipalName: "sp1", Level: resources.SecretScopePermissionLevelWrite},
			},
			expectError: false,
		},
		{
			name: "three duplicates - keep highest",
			input: []resources.SecretScopePermission{
				{UserName: "user1", Level: resources.SecretScopePermissionLevelRead},
				{UserName: "user1", Level: resources.SecretScopePermissionLevelWrite},
				{UserName: "user1", Level: resources.SecretScopePermissionLevelManage},
			},
			expected: []resources.SecretScopePermission{
				{UserName: "user1", Level: resources.SecretScopePermissionLevelManage},
			},
			expectError: false,
		},
		{
			name:        "empty permissions",
			input:       []resources.SecretScopePermission{},
			expected:    []resources.SecretScopePermission{},
			expectError: false,
		},
		{
			name: "unknown permission level",
			input: []resources.SecretScopePermission{
				{UserName: "user1", Level: "UNKNOWN"},
			},
			expected:    nil,
			expectError: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			scope := &resources.SecretScope{
				Permissions: tt.input,
			}

			input := slices.Clone(tt.input)
			kept, err := collapsePermissions(scope)

			if tt.expectError {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
				assert.ElementsMatch(t, tt.expected, scope.Permissions)
				// Each kept entry names the index it had, so its locations can follow it.
				require.Len(t, kept, len(scope.Permissions))
				for i, k := range kept {
					assert.Equal(t, input[k], scope.Permissions[i])
				}
			}
		})
	}
}

func TestAddManageForCurrentUser(t *testing.T) {
	tests := []struct {
		name             string
		currentUser      *iam.User
		existingPerms    []resources.SecretScopePermission
		expectedPerms    []resources.SecretScopePermission
		shouldAddNewPerm bool
	}{
		{
			name:          "add MANAGE for regular user when no permissions exist",
			currentUser:   &iam.User{UserName: "user@example.com"},
			existingPerms: []resources.SecretScopePermission{},
			expectedPerms: []resources.SecretScopePermission{
				{UserName: "user@example.com", Level: resources.SecretScopePermissionLevelManage},
			},
			shouldAddNewPerm: true,
		},
		{
			name:          "add MANAGE for service principal when no permissions exist",
			currentUser:   &iam.User{UserName: "12345678-1234-1234-1234-123456789012"},
			existingPerms: []resources.SecretScopePermission{},
			expectedPerms: []resources.SecretScopePermission{
				{ServicePrincipalName: "12345678-1234-1234-1234-123456789012", Level: resources.SecretScopePermissionLevelManage},
			},
			shouldAddNewPerm: true,
		},
		{
			name:        "do not add if user already has MANAGE",
			currentUser: &iam.User{UserName: "user@example.com"},
			existingPerms: []resources.SecretScopePermission{
				{UserName: "user@example.com", Level: resources.SecretScopePermissionLevelManage},
			},
			expectedPerms: []resources.SecretScopePermission{
				{UserName: "user@example.com", Level: resources.SecretScopePermissionLevelManage},
			},
			shouldAddNewPerm: false,
		},
		{
			name:        "add MANAGE if user has READ",
			currentUser: &iam.User{UserName: "user@example.com"},
			existingPerms: []resources.SecretScopePermission{
				{UserName: "user@example.com", Level: resources.SecretScopePermissionLevelRead},
			},
			expectedPerms: []resources.SecretScopePermission{
				{UserName: "user@example.com", Level: resources.SecretScopePermissionLevelRead},
				{UserName: "user@example.com", Level: resources.SecretScopePermissionLevelManage},
			},
			shouldAddNewPerm: true,
		},
		{
			name:        "add MANAGE if user has WRITE",
			currentUser: &iam.User{UserName: "user@example.com"},
			existingPerms: []resources.SecretScopePermission{
				{UserName: "user@example.com", Level: resources.SecretScopePermissionLevelWrite},
			},
			expectedPerms: []resources.SecretScopePermission{
				{UserName: "user@example.com", Level: resources.SecretScopePermissionLevelWrite},
				{UserName: "user@example.com", Level: resources.SecretScopePermissionLevelManage},
			},
			shouldAddNewPerm: true,
		},
		{
			name:        "do not add if service principal already has MANAGE",
			currentUser: &iam.User{UserName: "12345678-1234-1234-1234-123456789012"},
			existingPerms: []resources.SecretScopePermission{
				{ServicePrincipalName: "12345678-1234-1234-1234-123456789012", Level: resources.SecretScopePermissionLevelManage},
			},
			expectedPerms: []resources.SecretScopePermission{
				{ServicePrincipalName: "12345678-1234-1234-1234-123456789012", Level: resources.SecretScopePermissionLevelManage},
			},
			shouldAddNewPerm: false,
		},
		{
			name:        "add MANAGE when other users have permissions",
			currentUser: &iam.User{UserName: "user1@example.com"},
			existingPerms: []resources.SecretScopePermission{
				{UserName: "user2@example.com", Level: resources.SecretScopePermissionLevelRead},
				{GroupName: "group1", Level: resources.SecretScopePermissionLevelWrite},
			},
			expectedPerms: []resources.SecretScopePermission{
				{UserName: "user2@example.com", Level: resources.SecretScopePermissionLevelRead},
				{GroupName: "group1", Level: resources.SecretScopePermissionLevelWrite},
				{UserName: "user1@example.com", Level: resources.SecretScopePermissionLevelManage},
			},
			shouldAddNewPerm: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			scope := &resources.SecretScope{
				Permissions: tt.existingPerms,
			}

			initialCount := len(scope.Permissions)
			addManageForCurrentUser(scope, tt.currentUser)

			assert.ElementsMatch(t, tt.expectedPerms, scope.Permissions)

			if tt.shouldAddNewPerm {
				assert.Len(t, scope.Permissions, initialCount+1)
			} else {
				assert.Len(t, scope.Permissions, initialCount)
			}
		})
	}
}

func TestSecretScopeFixupsLeavesScopesWithoutPermissionsUnmanaged(t *testing.T) {
	b := &bundle.Bundle{Config: config.Root{
		Workspace: config.Workspace{CurrentUser: &config.User{User: &iam.User{UserName: "me@example.com"}}},
		Resources: config.Resources{SecretScopes: map[string]*resources.SecretScope{
			"absent": {Name: "absent"},
			"empty":  {Name: "empty", Permissions: []resources.SecretScopePermission{}},
		}},
	}}

	diags := bundle.Apply(t.Context(), b, SecretScopeFixups())
	require.NoError(t, diags.Error())

	// No permissions key means no permissions node, so deploy doesn't manage the scope's ACLs.
	for _, key := range []string{"absent", "empty"} {
		assert.Nil(t, b.Config.Resources.SecretScopes[key].Permissions, key)
	}
}
