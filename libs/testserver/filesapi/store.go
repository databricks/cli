package filesapi

import (
	"iter"
	"time"
)

// File is a file as the Files API reads it.
type File struct {
	Data []byte

	// Modified is when the file was last written, or zero if the workspace
	// doesn't know. It moves one second per write, for Last-Modified.
	Modified time.Time

	// ModifiedAt is the workspace object's modified_at, in milliseconds, which
	// the directory listing reports as last_modified.
	ModifiedAt int64
}

// Store is the fake workspace, as the Files API needs it. The workspace keeps
// the files it reaches with its own workspace files, in one map under one lock,
// so that a file written through either API reads back through the other.
//
// LockUnlock takes the lock. The other methods need the caller to hold it.
type Store interface {
	// LockUnlock locks the workspace and returns the function that unlocks it.
	LockUnlock() func()

	// URL is the workspace's URL.
	URL() string

	// File returns the file at path.
	File(path string) (File, bool)

	// Files returns every file, by path.
	Files() iter.Seq2[string, File]

	// DeleteFile deletes the file at path.
	DeleteFile(path string)

	// ImportFile writes data to path through the workspace import. It reports a
	// missing parent directory, and an existing file without overwrite with the
	// import endpoint's 409, which the Files API routes answer with their own
	// before calling it (see importFile).
	ImportFile(path string, data []byte, overwrite bool) Response

	// IsDirectory reports whether path is a directory.
	IsDirectory(path string) bool

	// Directories returns every directory's path.
	Directories() iter.Seq[string]

	// AddDirectory adds the directory path.
	AddDirectory(path string)

	// DeleteDirectory deletes the directory path.
	DeleteDirectory(path string)

	// HasChildren reports whether anything is in the directory path.
	HasChildren(path string) bool

	// VolumeExists reports whether the UC Volume fullName
	// (<catalog>.<schema>.<volume>) exists.
	VolumeExists(fullName string) bool

	// FilesAPIState returns the workspace's Files API state.
	FilesAPIState() *State
}

// State is a workspace's Files API state other than its files: the open
// multipart uploads. The workspace holds one, under its lock.
type State struct {
	// sessions are the open multipart uploads, by session token; next numbers
	// them.
	sessions map[string]*fakeMultipartUpload
	next     int
}
