package structvar_test

import (
	"fmt"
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

func TestUpdateSequenceThatKeepsEveryElementChangesNothing(t *testing.T) {
	_, sv := decodeMerge(t, batchConfig)
	require.NoError(t, sv.SetReference(structpath.MustParsePath("tasks[1].tags"), "${var.b}"))
	locs, refs := sv.Locations, sv.Refs
	sv.UpdateSequence(structpath.MustParsePath("tasks"), [][]int{{0}, {1}, {2}})
	assert.Same(t, locs, sv.Locations)
	assert.Equal(t, fmt.Sprintf("%p", refs), fmt.Sprintf("%p", sv.Refs))
	assert.Equal(t, map[string]string{"tasks[1].tags": "${var.b}"}, sv.Refs)
}

func TestUpdateSequenceMovesTheReferencesAddedAfterTheSortedKeys(t *testing.T) {
	_, sv := decodeMerge(t, "tasks:\n  - values: [1]\n  - task_key: b\n  - values: [3]\n")
	require.NoError(t, sv.SetReference(structpath.MustParsePath("tasks[0].values[0]"), "${var.a}"))
	sv = &structvar.StructVar{Value: sv.Value, Refs: sv.Refs, Locations: sv.Locations}
	sv.UseSortedRefKeys(func() []string { return []string{"tasks[0].values[0]"} })
	// A scalar: setting it looks up its own key only, so the sorted keys are not read yet.
	require.NoError(t, sv.SetReference(structpath.MustParsePath("tasks[2].values[0]"), "${var.c}"))
	sv.UpdateSequence(structpath.MustParsePath("tasks"), [][]int{{2}, {1}, {0}})
	assert.Equal(t, map[string]string{"tasks[0].values[0]": "${var.c}", "tasks[2].values[0]": "${var.a}"}, sv.Refs)
}
