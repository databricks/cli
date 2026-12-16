package resources

import (
	"context"
	"net/url"

	"github.com/databricks/databricks-sdk-go"
)

const (
	// FilesKey is the config key of the singleton node that syncs the bundle's source
	// files. The plural segment must match ResourceDescription().PluralName below.
	FilesKey = "resources.internal_files." + FilesResourceKey

	// FilesResourceKey is the map key of the singleton files node.
	FilesResourceKey = "bundle"

	// FilesRemotePathRef is a ${...} reference to the workspace path the files are synced
	// to, so resources that read the synced files can depend on the sync.
	FilesRemotePathRef = "${" + FilesKey + ".remote_path}"
)

// Files is an internal resource that reports a bundle's synced source files and uploaded
// artifacts as one node in the plan, and records their content hash in the state. It uploads
// nothing: the deploy's file sync and artifact upload do. It is created by the deploy pipeline
// and is not intended to be declared in user-authored databricks.yml files.
type Files struct {
	// RemotePath is the workspace directory the files are synced to: the bundle's
	// workspace.file_path. It is the resource ID.
	RemotePath string `json:"remote_path"`

	// ContentHash is bundle/deploy/files.ContentHash over the files the sync uploads and the
	// artifact files the deploy uploads. The workspace has no such hash to read back, so it
	// is only recorded, and a change to it plans an update.
	ContentHash string `json:"content_hash"`

	Lifecycle Lifecycle `json:"-"`
}

func (f *Files) Exists(ctx context.Context, w *databricks.WorkspaceClient, id string) (bool, error) {
	_, err := w.Workspace.GetStatusByPath(ctx, id)
	if err != nil {
		return false, err
	}
	return true, nil
}

func (f *Files) ResourceDescription() ResourceDescription {
	return ResourceDescription{
		SingularName:  "internal_file",
		PluralName:    "internal_files",
		SingularTitle: "Internal Files",
		PluralTitle:   "Internal Files",
	}
}

func (f *Files) GetName() string {
	return f.RemotePath
}

func (f *Files) GetURL() (string, bool) {
	// The node stands for a set of files, not one workspace object with a page of its own.
	return "", false
}

func (f *Files) InitializeURL(_ url.URL) {
	// See GetURL: the node has no URL.
}

func (f *Files) GetLifecycle() LifecycleConfig {
	return f.Lifecycle
}
