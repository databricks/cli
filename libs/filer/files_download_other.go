//go:build !windows

package filer

// renameBlocked reports whether a rename over an existing file was refused in
// a way that writing the file in place gets around. Only Windows refuses such a
// rename; elsewhere a rename replaces the file.
func renameBlocked(error) bool {
	return false
}
