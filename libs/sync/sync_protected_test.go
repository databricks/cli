package sync

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/databricks/cli/libs/filer"
	"github.com/databricks/cli/libs/fileset"
	"github.com/databricks/cli/libs/vfs"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRunOnceLeavesProtectedPathsAlone(t *testing.T) {
	// Every spelling of the same path protects it.
	for _, protected := range []string{
		"state/deploy.lock",
		"state/deploy.lock/",
		"./state/deploy.lock",
		"state//deploy.lock",
	} {
		t.Run(protected, func(t *testing.T) {
			testRunOnceLeavesProtectedPathAlone(t, protected)
		})
	}
}

func testRunOnceLeavesProtectedPathAlone(t *testing.T, protected string) {
	ctx := t.Context()
	localDir := t.TempDir()
	remoteDir := t.TempDir()

	writeFile := func(dir, name, content string) {
		p := filepath.Join(dir, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
		require.NoError(t, os.WriteFile(p, []byte(content), 0o644))
	}
	readRemote := func(f filer.Filer, name string) string {
		r, err := f.Read(ctx, name)
		require.NoError(t, err)
		defer r.Close()
		b, err := io.ReadAll(r)
		require.NoError(t, err)
		return string(b)
	}
	names := func(files []fileset.File) []string {
		var out []string
		for _, f := range files {
			out = append(out, filepath.ToSlash(f.Relative))
		}
		return out
	}

	// The lock another deploy holds.
	writeFile(remoteDir, "state/deploy.lock", "theirs")

	writeFile(localDir, "state/deploy.lock", "local")
	writeFile(localDir, "state/notes.txt", "notes")
	// A notebook stored as state/deploy.lock.
	writeFile(localDir, "state/deploy.lock.py", "# Databricks notebook source\nprint(1)\n")

	w, err := databricks.NewWorkspaceClient(&databricks.Config{
		Host:  "https://example.test",
		Token: "x",
		HostMetadataResolver: func(context.Context, string) (*config.HostMetadata, error) {
			return &config.HostMetadata{}, nil
		},
	})
	require.NoError(t, err)
	s, err := New(ctx, SyncOptions{
		WorktreeRoot:         vfs.MustNew(localDir),
		LocalRoot:            vfs.MustNew(localDir),
		Paths:                []string{"."},
		ProtectedPaths:       []string{protected},
		RemotePath:           "/Workspace/remote",
		SnapshotBasePath:     t.TempDir(),
		WorkspaceClient:      w,
		NoValidateRemotePath: true,
	})
	require.NoError(t, err)
	defer s.Close()
	s.filer, err = filer.NewLocalClient(remoteDir)
	require.NoError(t, err)

	listed, err := s.GetFileList(ctx)
	require.NoError(t, err)
	assert.Equal(t, []string{"state/notes.txt"}, names(listed))

	synced, err := s.RunOnce(ctx)
	require.NoError(t, err)
	assert.Equal(t, []string{"state/notes.txt"}, names(synced))
	assert.Equal(t, FileCounts{Uploaded: 1}, s.FileCounts())
	assert.Equal(t, "notes", readRemote(s.filer, "state/notes.txt"))
	assert.Equal(t, "theirs", readRemote(s.filer, "state/deploy.lock"))

	// A snapshot from a CLI that did not protect the lock tracks it; removing
	// the local file must not make sync delete the remote lock.
	s.snapshot.LastModifiedTimes["state/deploy.lock"] = time.Unix(0, 0)
	s.snapshot.LocalToRemoteNames["state/deploy.lock"] = "state/deploy.lock"
	s.snapshot.RemoteToLocalNames["state/deploy.lock"] = "state/deploy.lock"
	require.NoError(t, os.Remove(filepath.Join(localDir, "state", "deploy.lock")))
	require.NoError(t, os.Remove(filepath.Join(localDir, "state", "deploy.lock.py")))

	_, err = s.RunOnce(ctx)
	require.NoError(t, err)
	assert.Equal(t, FileCounts{}, s.FileCounts())
	assert.Equal(t, "theirs", readRemote(s.filer, "state/deploy.lock"))
}
