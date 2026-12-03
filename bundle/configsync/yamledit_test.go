package configsync

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func change(operation OperationType, path string, value any) FieldChange {
	return FieldChange{WritePath: path, Change: &ConfigChangeDesc{Operation: operation, Value: value}}
}

func TestApplyChangesToYAMLEdits(t *testing.T) {
	for _, tc := range []struct {
		name    string
		content string
		changes []FieldChange
		want    string
	}{
		{
			name:    "add key",
			content: "job:\n  name: a # name\n",
			changes: []FieldChange{change(OperationAdd, "job.tags", map[string]any{"team": "x"})},
			want:    "job:\n  name: a # name\n  tags:\n    team: x\n",
		},
		{
			name:    "replace key",
			content: "job:\n  # head\n  name: a\n  other: b\n",
			changes: []FieldChange{change(OperationReplace, "job.name", "b")},
			want:    "job:\n  # head\n  name: b\n  other: b\n",
		},
		{
			name:    "remove key",
			content: "job:\n  name: a\n  other: b\n",
			changes: []FieldChange{change(OperationRemove, "job.name", nil)},
			want:    "job:\n  other: b\n",
		},
		{
			name:    "insert at index",
			content: "tasks:\n  - a\n  - b\n",
			changes: []FieldChange{change(OperationAdd, "tasks[1]", "c")},
			want:    "tasks:\n  - a\n  - c\n  - b\n",
		},
		{
			name:    "append",
			content: "tasks:\n  - a\n",
			changes: []FieldChange{change(OperationAdd, "tasks[*]", map[string]any{"task_key": "b"})},
			want:    "tasks:\n  - a\n  - task_key: b\n",
		},
		{
			name:    "replace element",
			content: "tasks:\n  - a\n  - b\n",
			changes: []FieldChange{change(OperationReplace, "tasks[1]", "c")},
			want:    "tasks:\n  - a\n  - c\n",
		},
		{
			name:    "replace keeps the line comment",
			content: "job:\n  timeout_seconds: 3600 # one hour\n",
			changes: []FieldChange{change(OperationReplace, "job.timeout_seconds", 7200)},
			want:    "job:\n  timeout_seconds: 7200 # one hour\n",
		},
		{
			name:    "replace flow value with a block one",
			content: "job:\n  tags: {a: b} # tuned\n",
			changes: []FieldChange{change(OperationReplace, "job.tags", map[string]any{"a": "c"})},
			want:    "job:\n  tags: # tuned\n    a: c\n",
		},
		{
			name:    "replace in an anchored flow mapping through an alias",
			content: "jobs:\n  base: &base {\n    tags: {a: b}, # tuned\n    name: x\n  }\n  job: *base\n",
			changes: []FieldChange{change(OperationReplace, "jobs.job.tags", map[string]any{"a": "c"})},
			want:    "jobs:\n  base: &base {tags: {a: c}, name: x}\n  job: *base\n",
		},
		{
			name:    "replace in a flow mapping after removing an earlier element",
			content: "tasks:\n  - a\n  - b\n  - {\n    tags: {a: b}, # tuned\n    name: x\n  }\n",
			changes: []FieldChange{change(OperationReplace, "tasks[2].tags", map[string]any{"a": "c"}), change(OperationRemove, "tasks[0]", nil)},
			want:    "tasks:\n  - b\n  - tags: # tuned\n      a: c\n    name: x\n",
		},
		{
			name:    "replace with an empty value",
			content: "job:\n  tags: {a: b} # tuned\n",
			changes: []FieldChange{change(OperationReplace, "job.tags", map[string]any{})},
			want:    "job:\n  tags: {} # tuned\n",
		},
		{
			name:    "replace with an empty value under a commented key",
			content: "job:\n  tags: # tuned\n    a: b\n",
			changes: []FieldChange{change(OperationReplace, "job.tags", map[string]any{})},
			want:    "job:\n  tags: {} # tuned\n",
		},
		{
			name:    "replace element keeps its comments",
			content: "tasks:\n  # first\n  - a # inline\n  - b\n",
			changes: []FieldChange{change(OperationReplace, "tasks[0]", "c")},
			want:    "tasks:\n  # first\n  - c # inline\n  - b\n",
		},
		{
			name:    "replace mapping element keeps its head comment",
			content: "tasks:\n  # first\n  - task_key: a\n",
			changes: []FieldChange{change(OperationReplace, "tasks[0]", map[string]any{"task_key": "b"})},
			want:    "tasks:\n  # first\n  - task_key: b\n",
		},
		{
			name:    "replace element with a block one",
			content: "tasks:\n  - a # inline\n",
			changes: []FieldChange{change(OperationReplace, "tasks[0]", map[string]any{"task_key": "b"})},
			want:    "tasks:\n  # inline\n  - task_key: b\n",
		},
		{
			name:    "add replaces a null value",
			content: "job:\n  name: null # set later\n",
			changes: []FieldChange{change(OperationAdd, "job.name", "a")},
			want:    "job:\n  name: a # set later\n",
		},
		{
			name:    "remove element",
			content: "tasks:\n  - a\n  - b\n",
			changes: []FieldChange{change(OperationRemove, "tasks[0]", nil)},
			want:    "tasks:\n  - b\n",
		},
		{
			name:    "missing parents",
			content: "targets:\n  default:\n    mode: development\n",
			changes: []FieldChange{change(OperationAdd, "targets.default.resources.pipelines.my_pipeline.tags.foo", "bar")},
			want:    "targets:\n  default:\n    mode: development\n    resources:\n      pipelines:\n        my_pipeline:\n          tags:\n            foo: bar\n",
		},
		{
			name:    "missing sequence parent",
			content: "job:\n  name: a\n",
			changes: []FieldChange{change(OperationAdd, "job.tasks[0].task_key", "main")},
			want:    "job:\n  name: a\n  tasks:\n    - task_key: main\n",
		},
		{
			name:    "null parent",
			content: "job:\n  tags: null # none yet\n",
			changes: []FieldChange{change(OperationAdd, "job.tags.team", "x")},
			want:    "job:\n  tags: # none yet\n    team: x\n",
		},
		{
			name:    "null sequence parent",
			content: "job:\n  tasks: ~\n",
			changes: []FieldChange{change(OperationAdd, "job.tasks[*]", "a")},
			want:    "job:\n  tasks:\n    - a\n",
		},
		{
			name:    "empty parent",
			content: "job:\n  tags: {}\n",
			changes: []FieldChange{change(OperationAdd, "job.tags.team", "x")},
			want:    "job:\n  tags:\n    team: x\n",
		},
		{
			name:    "add through alias",
			content: "defaults: &defaults\n  timeout: 1\njob: *defaults\n",
			changes: []FieldChange{change(OperationAdd, "job.retries", 2)},
			want:    "defaults: &defaults\n  timeout: 1\n  retries: 2\njob: *defaults\n",
		},
		{
			name:    "add next to merge key",
			content: "defaults: &defaults\n  timeout: 1\njob:\n  <<: *defaults\n",
			changes: []FieldChange{change(OperationAdd, "job.timeout", 2)},
			want:    "defaults: &defaults\n  timeout: 1\njob:\n  <<: *defaults\n  timeout: 2\n",
		},
		{
			name:    "alias follows a moved anchor",
			content: "a: &x\n  k: 1\nb: *x\nc: *x\n",
			changes: []FieldChange{change(OperationRemove, "a", nil), change(OperationReplace, "c.k", 2)},
			want:    "b: &x\n  k: 2\nc: *x\n",
		},
		{
			name:    "emptied mapping takes a key",
			content: "job:\n  tags:\n    a: 1\n",
			changes: []FieldChange{change(OperationRemove, "job.tags.a", nil), change(OperationAdd, "job.tags.b", 2)},
			want:    "job:\n  tags:\n    b: 2\n",
		},
		{
			name:    "line ending in a space",
			content: "job:\n  name: a\n",
			changes: []FieldChange{change(OperationAdd, "job.query", "SELECT 1 \nFROM t")},
			want:    "job:\n  name: a\n  query: \"SELECT 1 \\nFROM t\"\n",
		},
		{
			name:    "YAML 1.1 bool under a null parent",
			content: "job:\n  tags: null\n",
			changes: []FieldChange{change(OperationAdd, "job.tags.flag", "yes")},
			want:    "job:\n  tags:\n    flag: \"yes\"\n",
		},
		{
			name:    "blank lines",
			content: "a: 1\n\nb:\n  c: 2\n\n  d: 3\n",
			changes: []FieldChange{change(OperationReplace, "b.c", 4), change(OperationAdd, "b.e", 5)},
			want:    "a: 1\n\nb:\n  c: 4\n\n  d: 3\n  e: 5\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := syncChanges(t, tc.content, tc.changes...)
			require.NoError(t, err)
			assert.Equal(t, tc.want, out)
		})
	}
}

func TestApplyChangesToYAMLErrors(t *testing.T) {
	for _, tc := range []struct {
		name    string
		content string
		change  FieldChange
		want    string
	}{
		{"replace missing key", "job:\n  name: a\n", change(OperationReplace, "job.tags", "x"), "field not found in YAML configuration: op replace job.tags: key tags does not exist and can not be replaced"},
		{"remove missing parent", "job:\n  name: a\n", change(OperationRemove, "job.tags.team", nil), "field not found in YAML configuration: op remove job.tags.team: parent path job.tags does not exist"},
		{"remove out of bounds", "tasks:\n  - a\n", change(OperationRemove, "tasks[1]", nil), "failed to apply change: op remove tasks[1]: remove index key out of bounds (idx 1, len 1)"},
		{"add out of bounds", "tasks:\n  - a\n", change(OperationAdd, "tasks[2]", "b"), "failed to apply change: op add tasks[2]: add index key out of bounds (idx 2, len 1)"},
		{"add under a scalar", "job: a\n", change(OperationAdd, "job.name", "b"), "failed to apply change: op add job.name: unexpected yaml node: scalar can not be a container"},
		{"add a key to a sequence", "tasks:\n  - a\n", change(OperationAdd, "tasks.name", "b"), "failed to apply change: op add tasks.name: can not add tasks.name to a sequence"},
		{"later element of a new sequence", "job:\n  name: a\n", change(OperationAdd, "job.tasks[1]", "b"), "failed to apply change: op add job.tasks[1]: parent path job.tasks does not exist"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := syncChanges(t, tc.content, tc.change)
			assert.ErrorContains(t, err, tc.want)
		})
	}
}
