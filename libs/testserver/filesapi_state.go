package testserver

import (
	"iter"
	"maps"
	"time"

	"github.com/databricks/cli/libs/testserver/filesapi"
	"github.com/databricks/databricks-sdk-go/service/workspace"
)

// FakeWorkspace implements filesapi.Store over its files and directories.
var _ filesapi.Store = (*FakeWorkspace)(nil)

// URL implements filesapi.Store.
// Now is the workspace's clock (see idSource).
func (s *FakeWorkspace) Now() time.Time {
	return s.now()
}

func (s *FakeWorkspace) URL() string {
	return s.url
}

// File implements filesapi.Store.
func (s *FakeWorkspace) File(path string) (filesapi.File, bool) {
	entry, ok := s.files[path]
	return filesapi.File{Data: entry.Data, Modified: entry.Modified, ModifiedAt: entry.Info.ModifiedAt}, ok
}

// Files implements filesapi.Store.
func (s *FakeWorkspace) Files() iter.Seq2[string, filesapi.File] {
	return func(yield func(string, filesapi.File) bool) {
		for path, entry := range s.files {
			if !yield(path, filesapi.File{Data: entry.Data, Modified: entry.Modified, ModifiedAt: entry.Info.ModifiedAt}) {
				return
			}
		}
	}
}

// DeleteFile implements filesapi.Store.
func (s *FakeWorkspace) DeleteFile(path string) {
	delete(s.files, path)
}

// ImportFile implements filesapi.Store with the workspace import of a file, as
// PUT /api/2.0/fs/files has always stored one.
func (s *FakeWorkspace) ImportFile(path string, data []byte, overwrite bool) filesapi.Response {
	return filesapi.Response(s.importFileLocked(path, data, overwrite, nil, importFileConflicts))
}

// IsDirectory implements filesapi.Store.
func (s *FakeWorkspace) IsDirectory(path string) bool {
	_, ok := s.directories[path]
	return ok
}

// Directories implements filesapi.Store.
func (s *FakeWorkspace) Directories() iter.Seq[string] {
	return maps.Keys(s.directories)
}

// AddDirectory implements filesapi.Store.
func (s *FakeWorkspace) AddDirectory(path string) {
	s.directories[path] = workspace.ObjectInfo{
		ObjectType: "DIRECTORY",
		Path:       path,
		ObjectId:   s.nextTreenodeID(),
	}
}

// DeleteDirectory implements filesapi.Store.
func (s *FakeWorkspace) DeleteDirectory(path string) {
	delete(s.directories, path)
}

// HasChildren implements filesapi.Store.
func (s *FakeWorkspace) HasChildren(path string) bool {
	return s.hasChildren(path)
}

// VolumeExists implements filesapi.Store.
func (s *FakeWorkspace) VolumeExists(fullName string) bool {
	_, ok := s.Volumes[volumeKey(fullName)]
	return ok
}

// FilesAPIState implements filesapi.Store.
func (s *FakeWorkspace) FilesAPIState() *filesapi.State {
	return &s.filesAPI
}
