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
// LockUnlock takes the lock, and URL needs none. The other methods need the
// caller to hold it.
type Store interface {
	// LockUnlock locks the workspace and returns the function that unlocks it.
	LockUnlock() func()

	// URL is the workspace's URL. It needs no lock.
	URL() string

	// Now is the workspace's clock, which presigned URLs expire by. It needs no
	// lock.
	Now() time.Time

	// File returns the file at path. The caller holds the lock.
	File(path string) (File, bool)

	// Files returns every file, by path. The caller holds the lock.
	Files() iter.Seq2[string, File]

	// DeleteFile deletes the file at path. The caller holds the lock.
	DeleteFile(path string)

	// ImportFile writes data to path through the workspace import. It reports a
	// missing parent directory, and an existing file without overwrite with the
	// import endpoint's 409, which the Files API routes answer with their own
	// before calling it (see importFile). The caller holds the lock.
	ImportFile(path string, data []byte, overwrite bool) Response

	// IsDirectory reports whether path is a directory. The caller holds the
	// lock.
	IsDirectory(path string) bool

	// Directories returns every directory's path. The caller holds the lock.
	Directories() iter.Seq[string]

	// AddDirectory adds the directory path. The caller holds the lock.
	AddDirectory(path string)

	// DeleteDirectory deletes the directory path. The caller holds the lock.
	DeleteDirectory(path string)

	// HasChildren reports whether anything is in the directory path. The
	// caller holds the lock.
	HasChildren(path string) bool

	// VolumeExists reports whether the UC Volume fullName
	// (<catalog>.<schema>.<volume>) exists. The caller holds the lock.
	VolumeExists(fullName string) bool

	// FilesAPIState returns the workspace's Files API state. The caller holds
	// the lock while it reads or changes it.
	FilesAPIState() *State
}

// State is a workspace's Files API state other than its files: the open
// multipart uploads and the presigned URLs minted. The workspace holds one,
// under its lock.
type State struct {
	// sessions are the open multipart uploads, by session token; next numbers
	// them.
	sessions map[string]*fakeMultipartUpload
	next     int

	// urls are the presigned URLs minted, by path (see mintURL). expireNext
	// is how many URLs minted next expire at once (see expireNextURLs).
	urls       map[string]mintedURL
	expireNext int

	// endpoints are the endpoints GET /api/2.0/fs/endpoints lists, or nil for
	// the default (see setEndpoints).
	endpoints []string
}
