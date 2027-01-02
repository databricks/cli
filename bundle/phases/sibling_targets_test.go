package phases

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/libs/dms"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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
			name:      "explicit state path with a variable in the root path",
			loc:       targetLocation{name: "prod", bundleName: "app", rootPath: "/Workspace/Shared/${var.team}/${bundle.target}", statePath: "/Workspace/Shared/state/${bundle.target}"},
			user:      user,
			want:      "/Workspace/Shared/state/prod",
			wantFound: true,
		},
		{
			name:      "explicit state path without a user",
			loc:       targetLocation{name: "prod", bundleName: "app", statePath: "/Workspace/Shared/state/${bundle.target}"},
			want:      "/Workspace/Shared/state/prod",
			wantFound: true,
		},
		{
			name: "state path relative to a root path with a variable",
			loc:  targetLocation{name: "prod", bundleName: "app", rootPath: "/Workspace/Shared/${var.team}", statePath: "${workspace.root_path}/state"},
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

func TestSameWorkspaceSiblings(t *testing.T) {
	loaded := &config.LoadedTargets{
		Workspace: config.Workspace{Host: "https://Own.test", AzureResourceID: "/subscriptions/s/workspaces/own"},
		Targets: map[string]*config.Target{
			"prod":       {},
			"same_host":  {Workspace: &config.Workspace{Host: "own.test:443"}},
			"same_azure": {Workspace: &config.Workspace{AzureResourceID: "/SUBSCRIPTIONS/s/workspaces/own"}},
			"port":       {Workspace: &config.Workspace{Host: "https://own.test:8443"}},
			"azure":      {Workspace: &config.Workspace{AzureResourceID: "/subscriptions/s/workspaces/other"}},
		},
	}

	var names []string
	for _, loc := range sameWorkspaceSiblings(loaded, "prod") {
		names = append(names, loc.name)
	}
	assert.Equal(t, []string{"same_azure", "same_host"}, names)
}

func TestSiblingTargetsToStoreLeavesUnreadListAlone(t *testing.T) {
	stored := []dms.SiblingTarget{{TargetName: "dev", DeploymentID: "1"}}
	lookups := []dms.SiblingLookup{{Target: dms.SiblingTarget{TargetName: "staging", DeploymentID: "2"}}}

	_, write := siblingTargetsToStore(stored, false, lookups)
	assert.False(t, write)
}

// TestLookUpSiblingTargetIsUnknownWhenTheLookupFails checks that a denied lookup keeps the stored
// entry rather than dropping the target as not deployed.
func TestLookUpSiblingTargetIsUnknownWhenTheLookupFails(t *testing.T) {
	server := testserver.New(t)
	server.Handle(http.MethodGet, "/api/2.0/workspace/get-status", func(testserver.Request) any {
		return testserver.Response{StatusCode: http.StatusForbidden, Body: map[string]string{"error_code": "PERMISSION_DENIED"}}
	})
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token"})
	require.NoError(t, err)

	got := lookUpSiblingTarget(t.Context(), w, targetLocation{name: "dev", statePath: "/Workspace/Shared/dev/state"}, nil)
	assert.Equal(t, &dms.SiblingLookup{Target: dms.SiblingTarget{TargetName: "dev"}, Unknown: true}, got)
}
