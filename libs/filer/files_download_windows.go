package filer

import (
	"errors"
	"io/fs"

	"golang.org/x/sys/windows"
)

// renameBlocked reports whether a rename over an existing file was refused
// with access denied or a sharing violation. That is the case when another
// process has the file open without delete sharing, which MoveFileEx needs to
// replace it, but any access-denied rename is treated the same way, for
// example over a file whose ACL allows writing it but denies DELETE. The
// caller then writes the file in place instead, which fails if it can't be
// written either.
func renameBlocked(err error) bool {
	return errors.Is(err, fs.ErrPermission) || errors.Is(err, windows.ERROR_SHARING_VIOLATION)
}
