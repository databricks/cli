package engine

import (
	"testing"

	"github.com/databricks/cli/bundle/spec/rt"
	"github.com/stretchr/testify/assert"
)

// The rules compare and join paths with "/" (spec L4: file_of(.) == root_file, where root_file is
// bundle_root + "/" + name), so the builtins must give one form on every OS. The state is given the
// Windows separator and Windows paths; the comparisons of the include rules must hold as they do
// with slash paths.
func TestPathBuiltinsUseSlashes(t *testing.T) {
	for _, c := range []struct {
		name string
		sep  rune
		dir  string
		root string
		inc  string
	}{
		{"posix", '/', "/b/x", "/b/x/databricks.yml", "/b/x/resources/extra.yml"},
		{"windows", '\\', `C:\b\x`, `C:\b\x\databricks.yml`, `C:\b\x\resources\extra.yml`},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := &state{dir: c.dir, sep: c.sep, meta: &Meta{Files: []string{"", c.root, c.inc}}}
			rootFile := rt.Concat(rt.Concat(s.bundleRoot(), rt.Some("/")), rt.Some("databricks.yml"))
			inRoot := s.fileOf(FieldMeta{Pos: Pos{File: 1, Line: 1, Col: 1}, Pres: Set})
			inInclude := s.fileOf(FieldMeta{Pos: Pos{File: 2, Line: 1, Col: 1}, Pres: Set})

			// file_of(.) == root_file, the expression of spec lines 85 to 89
			assert.True(t, rt.Truthy(rt.Eq(inRoot, rootFile)), "%s == %s", inRoot.V, rootFile.V)
			assert.False(t, rt.Truthy(rt.Eq(inInclude, rootFile)))
			// a value without a location is taken as written in the root file
			assert.Equal(t, rootFile, s.fileOf(FieldMeta{}))

			// dir(file_of(.)) + "/" + p, the expression of local_abs and of the sync paths
			assert.Equal(t, s.bundleRoot(), rt.Dir(inRoot))
			assert.True(t, rt.Truthy(rt.Under(rt.Dir(inInclude), s.bundleRoot())))
			assert.Equal(t, rt.Some("resources"), rt.Rel(s.bundleRoot(), rt.Dir(inInclude)))
			// the folders of a slash path are slash paths
			assert.Contains(t, rt.Ancestors(inInclude).V, s.bundleRoot().V)
		})
	}
}
