package phases

import (
	"testing"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/stretchr/testify/assert"
)

func TestSiblingStatePath(t *testing.T) {
	user := &config.User{ShortName: "jane", User: &iam.User{UserName: "jane@example.com"}}
	tests := []struct {
		name      string
		loc       targetLocation
		user      *config.User
		want      string
		wantFound bool
	}{
		{
			name:      "defaults",
			loc:       targetLocation{bundleName: "app"},
			user:      user,
			want:      "/Workspace/Users/jane@example.com/.bundle/app/prod/state",
			wantFound: true,
		},
		{
			name:      "root path with references",
			loc:       targetLocation{bundleName: "app", rootPath: "/Workspace/Shared/${workspace.current_user.short_name}/${bundle.name}/${bundle.environment}"},
			user:      user,
			want:      "/Workspace/Shared/jane/app/prod/state",
			wantFound: true,
		},
		{
			name:      "root path under home",
			loc:       targetLocation{bundleName: "app", rootPath: "~/bundles/${bundle.target}"},
			user:      user,
			want:      "/Workspace/Users/jane@example.com/bundles/prod/state",
			wantFound: true,
		},
		{
			name:      "state path relative to the root path",
			loc:       targetLocation{bundleName: "app", statePath: "${workspace.root_path}/custom-state"},
			user:      user,
			want:      "/Workspace/Users/jane@example.com/.bundle/app/prod/custom-state",
			wantFound: true,
		},
		{
			name:      "state path with the user name",
			loc:       targetLocation{bundleName: "app", statePath: "/Workspace/Users/${workspace.current_user.userName}/state"},
			user:      user,
			want:      "/Workspace/Users/jane@example.com/state",
			wantFound: true,
		},
		{
			name: "variable",
			loc:  targetLocation{bundleName: "app", statePath: "/Workspace/Shared/${var.folder}/state"},
			user: user,
		},
		{
			name: "variable in the root path",
			loc:  targetLocation{bundleName: "app", rootPath: "/Workspace/Shared/${var.folder}"},
			user: user,
		},
		{
			name: "unknown user field",
			loc:  targetLocation{bundleName: "app", statePath: "/Workspace/Shared/${workspace.current_user.nope}"},
			user: user,
		},
		{
			name: "home without a user",
			loc:  targetLocation{bundleName: "app"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, found := siblingStatePath(tt.loc, "prod", tt.user)
			assert.Equal(t, tt.wantFound, found)
			if tt.wantFound {
				assert.Equal(t, tt.want, got)
			}
		})
	}
}
