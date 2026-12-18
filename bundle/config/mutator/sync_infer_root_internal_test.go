package mutator

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSyncInferRootInternal_ComputeRoot(t *testing.T) {
	s := syncInferRoot{}

	tcases := []struct {
		path string
		root string
		out  string
	}{
		{
			// Test that "." doesn't change the root.
			path: ".",
			root: "/tmp/some/dir",
			out:  "/tmp/some/dir",
		},
		{
			// Test that a subdirectory doesn't change the root.
			path: "sub",
			root: "/tmp/some/dir",
			out:  "/tmp/some/dir",
		},
		{
			// Test that a parent directory changes the root.
			path: "../common",
			root: "/tmp/some/dir",
			out:  "/tmp/some",
		},
		{
			// Test that a deeply nested parent directory changes the root.
			path: "../../../../../../common",
			root: "/tmp/some/dir/that/is/very/deeply/nested",
			out:  "/tmp/some",
		},
		{
			// Test that a parent directory changes the root at the filesystem root boundary.
			path: "../common",
			root: "/tmp",
			out:  "/",
		},
		{
			// Test that an invalid parent directory doesn't change the root and returns an empty string.
			path: "../common",
			root: "/",
			out:  "",
		},
		{
			// Test that the returned path is cleaned even if the root doesn't change.
			path: "sub",
			root: "/tmp/some/../dir",
			out:  "/tmp/dir",
		},
		{
			// Test that a relative root path also works.
			path: "../common",
			root: "foo/bar",
			out:  "foo",
		},
	}

	for _, tc := range tcases {
		out := s.computeRoot(tc.path, tc.root)
		assert.Equal(t, tc.out, filepath.ToSlash(out))
	}
}

func TestSyncInferRootInternal_RebasePattern(t *testing.T) {
	tcases := []struct {
		name    string
		rel     string
		pattern string
		out     string
	}{
		{
			name:    "sync root is the bundle root",
			rel:     ".",
			pattern: "*.csv",
			out:     "*.csv",
		},
		{
			name:    "negated pattern, sync root is the bundle root",
			rel:     ".",
			pattern: "!*.csv",
			out:     "!*.csv",
		},
		{
			name:    "pattern with a slash, sync root is the bundle root",
			rel:     ".",
			pattern: "src/*.csv",
			out:     "src/*.csv",
		},
		{
			name:    "negated pattern with a leading slash, sync root is the bundle root",
			rel:     ".",
			pattern: "!/keep.csv",
			out:     "!/keep.csv",
		},
		{
			name:    "glob without a slash matches at any depth below the bundle root",
			rel:     "bundle",
			pattern: "*.csv",
			out:     "/bundle/**/*.csv",
		},
		{
			name:    "file name without a slash matches at any depth below the bundle root",
			rel:     "bundle",
			pattern: "lookup.csv",
			out:     "/bundle/**/lookup.csv",
		},
		{
			name:    "variable reference keeps the plain join",
			rel:     "bundle",
			pattern: "${var.pattern}",
			out:     "bundle/${var.pattern}",
		},
		{
			name:    "pattern with a slash stays anchored to the bundle root",
			rel:     "bundle",
			pattern: "src/*.csv",
			out:     "bundle/src/*.csv",
		},
		{
			name:    "pattern with a leading double star",
			rel:     "bundle",
			pattern: "**/*.csv",
			out:     "bundle/**/*.csv",
		},
		{
			name:    "negated pattern without a slash",
			rel:     "bundle",
			pattern: "!*.csv",
			out:     "!/bundle/**/*.csv",
		},
		{
			name:    "negated pattern with a slash",
			rel:     "bundle",
			pattern: "!src/*.csv",
			out:     "!bundle/src/*.csv",
		},
		{
			name:    "negated pattern with a leading slash stays anchored to the bundle root",
			rel:     "bundle",
			pattern: "!/keep.csv",
			out:     "!/bundle/keep.csv",
		},
		{
			name:    "bundle root nested below the sync root",
			rel:     filepath.FromSlash("some/bundle"),
			pattern: "*.csv",
			out:     "/some/bundle/**/*.csv",
		},
	}

	for _, tc := range tcases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.out, rebasePattern(tc.rel, tc.pattern))
		})
	}
}
