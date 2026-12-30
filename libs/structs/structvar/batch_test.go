package structvar_test

import (
	"testing"

	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structvar"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const batchConfig = "tasks:\n  - task_key: a\n  - task_key: b\n  - task_key: c\n"

func assignTags(t *testing.T, sv *structvar.StructVar, src structvar.View) {
	t.Helper()
	for _, p := range []string{"tasks[0].tags", "tasks[2].tags", "tasks[1].tags"} {
		_, err := sv.Assign(structpath.MustParsePath(p), src)
		require.NoError(t, err)
	}
}

func TestBatchAssignsTheLocationsOfAssignsOneByOne(t *testing.T) {
	_, srcSV := decodeMerge(t, "tasks:\n  - tags:\n      x: y\n")
	src := srcSV.View().Lookup(structpath.MustParsePath("tasks[0].tags"))

	_, one := decodeMerge(t, batchConfig)
	assignTags(t, one, src)

	_, batched := decodeMerge(t, batchConfig)
	before := batched.Locations
	beforeTasks := before.Exact(structpath.MustParsePath("tasks[1]"))
	batched.Batch(func() { assignTags(t, batched, src) })

	for _, p := range []string{"tasks", "tasks[0]", "tasks[0].tags", "tasks[1].tags.x", "tasks[2].tags", "tasks[2].task_key"} {
		path := structpath.MustParsePath(p)
		assert.Equal(t, one.Locations.Exact(path), batched.Locations.Exact(path), p)
	}
	// The tree from before the batch is not changed in place.
	assert.Nil(t, before.Exact(structpath.MustParsePath("tasks[1].tags")))
	assert.Equal(t, beforeTasks, before.Exact(structpath.MustParsePath("tasks[1]")))
}

func TestBatchDoesNotChangeASubtreeCopiedElsewhere(t *testing.T) {
	_, srcSV := decodeMerge(t, "tasks:\n  - tags:\n      x: y\n")
	src := srcSV.View().Lookup(structpath.MustParsePath("tasks[0].tags"))
	_, sv := decodeMerge(t, batchConfig)
	var copied *structvar.Locations
	sv.Batch(func() {
		_, err := sv.Assign(structpath.MustParsePath("tasks[0].tags"), src)
		require.NoError(t, err)
		// MoveMetadata replaces sv.Locations, so the nodes built so far may be shared.
		sv.MoveMetadata(structpath.MustParsePath("tasks[2]"), structpath.MustParsePath("tasks[1]"))
		copied = sv.Locations
		_, err = sv.Assign(structpath.MustParsePath("tasks[0].tags"), structvar.NewView(&map[string]string{}, nil, nil))
		require.NoError(t, err)
	})
	assert.NotNil(t, copied.Exact(structpath.MustParsePath("tasks[0].tags")))
}

func TestAssignDropsTheReferencesBelowAValueAlsoOnesAddedAfterAnother(t *testing.T) {
	_, sv := decodeMerge(t, batchConfig)
	empty := structvar.NewView(&mergeTask{}, nil, nil)
	sv.Batch(func() {
		require.NoError(t, sv.SetReference(structpath.MustParsePath("tasks[1].tags"), "${var.b}"))
		_, err := sv.Assign(structpath.MustParsePath("tasks[2]"), empty)
		require.NoError(t, err)
		require.NoError(t, sv.SetReference(structpath.MustParsePath("tasks[0].tags"), "${var.a}"))
		_, err = sv.Assign(structpath.MustParsePath("tasks[0]"), empty)
		require.NoError(t, err)
	})
	assert.Equal(t, map[string]string{"tasks[1].tags": "${var.b}"}, sv.Refs)
}
