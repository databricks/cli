package fileset

import (
	"path"
	"strings"

	"github.com/databricks/cli/libs/vfs"
)

func NewGlobSet(root vfs.Path, includes []string) (*FileSet, error) {
	if len(includes) == 0 {
		return Empty(), nil
	}

	fs := New(root)
	fs.SetIgnorer(newIncluder(includes))
	return fs, nil
}

// GlobMatcher matches relative paths against patterns the same way [NewGlobSet]
// selects files, without listing any files.
type GlobMatcher struct {
	includer *includer
}

// NewGlobMatcher returns a [GlobMatcher] for patterns. With no patterns, it matches nothing.
func NewGlobMatcher(patterns []string) *GlobMatcher {
	return &GlobMatcher{includer: newIncluder(patterns)}
}

// Matches reports whether the slash-separated path relative to the root matches a pattern.
func (m *GlobMatcher) Matches(relative string) bool {
	return m.includer.matches(relative)
}

func cleanPatterns(patterns []string) []string {
	cleaned := make([]string, len(patterns))
	for k, p := range patterns {
		// path.Clean reads a leading "!" as part of the first segment, so a ".." after
		// it would cancel the negation: "!../../x" would become the positive "x".
		if p, negated := strings.CutPrefix(p, "!"); negated {
			cleaned[k] = "!" + cleanNegated(p)
		} else {
			cleaned[k] = path.Clean(p)
		}
	}
	return cleaned
}

// cleanNegated cleans a negated pattern without its "!". A pattern that starts with "/"
// or "./" is rooted, and it keeps a leading "/": path.Clean would turn "./x" into "x",
// which go-gitignore matches at any depth. A rooted pattern that names the root or
// leaves it keeps no "/": path.Clean keeps "/" as "/" and clamps the ".." in "/../../*"
// to give "/*", both of which unselect every path, while "." and "../../*" match nothing.
func cleanNegated(p string) string {
	cleaned := path.Clean(strings.TrimLeft(p, "/"))
	rooted := strings.HasPrefix(p, "/") || strings.HasPrefix(p, "./")
	if !rooted || cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return cleaned
	}
	return "/" + cleaned
}
