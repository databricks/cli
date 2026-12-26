package rules_test

import (
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/config/rules"
	"github.com/databricks/cli/bundle/permissions"
	"github.com/databricks/cli/libs/diag"
	"github.com/stretchr/testify/require"
)

const sharedRootWarning = "the bundle root path /Workspace/Shared/foo/bar is writable by all workspace users"

func TestSharedRootPermissionsWithUsersCanManage(t *testing.T) {
	b := &bundle.Bundle{
		Config: config.Root{
			Workspace: config.Workspace{RootPath: "/Workspace/Shared/foo/bar"},
			Permissions: []resources.Permission{
				{Level: permissions.CAN_MANAGE, GroupName: "users"},
			},
		},
	}
	require.Empty(t, rules.Permissions(t.Context(), b))
}

func TestSharedRootPermissionsWithoutUsersCanManage(t *testing.T) {
	b := &bundle.Bundle{
		Config: config.Root{
			Workspace: config.Workspace{RootPath: "/Workspace/Shared/foo/bar"},
			Permissions: []resources.Permission{
				{Level: permissions.CAN_MANAGE, UserName: "foo@bar.test"},
			},
		},
	}
	diags := rules.Permissions(t.Context(), b)
	require.Len(t, diags, 1)
	require.Equal(t, sharedRootWarning, diags[0].Summary)
	require.Equal(t, diag.Warning, diags[0].Severity)
}

func TestSharedRootPermissionsOutsideSharedRoot(t *testing.T) {
	b := &bundle.Bundle{
		Config: config.Root{
			Workspace: config.Workspace{RootPath: "/Workspace/Users/foo@bar.test/foo"},
		},
	}
	require.Empty(t, rules.Permissions(t.Context(), b))
}
