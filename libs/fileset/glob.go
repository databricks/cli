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
		p, negated := strings.CutPrefix(p, "!")
		p = path.Clean(p)
		if negated {
			p = "!" + p
		}
		cleaned[k] = p
	}
	return cleaned
}
