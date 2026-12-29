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

// coverageConfig and coverageState differ in their tags, as the config and state types of a
// resource do: the read-only and internal tags are on the config type.
type coverageConfig struct {
	UID string `json:"uid" bundle:"internal"`
}

type coverageState struct {
	UID string `json:"uid"`
}

func testFields() *resourceFields {
	typ := reflect.TypeFor[coverageResource]()
	return newResourceFields(typ, typ)
}

// jsonValue decodes the JSON of a plan change's old or new value, nil for "".
func jsonValue(t *testing.T, s string) any {
	t.Helper()
	if s == "" {
		return nil
	}
	var v any
	require.NoError(t, json.Unmarshal([]byte(s), &v))
	return v
}

func TestCoveragePattern(t *testing.T) {
	f := testFields()
	for path, want := range map[string]string{
		"name":                         "name",
		"tags.team":                    "tags.*",
		"tags['spark.speculation']":    "tags.*",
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
		name    string
		path    string
		old     string
		new     string
		fromRef bool
		want    []fieldOp
	}{
		{
			name: "add",
			path: "comment",
			new:  `"x"`,
			want: []fieldOp{{field: "comment", op: OpAdd}},
		},
		{
			name: "remove",
			path: "comment",
			old:  `"x"`,
			want: []fieldOp{{field: "comment", op: OpRemove}},
		},
		{
			name: "change",
			path: "comment",
			old:  `"x"`,
			new:  `"y"`,
			want: []fieldOp{{field: "comment", op: OpChange}},
		},
		{
			name:    "change from a reference",
			path:    "comment",
			old:     `"x"`,
			new:     `"y"`,
			fromRef: true,
			want:    []fieldOp{{field: "comment", op: OpToRef}},
		},
		{
			name: "change to empty",
			path: "comment",
			old:  `"x"`,
			new:  `""`,
			want: []fieldOp{{field: "comment", op: OpSetEmpty}},
		},
		{
			name: "change to a reference",
			path: "comment",
			old:  `"x"`,
			new:  `"${resources.jobs.a.id}"`,
			want: []fieldOp{{field: "comment", op: OpToRef}},
		},
		{
			name: "old equals new is no op, only the remote side changed",
			path: "comment",
			old:  `"x"`,
			new:  `"x"`,
			want: nil,
		},
		{
			name: "map key added",
			path: "tags.team",
			new:  `"a"`,
			want: []fieldOp{{field: "tags", op: OpMapAdd}},
		},
		{
			name: "map key removed",
			path: "tags.team",
			old:  `"a"`,
			want: []fieldOp{{field: "tags", op: OpMapRemove}},
		},
		{
			name: "map value changed",
			path: "tags.team",
			old:  `"a"`,
			new:  `"b"`,
			want: []fieldOp{{field: "tags.*", op: OpChange}},
		},
		{
			name: "map with a key added and one removed",
			path: "tags",
			old:  `{"a":"1"}`,
			new:  `{"b":"1"}`,
			want: []fieldOp{{field: "tags", op: OpMapAdd}, {field: "tags", op: OpMapRemove}},
		},
		{
			name: "list element added",
			path: "tasks[task_key='a']",
			new:  `{"task_key":"a"}`,
			want: []fieldOp{{field: "tasks", op: OpListAdd}},
		},
		{
			name: "list element removed",
			path: "tasks[task_key='a']",
			old:  `{"task_key":"a"}`,
			want: []fieldOp{{field: "tasks", op: OpListRemove}},
		},
		{
			name: "list reordered",
			path: "tasks[task_key='a'].libs",
			old:  `["x","y"]`,
			new:  `["y","x"]`,
			want: []fieldOp{{field: "tasks[*].libs", op: OpReorder}},
		},
		{
			name: "list element added to a list",
			path: "tasks[task_key='a'].libs",
			old:  `["x"]`,
			new:  `["x","y"]`,
			want: []fieldOp{{field: "tasks[*].libs", op: OpListAdd}},
		},
		{
			name: "list emptied",
			path: "tasks[task_key='a'].libs",
			old:  `["x"]`,
			new:  `[]`,
			want: []fieldOp{{field: "tasks[*].libs", op: OpSetEmpty}, {field: "tasks[*].libs", op: OpListRemove}},
		},
		{
			name: "map emptied",
			path: "tags",
			old:  `{"a":"1"}`,
			new:  `{}`,
			want: []fieldOp{{field: "tags", op: OpSetEmpty}, {field: "tags", op: OpMapRemove}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := classifyChange(f, tc.path, jsonValue(t, tc.old), jsonValue(t, tc.new), tc.fromRef)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestCoverageNotApplicable(t *testing.T) {
	f := testFields()
	assert.Equal(t, "read-only", f.notApplicable("id", OpChange))
	assert.Equal(t, "required", f.notApplicable("name", OpRemove))
	assert.Empty(t, f.notApplicable("name", OpChange))
	assert.Empty(t, f.notApplicable("comment", OpRemove))
	assert.NotEmpty(t, f.notApplicable("tasks[*]", OpAdd))
	assert.Empty(t, f.notApplicable("tasks[*]", OpChange))

	// The config's internal tag applies although the state field has none.
	fields := newResourceFields(reflect.TypeFor[coverageState](), reflect.TypeFor[coverageConfig]())
	assert.Equal(t, "read-only", fields.notApplicable("uid", OpChange))
}

func TestCoverageAddPlanReorder(t *testing.T) {
	c := NewCoverage()
	// The shape `bundle plan -o json` gives a same-length list of strings: one change per index.
	require.NoError(t, c.AddPlan("no_drift:job", `{"plan": {
		"resources.jobs.foo": {"action": "update", "changes": {
			"environments[environment_key='test_env'].spec.dependencies[0]": {"action": "update", "old": "a", "new": "b", "remote": "a"},
			"environments[environment_key='test_env'].spec.dependencies[1]": {"action": "update", "old": "b", "new": "a", "remote": "b"}
		}}
	}}`))
	assert.Contains(t, c.hits, coverageKey{resourceType: "jobs", field: "environments[*].spec.dependencies", op: OpReorder})
	assert.NotContains(t, c.hits, coverageKey{resourceType: "jobs", field: "environments[*].spec.dependencies[*]", op: OpChange})
}

func TestCoverageAddPlanSkippedReorder(t *testing.T) {
	c := NewCoverage()
	require.NoError(t, c.AddPlan("no_drift:job", `{"plan": {
		"resources.jobs.foo": {"action": "skip", "changes": {
			"environments[environment_key='test_env'].spec.dependencies[0]": {"action": "skip", "reason": "remote_already_set", "old": "a", "new": "b", "remote": "b"},
			"environments[environment_key='test_env'].spec.dependencies[1]": {"action": "skip", "reason": "remote_already_set", "old": "b", "new": "a", "remote": "a"}
		}}
	}}`))
	assert.Empty(t, c.hits)
}

// A state-only update, which the workspace already has, sends nothing, so it covers no operation:
// neither the reorder nor the change.
func TestCoverageAddPlanStateOnly(t *testing.T) {
	c := NewCoverage()
	require.NoError(t, c.AddPlan("no_drift:job", `{"plan": {
		"resources.jobs.foo": {"action": "update", "state_only": true, "changes": {
			"environments[environment_key='test_env'].spec.dependencies[0]": {"action": "update", "state_only": true, "reason": "remote_already_set", "old": "a", "new": "b", "remote": "b"},
			"environments[environment_key='test_env'].spec.dependencies[1]": {"action": "update", "state_only": true, "reason": "remote_already_set", "old": "b", "new": "a", "remote": "a"},
			"description": {"action": "update", "state_only": true, "reason": "remote_already_set", "old": "x", "new": "y", "remote": "y"}
		}}
	}}`))
	assert.Empty(t, c.hits)
}

func TestCoverageAddPlanRemoteOnly(t *testing.T) {
	c := NewCoverage()
	require.NoError(t, c.AddPlan("no_drift:job", `{"plan": {
		"resources.jobs.foo": {"action": "update", "changes": {
			"description": {"action": "update", "old": "x", "new": "x", "remote": "y"}
		}}
	}}`))
	assert.Empty(t, c.hits)
}

func TestCoverageAddPlanPermissions(t *testing.T) {
	c := NewCoverage()
	require.NoError(t, c.AddPlan("permissions:job", `{"plan": {
		"resources.jobs.foo.permissions": {"action": "update", "changes": {
			"[user_name='a']": {"action": "update", "new": {"level": "CAN_VIEW", "user_name": "a"}},
			"[user_name='b']": {"action": "update", "old": {"level": "CAN_VIEW", "user_name": "b"}}
		}},
		"resources.jobs.bar.permissions": {"action": "create", "new_state": {"value": {
			"object_id": "/jobs/1",
			"__embed__": [{"level": "CAN_VIEW", "user_name": "a"}]
		}}}
	}}`))
	assert.Contains(t, c.hits, coverageKey{resourceType: "jobs.permissions", field: "", op: OpListAdd})
	assert.Contains(t, c.hits, coverageKey{resourceType: "jobs.permissions", field: "", op: OpListRemove})
	assert.Contains(t, c.hits, coverageKey{resourceType: "jobs.permissions", field: "", op: OpCreate})
	assert.Contains(t, c.hits, coverageKey{resourceType: "jobs.permissions", field: "[*]", op: OpCreate})
	assert.NotContains(t, c.hits, coverageKey{resourceType: "jobs.permissions", field: "[*]", op: OpAdd})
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

func TestCoverageWalkJSONDottedKey(t *testing.T) {
	var got []string
	walkJSON(nil, map[string]any{"spark_conf": map[string]any{"spark.speculation": "true"}}, func(path string) {
		got = append(got, path)
	})
	assert.ElementsMatch(t, []string{"spark_conf", "spark_conf['spark.speculation']"}, got)
	assert.Equal(t, "spark_conf.*", testFieldsFor(t).pattern("spark_conf['spark.speculation']"))
}

// testFieldsFor returns the fields of a resource with a map whose keys can contain dots.
func testFieldsFor(t *testing.T) *resourceFields {
	t.Helper()
	type resource struct {
		SparkConf map[string]string `json:"spark_conf,omitempty"`
	}
	typ := reflect.TypeFor[resource]()
	return newResourceFields(typ, typ)
}
