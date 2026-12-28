package rules

import (
	"reflect"
	"runtime"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/libs/dbr"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/databricks/databricks-sdk-go/experimental/mocks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// workspaceSyncRootType is the type of the sync root of syncRootPath, on the runtime of ctx.
func workspaceSyncRootType(t *testing.T, env *dbr.Environment, syncRootPath string) string {
	if runtime.GOOS == "windows" {
		t.Skip("this test is not applicable on Windows")
	}
	b := &bundle.Bundle{}
	w := mocks.NewMockWorkspaceClient(t)
	w.WorkspaceClient.Config = &config.Config{}
	b.SetWorkpaceClient(w.WorkspaceClient)
	ctx := t.Context()
	if env != nil {
		ctx = dbr.MockRuntime(ctx, *env)
	}
	p, err := workspaceSyncRoot(ctx, b, syncRoot{path: syncRootPath})
	require.NoError(t, err)
	return reflect.TypeOf(p).String()
}

// Outside /Workspace, or off the runtime, the sync root is on the local file system.
func TestWorkspaceSyncRootOutsideTheRuntime(t *testing.T) {
	assert.Equal(t, "*vfs.osPath", workspaceSyncRootType(t, &dbr.Environment{IsDbr: true, Version: "15.4"}, "/foo"))
	assert.Equal(t, "*vfs.osPath", workspaceSyncRootType(t, &dbr.Environment{}, "/Workspace/foo"))
}

// Serverless 2.5 and later show notebooks as files; older runtimes are read through the workspace
// files API.
func TestWorkspaceSyncRootDBRVersions(t *testing.T) {
	for _, tc := range []struct {
		version string
		fuse    bool
	}{
		{"client.2.5", true},
		{"client.2.6", true},
		{"client.3", true},
		{"client.3.0", true},
		{"client.3.6", true},
		{"client.4.9", true},
		{"client.4.10", true},
		{"client.1", false},
		{"client.1.13", false},
		{"client.2", false},
		{"client.2.0", false},
		{"client.2.1", false},
		{"client.2.4", false},
		{"15.4", false},
		{"16.3", false},
		{"16.4", false},
		{"17.0", false},
		{"17.1", false},
		{"17.2", false},
		{"17.3", false},
	} {
		t.Run(tc.version, func(t *testing.T) {
			want := "*vfs.filerPath"
			if tc.fuse {
				want = "*vfs.osPath"
			}
			assert.Equal(t, want, workspaceSyncRootType(t, &dbr.Environment{IsDbr: true, Version: tc.version}, "/Workspace/foo"))
		})
	}
}
