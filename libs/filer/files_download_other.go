//go:build !windows

package filer

// renameBlocked reports whether a rename over an existing file failed because
// another process holds it open. Only Windows refuses such a rename.
func renameBlocked(error) bool {
	return false
}
