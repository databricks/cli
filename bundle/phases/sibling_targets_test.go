package phases

import (
	"fmt"
	"testing"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/libs/dms"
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
			name:      "root path with references",
			loc:       targetLocation{name: "prod", bundleName: "app", rootPath: "/Workspace/Shared/${workspace.current_user.short_name}/${bundle.name}/${bundle.environment}"},
			user:      user,
			want:      "/Workspace/Shared/jane/app/prod/state",
			wantFound: true,
		},
		{
			name:      "absolute root path",
			loc:       targetLocation{name: "prod", bundleName: "app", rootPath: "/Shared/${bundle.name}/${bundle.target}"},
			user:      user,
			want:      "/Workspace/Shared/app/prod/state",
			wantFound: true,
		},
		{
			name:      "absolute state path",
			loc:       targetLocation{name: "prod", bundleName: "app", statePath: "/Shared/${bundle.name}-state/${bundle.target}"},
			user:      user,
			want:      "/Workspace/Shared/app-state/prod",
			wantFound: true,
		},
		{
			name:      "root path under home",
			loc:       targetLocation{name: "prod", bundleName: "app", rootPath: "~/bundles/${bundle.target}"},
			user:      user,
			want:      "/Workspace/Users/jane@example.com/bundles/prod/state",
			wantFound: true,
		},
		{
			name:      "state path relative to the root path",
			loc:       targetLocation{name: "prod", bundleName: "app", statePath: "${workspace.root_path}/custom-state"},
			user:      user,
			want:      "/Workspace/Users/jane@example.com/.bundle/app/prod/custom-state",
			wantFound: true,
		},
		{
			name:      "state path with the user name",
			loc:       targetLocation{name: "prod", bundleName: "app", statePath: "/Workspace/Users/${workspace.current_user.userName}/state"},
			user:      user,
			want:      "/Workspace/Users/jane@example.com/state",
			wantFound: true,
		},
		{
			name: "variable",
			loc:  targetLocation{name: "prod", bundleName: "app", statePath: "/Workspace/Shared/${var.folder}/state"},
			user: user,
		},
		{
			name: "variable in the root path",
			loc:  targetLocation{name: "prod", bundleName: "app", rootPath: "/Workspace/Shared/${var.folder}"},
			user: user,
		},
		{
			name: "unknown user field",
			loc:  targetLocation{name: "prod", bundleName: "app", statePath: "/Workspace/Shared/${workspace.current_user.nope}"},
			user: user,
		},
		{
			name: "home without a user",
			loc:  targetLocation{name: "prod", bundleName: "app"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, found := siblingStatePath(tt.loc, tt.user)
			assert.Equal(t, tt.wantFound, found)
			if tt.wantFound {
				assert.Equal(t, tt.want, got)
			}
		})
	}
}

func TestSameWorkspaceSiblingsCapsAfterFilter(t *testing.T) {
	loaded := &config.LoadedTargets{
		Workspace: config.Workspace{Host: "https://own.test"},
		Targets:   map[string]*config.Target{"prod": {}},
	}
	// The first names by sort order are in another workspace or profile, and must not take slots.
	for i := range dms.MaxSiblingTargets {
		loaded.Targets[fmt.Sprintf("a%02d", i)] = &config.Target{Workspace: &config.Workspace{Host: "https://other.test"}}
	}
	loaded.Targets["b_profile"] = &config.Target{Workspace: &config.Workspace{Profile: "other"}}
	for i := range dms.MaxSiblingTargets + 1 {
		loaded.Targets[fmt.Sprintf("c%02d", i)] = &config.Target{}
	}

	var names []string
	for _, loc := range sameWorkspaceSiblings(loaded, "prod") {
		names = append(names, loc.name)
	}
	var want []string
	for i := range dms.MaxSiblingTargets {
		want = append(want, fmt.Sprintf("c%02d", i))
	}
	assert.Equal(t, want, names)
}
