package filer

import (
	"errors"
	"io/fs"

	"golang.org/x/sys/windows"
)

// renameBlocked reports whether a rename over an existing file failed because
// another process has it open without delete sharing, which MoveFileEx needs
// to replace it.
func renameBlocked(err error) bool {
	return errors.Is(err, fs.ErrPermission) || errors.Is(err, windows.ERROR_SHARING_VIOLATION)
}
