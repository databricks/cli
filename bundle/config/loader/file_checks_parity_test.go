package loader

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/bundle/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func checkFileChecksParity(t *testing.T, path string) bool {
	f, diags := config.ParseFile(path)
	if diags.HasError() {
		return false
	}
	root, diags := config.Load(path)
	if diags.HasError() {
		return false
	}
	assert.ElementsMatch(t, definedResources(root), f.Resources(), path)
	var want []string
	if len(root.Include) > 0 {
		for _, l := range root.GetLocations("include") {
			want = append(want, l.String())
		}
	}
	var got []string
	for _, l := range f.IncludeLocations() {
		got = append(got, l.String())
	}
	assert.Equal(t, want, got, path)
	return true
}

// TestFileChecksParity expects the checks of a parsed file to see the resources and
// includes that decoding the file finds, for every YAML file of the acceptance tests.
func TestFileChecksParity(t *testing.T) {
	n := 0
	err := filepath.WalkDir("../../../acceptance", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if ext := filepath.Ext(path); ext == ".yml" || ext == ".yaml" {
			if checkFileChecksParity(t, path) {
				n++
			}
		}
		return nil
	})
	require.NoError(t, err)
	t.Logf("%d files", n)
}

func TestFileChecksParityCases(t *testing.T) {
	for i, content := range []string{
		"resources:\n  jobs:\n    a: {name: a}\n    b:\n    c: ${var.c}\n    d: 5\n    e: [1]\n  unknown:\n    x: {}\n  pipelines: ${var.p}\n",
		"x: &r\n  jobs:\n    a: &a {}\nresources:\n  <<: *r\n  pipelines:\n    p: *a\ntargets:\n  dev:\n    resources:\n      jobs:\n        a:\n  prod:\n  qa: ${var.t}\n  st:\n    resources: null\n",
		"include: [a.yml]\n", "include: [null]\n", "include: a.yml\n", "include: [[a]]\n", "include: []\n",
		"resources:\n  jobs:\n    a: {}\n    a: null\n",
	} {
		path := filepath.Join(t.TempDir(), "f.job.yml")
		require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
		assert.True(t, checkFileChecksParity(t, path), i)
	}
}
