//go:build !windows

package installer

// isFileLockError reports false: only Windows refuses renames and deletes of
// files that are open.
func isFileLockError(error) bool {
	return false
}
