package fileset

import (
	"regexp"
	"strings"
	"sync"

	ignore "github.com/sabhiram/go-gitignore"
)

// Ignorer is the interface for what determines if a path
// in the [FileSet] must be ignored or not.
type Ignorer interface {
	IgnoreFile(path string) (bool, error)
	IgnoreDirectory(path string) (bool, error)
}

// nopIgnorer implements an [Ignorer] that doesn't ignore anything.
type nopIgnorer struct{}

func (nopIgnorer) IgnoreFile(path string) (bool, error) {
	return false, nil
}

func (nopIgnorer) IgnoreDirectory(path string) (bool, error) {
	return false, nil
}

type includer struct {
	matcher  *ignore.GitIgnore
	patterns []string
}

func newIncluder(includes []string) *includer {
	includes = cleanPatterns(includes)
	matcher := ignore.CompileIgnoreLines(includes...)
	return &includer{
		matcher:  matcher,
		patterns: includes,
	}
}

// canMatchUnder reports whether a pattern can match a path under dir.
func (i *includer) canMatchUnder(dir string) bool {
	for _, pattern := range i.patterns {
		if patternCanMatchUnder(pattern, dir) {
			return true
		}
	}
	return false
}

// go-gitignore anchors a pattern to the root only when it starts with "/" or has this
// "dir/...*.ext" shape, which it rewrites to start with "/". Other patterns match at any depth.
var gitignoreAnchoredShape = sync.OnceValue(func() *regexp.Regexp {
	return regexp.MustCompile(`([^\/+])/.*\*\.`)
})

// go-gitignore compiles a pattern into a regular expression, escaping "." and "?".
// A pattern without other regular expression syntax has its segments without "*" matched
// literally. U+FFFD is left out too: in a regular expression it also matches invalid UTF-8. "**" is handled separately: go-gitignore turns "/**" into "(|/.*)", which joins
// what follows it to the previous segment.
var plainPattern = sync.OnceValue(func() *regexp.Regexp {
	return regexp.MustCompile(`^[^\\+()\[\]{}|^$\x{FFFD}]*$`)
})

// patternCanMatchUnder reports whether pattern can match a path under the directory dir.
// It errs on the side of true: only an anchored, plain pattern whose literal leading
// segments differ from dir's rules dir out. It reads the pattern in the order
// go-gitignore's getPatternFromLine does.
func patternCanMatchUnder(pattern, dir string) bool {
	pattern = strings.TrimRight(pattern, "\r")
	// A comment matches nothing.
	if strings.HasPrefix(pattern, "#") {
		return false
	}
	pattern = strings.Trim(pattern, " ")
	// A negated pattern only unselects paths that an earlier pattern selected.
	if pattern == "" || strings.HasPrefix(pattern, "!") {
		return false
	}
	// go-gitignore drops a "#" that the trim above exposed.
	pattern = strings.TrimPrefix(pattern, "#")
	if !plainPattern().MatchString(pattern) {
		return true
	}
	if !strings.HasPrefix(pattern, "/") && !gitignoreAnchoredShape().MatchString(pattern) {
		return true
	}
	patternSegments := strings.Split(strings.TrimPrefix(pattern, "/"), "/")
	// go-gitignore compiles a whole "**" segment to a match of any number of segments,
	// but joins a "**" inside a segment to the segment before it.
	for _, segment := range patternSegments {
		if segment != "**" && strings.Contains(segment, "**") {
			return true
		}
	}
	dirSegments := strings.Split(dir, "/")
	for k := 0; k < len(patternSegments) && k < len(dirSegments); k++ {
		if patternSegments[k] == "" || strings.Contains(patternSegments[k], "*") {
			return true
		}
		if patternSegments[k] != dirSegments[k] {
			return false
		}
	}
	return true
}

func (i *includer) IgnoreFile(path string) (bool, error) {
	return i.ignore(path), nil
}

// IgnoreDirectory skips a directory only when no pattern can match a path under it.
// Patterns like 'foo/bar/*.go' select files in directories they don't match, so the
// listing has to enter every directory a pattern can reach. Skipping the rest keeps it
// out of large or unreadable gitignored directories, such as .venv or a container's
// data volume, that bundles' internal include pattern can never select from.
func (i *includer) IgnoreDirectory(path string) (bool, error) {
	return path != "." && !i.canMatchUnder(path), nil
}

func (i *includer) ignore(path string) bool {
	// If matched, do not ignore the file because we want to include it
	return !i.matches(path)
}

func (i *includer) matches(path string) bool {
	return i.matcher.MatchesPath(path)
}
