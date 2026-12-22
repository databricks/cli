package trampoline

import (
	"testing"

	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structvar"
	"github.com/databricks/databricks-sdk-go/service/compute"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// IsMovedTaskField must match exactly the fields CleanUp removes from a wrapped task: bundle validate
// skips references in them because the plan never sees them.
func TestIsMovedTaskFieldMatchesCleanUp(t *testing.T) {
	task := jobs.Task{
		TaskKey: "t",
		PythonWheelTask: &jobs.PythonWheelTask{
			PackageName:     "p",
			EntryPoint:      "e",
			Parameters:      []string{"a"},
			NamedParameters: map[string]string{"k": "v"},
		},
		NewCluster: &compute.ClusterSpec{SparkVersion: "15.4.x-scala2.12", NumWorkers: 1},
		// The wheel library is last, so removing it does not shift the others' indices.
		Libraries: []compute.Library{
			{Pypi: &compute.PythonPyPiLibrary{Package: "x"}},
			{Jar: "/Workspace/Shared/a.jar"},
			{Whl: "/Workspace/Shared/p.whl"},
		},
	}
	require.True(t, WrapsTask(task))

	cleaned := task
	require.NoError(t, (&pythonTrampoline{}).CleanUp(&cleaned))
	before := structvar.NewView(&task, nil, nil)
	after := structvar.NewView(&cleaned, nil, nil)

	leaves := 0
	err := structvar.Walk(before, func(p *structpath.PathNode, v structvar.View) error {
		if v.Kind() == structvar.KindMap || v.Kind() == structvar.KindSequence {
			return nil
		}
		leaves++
		// A field CleanUp removed is missing from after, so the lookup fails.
		got := after.Lookup(p)
		removed := !got.IsValid() || got.AsAny() != v.AsAny()
		assert.Equal(t, removed, IsMovedTaskField(p), "field %s", p)
		return nil
	})
	require.NoError(t, err)
	assert.Greater(t, leaves, 5)
}
