package files

import (
	"encoding/json"
	"path"
	"testing"
	"time"
	"uuid"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/locker"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/service/workspace"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestDeleteStopsWhenAnotherRunTookTheLock: the root delete lands but is answered with a 504, and
// another run takes the lock before the repeat. The repeat would remove that run's files, so the
// delete is not repeated.
func TestDeleteStopsWhenAnotherRunTookTheLock(t *testing.T) {
	const root = "/Workspace/Users/u@example.test/.bundle/b/default"
	statePath := path.Join(root, "state")
	server := testserver.New(t)
	rootDeletes := 0
	server.Handle("POST", "/api/2.0/workspace/delete", func(req testserver.Request) any {
		var body struct {
			Path      string `json:"path"`
			Recursive bool   `json:"recursive"`
		}
		require.NoError(t, json.Unmarshal(req.Body, &body))
		if !body.Recursive {
			return req.Workspace.WorkspaceDelete(body.Path, false)
		}
		rootDeletes++
		req.Workspace.WorkspaceDelete(body.Path, true)
		other, err := json.Marshal(locker.LockState{ID: uuid.New(), AcquisitionTime: time.Now(), User: "other@example.test"}) //nolint:exhaustruct // a lock that is not forced
		require.NoError(t, err)
		req.Workspace.WorkspaceMkdirs(workspace.Mkdirs{Path: statePath})
		resp := req.Workspace.WorkspaceFilesImportFile(path.Join(statePath, locker.LockFileName), other, false)
		// A zero status is the handler's success.
		require.Zero(t, resp.StatusCode, "%v", resp.Body)
		return testserver.Response{StatusCode: 504, Body: "upstream request timeout"}
	})
	testserver.AddDefaultHandlers(server)
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token"})
	require.NoError(t, err)

	ctx := env.Set(t.Context(), retry.IntervalMsVariable, "1")
	l, err := locker.CreateLocker("u@example.test", statePath, w)
	require.NoError(t, err)
	require.NoError(t, l.Lock(ctx, false))
	b := &bundle.Bundle{Config: config.Root{Workspace: config.Workspace{RootPath: root, StatePath: statePath}}, Locker: l}
	b.SetWorkpaceClient(w)

	diags := bundle.Apply(ctx, b, Delete(true))
	require.Error(t, diags.Error())
	assert.Contains(t, diags.Error().Error(), "the deploy lock is now held by other@example.test")
	assert.Equal(t, 1, rootDeletes)
}

// TestDeleteStopsWhenOnlyTheLockWasDeleted: a recursive delete is not atomic, so the first
// attempt removes the lock and fails before the rest of the tree. Another run may have deployed
// under a lock of its own during the pause before the repeat, so the delete is not repeated.
func TestDeleteStopsWhenOnlyTheLockWasDeleted(t *testing.T) {
	const root = "/Workspace/Users/u@example.test/.bundle/b/default"
	statePath := path.Join(root, "state")
	filesPath := path.Join(root, "files")
	server := testserver.New(t)
	rootDeletes := 0
	server.Handle("POST", "/api/2.0/workspace/delete", func(req testserver.Request) any {
		var body struct {
			Path      string `json:"path"`
			Recursive bool   `json:"recursive"`
		}
		require.NoError(t, json.Unmarshal(req.Body, &body))
		if !body.Recursive {
			return req.Workspace.WorkspaceDelete(body.Path, false)
		}
		rootDeletes++
		if rootDeletes == 1 {
			req.Workspace.WorkspaceDelete(path.Join(statePath, locker.LockFileName), false)
			// Another run's deploy, which took and released the lock before the repeat.
			resp := req.Workspace.WorkspaceFilesImportFile(path.Join(statePath, "resources.json"), []byte("{}"), false)
			require.Zero(t, resp.StatusCode, "%v", resp.Body)
			return testserver.Response{StatusCode: 500, Body: "internal error"}
		}
		return req.Workspace.WorkspaceDelete(body.Path, true)
	})
	testserver.AddDefaultHandlers(server)
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token"})
	require.NoError(t, err)

	ctx := env.Set(t.Context(), retry.IntervalMsVariable, "1")
	require.NoError(t, w.Workspace.MkdirsByPath(ctx, filesPath))
	l, err := locker.CreateLocker("u@example.test", statePath, w)
	require.NoError(t, err)
	require.NoError(t, l.Lock(ctx, false))
	dir := t.TempDir()
	b := &bundle.Bundle{
		BundleRootPath: dir,
		SyncRootPath:   dir,
		Config: config.Root{
			Bundle:    config.Bundle{Target: "default"},
			Workspace: config.Workspace{RootPath: root, StatePath: statePath},
		},
		Locker: l,
	}
	b.SetWorkpaceClient(w)

	diags := bundle.Apply(ctx, b, Delete(true))
	require.Error(t, diags.Error())
	assert.Contains(t, diags.Error().Error(), "removed the deploy lock but not the whole tree; run bundle destroy again")
	assert.Equal(t, 1, rootDeletes)
	_, err = w.Workspace.GetStatusByPath(ctx, path.Join(statePath, "resources.json"))
	assert.NoError(t, err, "the other run's state is kept")
}

// TestDeleteFailsWhenTheRootStatusReadKeepsFailing: the first attempt removes the lock and fails.
// Without the root's status it is not known whether the tree is gone, so destroy fails with the
// status error, and the delete is neither repeated nor counted as done.
func TestDeleteFailsWhenTheRootStatusReadKeepsFailing(t *testing.T) {
	const root = "/Workspace/Users/u@example.test/.bundle/b/default"
	statePath := path.Join(root, "state")
	server := testserver.New(t)
	rootDeletes := 0
	rootStatusReads := 0
	server.Handle("POST", "/api/2.0/workspace/delete", func(req testserver.Request) any {
		var body struct {
			Path      string `json:"path"`
			Recursive bool   `json:"recursive"`
		}
		require.NoError(t, json.Unmarshal(req.Body, &body))
		if !body.Recursive {
			return req.Workspace.WorkspaceDelete(body.Path, false)
		}
		rootDeletes++
		req.Workspace.WorkspaceDelete(path.Join(statePath, locker.LockFileName), false)
		return testserver.Response{StatusCode: 500, Body: "internal error"}
	})
	server.Handle("GET", "/api/2.0/workspace/get-status", func(req testserver.Request) any {
		p := req.URL.Query().Get("path")
		if p == root {
			rootStatusReads++
			return testserver.Response{StatusCode: 500, Body: "internal error"}
		}
		return req.Workspace.WorkspaceGetStatus(p, false, false)
	})
	testserver.AddDefaultHandlers(server)
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token"})
	require.NoError(t, err)

	ctx := env.Set(t.Context(), retry.IntervalMsVariable, "1")
	l, err := locker.CreateLocker("u@example.test", statePath, w)
	require.NoError(t, err)
	require.NoError(t, l.Lock(ctx, false))
	dir := t.TempDir()
	b := &bundle.Bundle{
		BundleRootPath: dir,
		SyncRootPath:   dir,
		Config: config.Root{
			Bundle:    config.Bundle{Target: "default"},
			Workspace: config.Workspace{RootPath: root, StatePath: statePath},
		},
		Locker: l,
	}
	b.SetWorkpaceClient(w)

	diags := bundle.Apply(ctx, b, Delete(true))
	require.Error(t, diags.Error())
	assert.Contains(t, diags.Error().Error(), "GET "+server.URL+"/api/2.0/workspace/get-status")
	assert.Equal(t, 1, rootDeletes, "the delete is not repeated")
	// Each repeat of the delete first reads the root's status, and that error is transient too.
	assert.Equal(t, retry.MaxRetries, rootStatusReads)
}
