package paths

import (
	"testing"

	"github.com/databricks/cli/libs/dyn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestVisitClusterLibrariesPaths(t *testing.T) {
	root := dyn.V(map[string]dyn.Value{
		"resources": dyn.V(map[string]dyn.Value{
			"clusters": dyn.V(map[string]dyn.Value{
				"cluster0": dyn.V(map[string]dyn.Value{
					"libraries": dyn.V([]dyn.Value{
						dyn.V(map[string]dyn.Value{"whl": dyn.V("dist/foo.whl")}),
						dyn.V(map[string]dyn.Value{"jar": dyn.V("dist/foo.jar")}),
						dyn.V(map[string]dyn.Value{"pypi": dyn.V(map[string]dyn.Value{"package": dyn.V("foo")})}),
						// Visited where it is defined. Deploying a cluster with such a library
						// still panics in libraries.ExpandGlobReferences, as before this visitor.
						dyn.V("${resources.clusters.cluster1.libraries[0]}"),
						// Not local paths: left unchanged.
						dyn.V(map[string]dyn.Value{"whl": dyn.V("")}),
						dyn.V(map[string]dyn.Value{"whl": dyn.V("${resources.volumes.v.volume_path}/pkg.whl")}),
					}),
				}),
			}),
		}),
	})

	var actual []dyn.Path
	_, err := VisitClusterLibrariesPaths(root, func(p dyn.Path, mode TranslateMode, v dyn.Value) (dyn.Value, error) {
		assert.Equal(t, TranslateModeLocalRelativeWithPrefix, mode)
		actual = append(actual, p)
		return v, nil
	})
	require.NoError(t, err)

	expected := []dyn.Path{
		dyn.MustPathFromString("resources.clusters.cluster0.libraries[0].whl"),
		dyn.MustPathFromString("resources.clusters.cluster0.libraries[1].jar"),
	}
	assert.ElementsMatch(t, expected, actual)
}
