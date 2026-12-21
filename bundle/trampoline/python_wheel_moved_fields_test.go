package trampoline

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/databricks/cli/libs/structs/structpath"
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
	before, after := asJSON(t, task), asJSON(t, cleaned)

	leaves := 0
	var walk func(path *structpath.PathNode, v, w any, inAfter bool)
	walk = func(path *structpath.PathNode, v, w any, inAfter bool) {
		switch x := v.(type) {
		case map[string]any:
			wm, ok := w.(map[string]any)
			for k, e := range x {
				we, found := wm[k]
				walk(structpath.NewStringKey(path, k), e, we, inAfter && ok && found)
			}
		case []any:
			wl, ok := w.([]any)
			for i, e := range x {
				var we any
				found := ok && i < len(wl)
				if found {
					we = wl[i]
				}
				walk(structpath.NewIndex(path, i), e, we, inAfter && found)
			}
		default:
			leaves++
			// A field CleanUp removed is missing from after, or holds another value there.
			removed := !inAfter || !reflect.DeepEqual(v, w)
			assert.Equal(t, removed, IsMovedTaskField(path.AsSlice()), "field %s", path)
		}
	}
	walk(nil, before, after, true)
	assert.Greater(t, leaves, 5)
}

func asJSON(t *testing.T, v any) any {
	buf, err := json.Marshal(v)
	require.NoError(t, err)
	var out any
	require.NoError(t, json.Unmarshal(buf, &out))
	return out
}
