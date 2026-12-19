package main

import (
	"net/http"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/internal/testutil"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/databricks/databricks-sdk-go/service/workspace"
	"github.com/stretchr/testify/assert"
)

func TestRunValidatesInput(t *testing.T) {
	tests := []struct {
		name    string
		cliPath string
		runID   string
		wantErr string
	}{
		{
			name:    "missing cli",
			runID:   "123",
			wantErr: "-cli: path to databricks CLI binary is required",
		},
		{
			name:    "missing run id",
			cliPath: "databricks",
			wantErr: `GITHUB_RUN_ID "" is not a valid run id`,
		},
		{
			name:    "run id too long",
			cliPath: "databricks",
			runID:   "123456789012",
			wantErr: `GITHUB_RUN_ID "123456789012" is not a valid run id`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("GITHUB_RUN_ID", tt.runID)
			assert.ErrorContains(t, run(t.Context(), tt.cliPath), tt.wantErr)
		})
	}
}

func TestCleanBundlesReportsFailures(t *testing.T) {
	const home = "/Workspace/Users/user@example.com/.bundle"
	const shared = "/Workspace/Shared/user@example.com/.bundle"
	denied := testserver.Response{
		StatusCode: http.StatusForbidden,
		Body:       map[string]string{"error_code": "PERMISSION_DENIED", "message": "denied"},
	}

	tests := []struct {
		name     string
		listings map[string]any
		wantErrs []string
	}{
		{
			name: "nothing deployed",
		},
		{
			// The deployment next to the unlistable directory is still destroyed.
			name: "nested listing fails",
			listings: map[string]any{
				home:                      dirs(home + "/ci123x-a"),
				home + "/ci123x-a":        dirs(home+"/ci123x-a/denied", home+"/ci123x-a/target"),
				home + "/ci123x-a/denied": denied,
				home + "/ci123x-a/target": dirs(home + "/ci123x-a/target/state"),
			},
			wantErrs: []string{
				"cannot list " + home + "/ci123x-a/denied",
				"failed to destroy 1 deployment(s): " + home + "/ci123x-a/target",
			},
		},
		{
			// The listing failure must not stop the destroy under the other root.
			name: "listing and destroy fail",
			listings: map[string]any{
				home:                 denied,
				shared:               dirs(shared + "/ci123x-b"),
				shared + "/ci123x-b": dirs(shared + "/ci123x-b/state"),
			},
			wantErrs: []string{
				"cannot list " + home,
				"failed to destroy 1 deployment(s): " + shared + "/ci123x-b",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := testserver.New(t)
			server.Handle("GET", "/api/2.0/preview/scim/v2/Me", func(req testserver.Request) any {
				return iam.User{UserName: "user@example.com"}
			})
			server.Handle("GET", "/api/2.0/workspace/list", func(req testserver.Request) any {
				if resp, ok := tt.listings[req.URL.Query().Get("path")]; ok {
					return resp
				}
				return testserver.Response{
					StatusCode: http.StatusNotFound,
					Body:       map[string]string{"error_code": "RESOURCE_DOES_NOT_EXIST", "message": "not found"},
				}
			})
			testutil.CleanupEnvironment(t)
			t.Setenv("DATABRICKS_HOST", server.URL)
			t.Setenv("DATABRICKS_TOKEN", "token")

			// A missing CLI binary makes every destroy fail.
			err := cleanBundles(t.Context(), filepath.Join(t.TempDir(), "missing-cli"), "ci123x")
			if len(tt.wantErrs) == 0 {
				assert.NoError(t, err)
			}
			for _, want := range tt.wantErrs {
				assert.ErrorContains(t, err, want)
			}
		})
	}
}

func dirs(paths ...string) workspace.ListResponse {
	var resp workspace.ListResponse
	for _, p := range paths {
		resp.Objects = append(resp.Objects, workspace.ObjectInfo{Path: p, ObjectType: workspace.ObjectTypeDirectory})
	}
	return resp
}
