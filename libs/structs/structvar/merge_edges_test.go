package structvar_test

import (
	"strings"
	"testing"

	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structvar"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type mergeLib struct {
	Whl string `json:"whl,omitempty"`
}

type mergeTask struct {
	Key       string            `json:"task_key,omitempty"`
	Libraries []mergeLib        `json:"libraries,omitempty"`
	Values    []int             `json:"values,omitempty"`
	Tags      map[string]string `json:"tags,omitempty"`
}

type mergeConfig struct {
	Tasks []mergeTask `json:"tasks,omitempty"`
	Queue *apiQueue   `json:"queue,omitempty"`
	Git   apiGit      `json:"git"`
}

func decodeMerge(t *testing.T, yml string) (*mergeConfig, *structvar.StructVar) {
	t.Helper()
	var c mergeConfig
	sv, diags, err := structvar.DecodeYAML("f.yml", strings.NewReader(yml), &c)
	require.NoError(t, err)
	require.Empty(t, diags)
	return &c, sv
}

func taskKey(v structvar.View) string {
	s, _ := v.Get("task_key").AsString()
	return s
}

func mergeTasks(t *testing.T, sv *structvar.StructVar) {
	t.Helper()
	require.NoError(t, sv.MergeElementsByKey(structpath.MustParsePath("tasks"), "task_key", taskKey, false))
}

func lineAt(sv *structvar.StructVar, path string) int {
	locs := sv.Locations.Exact(structpath.MustParsePath(path))
	if len(locs) == 0 {
		return 0
	}
	return locs[0].Line
}

func TestSetKeepsASlotForAnElementAppendedMidPath(t *testing.T) {
	c, sv := decodeMerge(t, "tasks:\n  - task_key: a\n    libraries:\n      - whl: p\n  - task_key: a\n    libraries:\n      - whl: q\n")
	require.NoError(t, sv.Set(structpath.MustParsePath("tasks[0].libraries[1].whl"), "code"))
	mergeTasks(t, sv)
	require.Equal(t, []mergeLib{{"p"}, {"code"}, {"q"}}, c.Tasks[0].Libraries)
	assert.Equal(t, 0, lineAt(sv, "tasks[0].libraries[1].whl"))
	assert.Equal(t, 7, lineAt(sv, "tasks[0].libraries[2].whl"))
}

func TestFailedMergeBelowANilPointerAllocatesNothing(t *testing.T) {
	c, sv := decodeMerge(t, "git:\n  branch: x\n")
	n := 1
	err := sv.Merge(structpath.MustParsePath("queue.bogus"), structvar.NewView(&n, nil, nil))
	require.Error(t, err)
	assert.Nil(t, c.Queue)
}

// A struct written as an empty block decodes to the same value as one written as null, so
// both merge with a reference like null does and keep it; libs/dyn's merge failed for {}.
func TestMergeAnEmptyBlockWithAReferenceKeepsTheReference(t *testing.T) {
	for _, tc := range []struct{ a, b string }{
		{"git: {}\n", "git: ${var.git}\n"},
		{"git: ${var.git}\n", "git: {}\n"},
	} {
		_, sv := decodeMerge(t, tc.a)
		_, other := decodeMerge(t, tc.b)
		require.NoError(t, sv.Merge(nil, other.View()), "%q then %q", tc.a, tc.b)
		assert.Equal(t, map[string]string{"git": "${var.git}"}, sv.Refs, "%q then %q", tc.a, tc.b)
	}
}

func TestMergeElementsByKeyKeepsTheReferencesOfNestedSequences(t *testing.T) {
	_, sv := decodeMerge(t, "tasks:\n  - task_key: a\n    values: ['${var.x}']\n  - task_key: a\n    values: ['${var.y}']\n")
	mergeTasks(t, sv)
	assert.Equal(t, map[string]string{"tasks[0].values[0]": "${var.x}", "tasks[0].values[1]": "${var.y}"}, sv.Refs)
}

func TestMergeElementsByKeyKeepsTheLocationOfAnEmptyMapWrittenFirst(t *testing.T) {
	_, sv := decodeMerge(t, "tasks:\n  - task_key: a\n    tags: {}\n  - task_key: a\n    tags: {}\n")
	mergeTasks(t, sv)
	assert.Equal(t, 3, lineAt(sv, "tasks[0].tags"))
}

func TestDeleteBelowAMissingElementAddsNoSlots(t *testing.T) {
	_, sv := decodeMerge(t, "tasks:\n  - task_key: a\n")
	require.NoError(t, sv.Delete(structpath.MustParsePath("tasks[2].task_key")))
	n := 0
	for range sv.Locations.Sub(structpath.MustParsePath("tasks")).Elems() {
		n++
	}
	assert.Equal(t, 1, n)
}
