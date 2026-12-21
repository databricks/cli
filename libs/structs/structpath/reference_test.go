package structpath_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/dynvar"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPureReferenceMatchesDynvar(t *testing.T) {
	for _, s := range []string{
		"${var.foo}",
		"${resources.jobs.foo.tasks[1].env.key}",
		"${var.résumé_2}",
		"${_private.x}",
		"${resources.jobs.00_job.id}",
		"${resources.jobs.123.id}",
		"${resources.jobs._1.id}",
		"${resources.jobs.0job_.id}",
		"${var.foo.1}",
		"${2fa.token}",
		"${1h}",
		"${1}",
		"${var.foo[0][1]}",
		"${var.jobs['my_job']}",
		"${var.-foo}",
		"${var.foo-}",
		"${var.foo}${var.bar}",
		"prefix_${var.field}",
		"$${var.escaped}",
		"${}",
		"plain_string",
		"",
	} {
		_, ok := structpath.PureReferenceToPath(s)
		assert.Equal(t, dynvar.IsPureVariableReference(s), ok, s)
		assert.Equal(t, dynvar.IsPureVariableReference(s), structpath.IsPureReference(s), s)
	}
}

func TestReferencesMatchDynvar(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "dyn", "dynvar", "testdata", "reference_vectors.json"))
	require.NoError(t, err)
	var file struct {
		Vectors []struct {
			Input string `json:"input"`
		} `json:"vectors"`
	}
	require.NoError(t, json.Unmarshal(raw, &file))
	require.NotEmpty(t, file.Vectors)

	inputs := []string{
		"$${var.escaped}",
		"$${var.escaped} ${var.real}",
		"${var.a}$${var.a}${var.a}",
		"a ${var.a} b ${resources.jobs.x.tasks[0].id} c",
		"${} ${1} plain",
	}
	for _, v := range file.Vectors {
		inputs = append(inputs, v.Input)
	}
	for _, s := range inputs {
		var paths []string
		for _, r := range structpath.References(s) {
			assert.Equal(t, "${"+r.Path+"}", s[r.Start:r.End], s)
			paths = append(paths, r.Path)
		}
		ref, ok := dynvar.NewRef(dyn.V(s))
		assert.Equal(t, ok, len(paths) > 0, s)
		if ok {
			assert.Equal(t, ref.References(), paths, s)
		}
		assert.Equal(t, dynvar.ContainsVariableReference(s), structpath.ContainsReference(s), s)
		assert.Equal(t, dynvar.Unescape(s), structpath.UnescapeReferences(s), s)
		assert.Equal(t, dynvar.ReplaceRef(s, "${var.a}", "X"), structpath.ReplaceReference(s, "${var.a}", "X"), s)
	}
}
