package bundle

import (
	"os"
	"path/filepath"
)

// GlobInclude returns the paths that the 'include' entry matches under root.
// An entry is a glob pattern, but a file name can contain glob characters too
// (for example res[1].yml or res[.yml). When the pattern matches nothing or is
// malformed, and a file with exactly that name exists, the entry names that
// file, so it is returned instead. A pattern that matches something keeps its
// glob result. Only a regular file is used, so an entry naming a directory
// still matches nothing.
func GlobInclude(root, entry string) ([]string, error) {
	path := filepath.Join(root, entry)
	matches, err := filepath.Glob(path)
	if len(matches) == 0 {
		if info, statErr := os.Stat(path); statErr == nil && info.Mode().IsRegular() {
			return []string{path}, nil
		}
	}
	return matches, err
}

// SetIncludePatterns records the raw (unexpanded) 'include' patterns from the
// root databricks.yml. ProcessRootIncludes calls this before it overwrites
// Config.Include with the expanded list of loaded files.
func (b *Bundle) SetIncludePatterns(patterns []string) {
	b.includePatterns = patterns
}

// IncludePatterns returns the raw 'include' patterns set by SetIncludePatterns.
func (b *Bundle) IncludePatterns() []string {
	return b.includePatterns
}

// IsFileIncluded reports whether absPath is matched by any of the root
// 'include' patterns. absPath must be an absolute path. Patterns are resolved
// against the files currently on disk, so a file generated after load is
// matched only if it now satisfies one of the patterns.
func (b *Bundle) IsFileIncluded(absPath string) bool {
	for _, pattern := range b.includePatterns {
		// Includes must be relative paths; the loader errors on absolute ones.
		if filepath.IsAbs(pattern) {
			continue
		}

		// Anchor the pattern to the bundle root, same as ProcessRootIncludes.
		matches, err := GlobInclude(b.BundleRootPath, pattern)
		if err != nil {
			continue
		}

		for _, match := range matches {
			absMatch, err := filepath.Abs(match)
			if err != nil {
				continue
			}
			if absMatch == absPath {
				return true
			}
		}
	}

	return false
}
