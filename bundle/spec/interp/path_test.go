package interp

import (
	"testing"

	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The text of a path is the text structpath gives it (what Go prints in a diagnostic), and reading
// the text gives the path back, whatever a key holds.
func TestPathTextIsStructpath(t *testing.T) {
	keys := []string{"a", "a.b", "c[0]", "p[x]", "a]", "a,b", "it's", "a b", "a*b", "job-", "0job_", "123", "", "{x}", `q"q`, "['k']"}
	for _, k := range keys {
		p := path{{Key: "resources"}, {Key: "jobs"}, {Key: k}, {Key: "tasks"}, {Idx: 2, IsIdx: true}, {Key: "task_key"}}
		node := structpath.NewPath(nil, "resources", "jobs")
		node = structpath.NewStringKey(node, k)
		node = structpath.NewIndex(structpath.NewStringKey(node, "tasks"), 2)
		node = structpath.NewStringKey(node, "task_key")
		assert.Equal(t, node.String(), p.String(), "key %q", k)
		assert.Equal(t, p, parsePath(p.String()), "key %q", k)

		parsed, err := structpath.ParsePath(p.String())
		require.NoError(t, err, "key %q", k)
		assert.Equal(t, node.String(), parsed.String(), "key %q", k)
	}
	assert.Equal(t, path(nil), parsePath(""))
	assert.Equal(t, path{{Key: "var"}, {Key: "x"}, {Idx: 0, IsIdx: true}, {Key: "y"}}, parsePath("var.x[0].y"))
}
