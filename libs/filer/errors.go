package filer

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
)

// fileAlreadyExistsError is returned when attempting to write a file at a path
// that already exists, without using the OverwriteIfExists WriteMode flag.
type fileAlreadyExistsError struct {
	path string
}

func (err fileAlreadyExistsError) Error() string {
	return "file already exists: " + err.path
}

func (err fileAlreadyExistsError) Is(other error) bool {
	return other == fs.ErrExist
}

// fileDoesNotExistError is returned when attempting to read, delete, or stat
// a file that does not exist. It is also returned by the workspace files
// extensions client when a notebook exists at a path but a file was expected.
type fileDoesNotExistError struct {
	path string
}

func (err fileDoesNotExistError) Is(other error) bool {
	return other == fs.ErrNotExist
}

func (err fileDoesNotExistError) Error() string {
	return "file does not exist: " + err.path
}

// noSuchDirectoryError is returned when attempting to write a file to a path
// whose parent directory does not exist (without CreateParentDirectories mode),
// or when attempting to read a directory that does not exist.
type noSuchDirectoryError struct {
	path string
}

func (err noSuchDirectoryError) Error() string {
	return "no such directory: " + err.path
}

func (err noSuchDirectoryError) Is(other error) bool {
	return other == fs.ErrNotExist
}

// zipEntryFolderError is returned when the workspace extracts an uploaded .zip into
// its existing parent folder and can't find the folder of one of its entries.
type zipEntryFolderError struct {
	path string
}

func (err zipEntryFolderError) Error() string {
	return fmt.Sprintf("unable to import %s: the workspace extracts a .zip into %s and could not find the folder of one of its entries; "+
		"add a directory entry for each folder to the archive", err.path, path.Dir(err.path))
}

// notADirectory is returned when attempting to read a directory (ReadDir)
// but the path points to a file instead of a directory.
type notADirectory struct {
	path string
}

func (err notADirectory) Error() string {
	return "not a directory: " + err.path
}

func (err notADirectory) Is(other error) bool {
	return other == fs.ErrInvalid
}

// notAFile is returned when attempting to read a file but the path points
// to a directory instead of a file.
type notAFile struct {
	path string
}

func (err notAFile) Error() string {
	return "not a file: " + err.path
}

func (err notAFile) Is(other error) bool {
	return other == fs.ErrInvalid
}

// directoryNotEmptyError is returned when attempting to delete a directory
// that contains files or subdirectories, without using the DeleteRecursively
// DeleteMode flag.
type directoryNotEmptyError struct {
	path string
}

func (err directoryNotEmptyError) Error() string {
	return "directory not empty: " + err.path
}

func (err directoryNotEmptyError) Is(other error) bool {
	return other == fs.ErrInvalid
}

// IsDirectoryNotEmpty reports whether err says a directory could not be
// deleted because it is not empty.
func IsDirectoryNotEmpty(err error) bool {
	_, ok := errors.AsType[directoryNotEmptyError](err)
	return ok
}

// cannotDeleteRootError is returned when attempting to delete the root path
// of the filer. Deleting the root is not allowed as it would break subsequent
// file operations.
type cannotDeleteRootError struct{}

func (err cannotDeleteRootError) Error() string {
	return "unable to delete filer root"
}

func (err cannotDeleteRootError) Is(other error) bool {
	return other == fs.ErrInvalid
}

// permissionError is returned when access is denied to a path, for example
// when attempting to create a directory but lacking write permissions.
type permissionError struct {
	path string
	// err is the underlying API error, preserved so callers can inspect its error_code.
	err error
}

func (err permissionError) Error() string {
	return "access denied: " + err.path
}

func (err permissionError) Is(other error) bool {
	return other == fs.ErrPermission
}

func (err permissionError) Unwrap() error {
	return err.err
}

// maxChildNodeSizeExceeded is the error_code the Workspace API returns, with a 403, when a
// directory is at its child-node limit and cannot accept a new child.
const maxChildNodeSizeExceeded = "MAX_CHILD_NODE_SIZE_EXCEEDED"

// childNodeLimitError is returned when a write or mkdir fails because a workspace directory holds
// as many items as it can. The API reports this as a 403, but it is not a permission
// problem, so it does not match fs.ErrPermission: callers that report permission problems
// would otherwise tell the user to fix permissions that are fine.
type childNodeLimitError struct {
	path string
	err  error
}

func (err childNodeLimitError) Error() string {
	return "unable to create " + err.path + ": the workspace directory has reached its limit on the number of items"
}

func (err childNodeLimitError) Unwrap() error {
	return err.err
}

// IsChildNodeLimit reports whether err says a file or directory could not be
// created because a workspace directory is at its child-node limit.
func IsChildNodeLimit(err error) bool {
	_, ok := errors.AsType[childNodeLimitError](err)
	return ok
}
