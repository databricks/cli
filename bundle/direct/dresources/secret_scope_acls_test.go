package dresources

import (
	"testing"

	"github.com/databricks/databricks-sdk-go/service/workspace"
	"github.com/stretchr/testify/assert"
)

func TestSecretScopeAclsCollapsePermissions(t *testing.T) {
	tests := []struct {
		name    string
		input   []workspace.AclItem
		want    []workspace.AclItem
		changed bool
	}{
		{
			name: "no duplicates",
			input: []workspace.AclItem{
				{Principal: "alice", Permission: workspace.AclPermissionRead},
				{Principal: "bob", Permission: workspace.AclPermissionWrite},
			},
			want: []workspace.AclItem{
				{Principal: "alice", Permission: workspace.AclPermissionRead},
				{Principal: "bob", Permission: workspace.AclPermissionWrite},
			},
		},
		{
			name: "highest first",
			input: []workspace.AclItem{
				{Principal: "alice", Permission: workspace.AclPermissionManage},
				{Principal: "alice", Permission: workspace.AclPermissionRead},
				{Principal: "alice", Permission: workspace.AclPermissionWrite},
			},
			want: []workspace.AclItem{
				{Principal: "alice", Permission: workspace.AclPermissionManage},
			},
			changed: true,
		},
		{
			name: "highest last with interleaved principals",
			input: []workspace.AclItem{
				{Principal: "alice", Permission: workspace.AclPermissionRead},
				{Principal: "bob", Permission: workspace.AclPermissionWrite},
				{Principal: "alice", Permission: workspace.AclPermissionWrite},
				{Principal: "bob", Permission: workspace.AclPermissionRead},
				{Principal: "alice", Permission: workspace.AclPermissionManage},
			},
			want: []workspace.AclItem{
				{Principal: "alice", Permission: workspace.AclPermissionManage},
				{Principal: "bob", Permission: workspace.AclPermissionWrite},
			},
			changed: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			state := &SecretScopeAclsState{Acls: tt.input}
			assert.Equal(t, tt.changed, state.CollapsePermissions())
			assert.Equal(t, tt.want, state.Acls)
		})
	}
}
