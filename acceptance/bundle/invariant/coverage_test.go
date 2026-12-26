package invariant

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type coverageTask struct {
	TaskKey string   `json:"task_key"`
	Path    string   `json:"path,omitempty"`
	Libs    []string `json:"libs,omitempty"`
}

type coverageResource struct {
	Name    string            `json:"name"`
	Comment string            `json:"comment,omitempty"`
	Tags    map[string]string `json:"tags,omitempty"`
	Tasks   []coverageTask    `json:"tasks,omitempty"`
	ID      string            `json:"id,omitempty" bundle:"readonly"`
}

func testFields() *resourceFields {
	typ := reflect.TypeFor[coverageResource]()
	return newResourceFields(typ, typ)
}

func TestCoveragePattern(t *testing.T) {
	f := testFields()
	for path, want := range map[string]string{
		"name":                         "name",
		"tags.team":                    "tags.*",
		"tasks[task_key='a'].path":     "tasks[*].path",
		"tasks[0].libs[1]":             "tasks[*].libs[*]",
		"no_such_field":                "",
		"__embed__[0].path":            "",
		"tasks[task_key='a'].no_field": "",
	} {
		assert.Equal(t, want, f.pattern(path), path)
	}
}

func TestCoverageClassifyChange(t *testing.T) {
	f := testFields()
	for _, tc := range []struct {
		path, old, new string
		fromRef        bool
		want           []fieldOp
	}{
		{"comment", ``, `"x"`, false, []fieldOp{{"comment", OpAdd}}},
		{"comment", `"x"`, ``, false, []fieldOp{{"comment", OpRemove}}},
		{"comment", `"x"`, `"y"`, false, []fieldOp{{"comment", OpChange}}},
		{"comment", `"x"`, `"y"`, true, []fieldOp{{"comment", OpToRef}}},
		{"comment", `"x"`, `""`, false, []fieldOp{{"comment", OpSetEmpty}}},
		{"comment", `"x"`, `"${resources.jobs.a.id}"`, false, []fieldOp{{"comment", OpToRef}}},
		{"tags.team", ``, `"a"`, false, []fieldOp{{"tags", OpMapAdd}}},
		{"tags.team", `"a"`, ``, false, []fieldOp{{"tags", OpMapRemove}}},
		{"tags.team", `"a"`, `"b"`, false, []fieldOp{{"tags.*", OpChange}}},
		{"tags", `{"a":"1"}`, `{"b":"1"}`, false, []fieldOp{{"tags", OpMapAdd}, {"tags", OpMapRemove}}},
		{"tasks[task_key='a']", ``, `{"task_key":"a"}`, false, []fieldOp{{"tasks", OpListAdd}}},
		{"tasks[task_key='a']", `{"task_key":"a"}`, ``, false, []fieldOp{{"tasks", OpListRemove}}},
		{"tasks[task_key='a'].libs", `["x","y"]`, `["y","x"]`, false, []fieldOp{{"tasks[*].libs", OpReorder}}},
		{"tasks[task_key='a'].libs", `["x"]`, `["x","y"]`, false, []fieldOp{{"tasks[*].libs", OpListAdd}}},
		{"tasks[task_key='a'].libs", `["x"]`, `[]`, false, []fieldOp{{"tasks[*].libs", OpSetEmpty}, {"tasks[*].libs", OpListRemove}}},
		{"tags", `{"a":"1"}`, `{}`, false, []fieldOp{{"tags", OpSetEmpty}, {"tags", OpMapRemove}}},
	} {
		got := classifyChange(f, tc.path, json.RawMessage(tc.old), json.RawMessage(tc.new), tc.fromRef)
		assert.Equal(t, tc.want, got, "%s: %s -> %s", tc.path, tc.old, tc.new)
	}
}

func TestCoverageNotApplicable(t *testing.T) {
	f := testFields()
	assert.Equal(t, "read-only", f.notApplicable("id", OpChange))
	assert.Equal(t, "required", f.notApplicable("name", OpRemove))
	assert.Empty(t, f.notApplicable("name", OpChange))
	assert.Empty(t, f.notApplicable("comment", OpRemove))
}

func TestCoverageWrite(t *testing.T) {
	c := NewCoverage()
	require.NoError(t, c.AddPlan("no_drift:volume", `{"plan": {
		"resources.volumes.foo": {"action": "update", "changes": {
			"comment": {"action": "update", "old": "a"},
			"name": {"action": "skip", "old": "a", "new": "a"}
		}},
		"resources.volumes.bar": {"action": "create", "new_state": {"value": {"name": "n"}}}
	}}`))
	dir := t.TempDir()
	require.NoError(t, c.Write(dir))
	rows, err := os.ReadFile(filepath.Join(dir, "fields.tsv"))
	require.NoError(t, err)
	assert.Contains(t, string(rows), "volumes\tcomment\tscalar\tremove\tcovered\tno_drift:volume\n")
	assert.Contains(t, string(rows), "volumes\tname\tscalar\tcreate\tcovered\tno_drift:volume\n")
	assert.Contains(t, string(rows), "volumes\tname\tscalar\tremove\tn/a\trequired\n")
	assert.Contains(t, string(rows), "volumes\tcomment\tscalar\tchange\tmissing\t\n")
	summary, err := os.ReadFile(filepath.Join(dir, "summary.txt"))
	require.NoError(t, err)
	assert.Contains(t, string(summary), "volumes ")
}
