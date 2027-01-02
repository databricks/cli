package direct

import (
	"reflect"
	"testing"

	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/databricks-sdk-go/service/compute"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUnresolvedRefsAt(t *testing.T) {
	refs := map[string]string{
		"aws_attributes":                 "${resources.clusters.a.aws_attributes}",
		"spark_conf['spark.x']":          "${resources.jobs.up.id}",
		"tasks[0].condition_task.left":   "${resources.jobs.up.id}",
		"tasks[1].condition_task":        "${resources.jobs.a.tasks[0].condition_task}",
		"tasks[1].condition_task.right2": "unrelated",
	}
	for _, tt := range []struct {
		path        string
		wantDelayed bool
		wantNested  map[string]string
	}{
		// A field inside a field that still holds a reference.
		{path: "aws_attributes.zone_id", wantDelayed: true},
		{path: "aws_attributes", wantDelayed: true},
		{path: "tasks[0].condition_task.left", wantDelayed: true},
		// A block with a reference inside.
		{path: "tasks[0].condition_task", wantNested: map[string]string{"left": "${resources.jobs.up.id}"}},
		{path: "tasks[0]", wantNested: map[string]string{"condition_task.left": "${resources.jobs.up.id}"}},
		{path: "spark_conf", wantNested: map[string]string{"['spark.x']": "${resources.jobs.up.id}"}},
		// Fields next to a reference.
		{path: "tasks[0].condition_task.right"},
		{path: "tasks[2]"},
		{path: "azure_attributes"},
	} {
		t.Run(tt.path, func(t *testing.T) {
			delayed, nested, err := unresolvedRefsAt(refs, structpath.MustParsePath(tt.path))
			require.NoError(t, err)
			assert.Equal(t, tt.wantDelayed, delayed)
			got := map[string]string{}
			for relPath, ref := range nested {
				got[relPath.String()] = ref
			}
			if tt.wantNested == nil {
				assert.Empty(t, got)
			} else {
				assert.Equal(t, tt.wantNested, got)
			}
		})
	}
}

func TestDropStructIndices(t *testing.T) {
	for _, tt := range []struct {
		typ  reflect.Type
		path string
		want string
	}{
		{reflect.TypeFor[*jobs.JobSettings](), "tasks[0].condition_task[0].left", "tasks[0].condition_task.left"},
		{reflect.TypeFor[*jobs.JobSettings](), "tasks[1].condition_task", "tasks[1].condition_task"},
		{reflect.TypeFor[*jobs.JobSettings](), "tags['a.b']", "tags['a.b']"},
		{reflect.TypeFor[*compute.ClusterSpec](), "aws_attributes[0].zone_id", "aws_attributes.zone_id"},
	} {
		t.Run(tt.path, func(t *testing.T) {
			assert.Equal(t, tt.want, dropStructIndices(tt.typ, structpath.MustParsePath(tt.path)).String())
		})
	}
}

func TestDeepCopy(t *testing.T) {
	value, err := deepCopy(nil)
	require.NoError(t, err)
	assert.Nil(t, value)

	tags := map[string]string{"a": "1"}
	value, err = deepCopy(tags)
	require.NoError(t, err)
	assert.Equal(t, tags, value)
	value.(map[string]string)["a"] = "2"
	assert.Equal(t, "1", tags["a"])

	task := &jobs.ConditionTask{Left: "x", Op: jobs.ConditionTaskOpEqualTo}
	value, err = deepCopy(task)
	require.NoError(t, err)
	assert.Equal(t, task, value)
	assert.NotSame(t, task, value)
}
