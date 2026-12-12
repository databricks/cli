package structdiff

import (
	"testing"

	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type keyedTask struct {
	TaskKey   string         `json:"task_key"`
	DependsOn []keyedDepends `json:"depends_on,omitempty"`
	Tags      []string       `json:"tags,omitempty"`
}

type keyedDepends struct {
	TaskKey string `json:"task_key"`
}

type keyedJob struct {
	Tasks  []keyedTask          `json:"tasks"`
	Params map[string]string    `json:"params,omitempty"`
	Nested map[string]keyedTask `json:"nested,omitempty"`
}

func TestChangePath(t *testing.T) {
	job := keyedJob{
		Tasks: []keyedTask{
			{TaskKey: "a"},
			{TaskKey: "b", DependsOn: []keyedDepends{{TaskKey: "a"}}, Tags: []string{"x"}},
		},
		Params: map[string]string{"env": "x"},
		Nested: map[string]keyedTask{"n": {TaskKey: "n"}},
	}
	sliceKeys := map[string]KeyFunc{
		"tasks":               func(x keyedTask) (string, string) { return "task_key", x.TaskKey },
		"tasks[*].depends_on": func(x keyedDepends) (string, string) { return "task_key", x.TaskKey },
	}
	for in, want := range map[string]string{
		"tasks[1].task_key":               "tasks[task_key='b'].task_key",
		"tasks[1].depends_on[0].task_key": "tasks[task_key='b'].depends_on[task_key='a'].task_key",
		"tasks[1].tags[0]":                "tasks[task_key='b'].tags[0]",
		"tasks[task_key='a'].task_key":    "tasks[task_key='a'].task_key",
		"tasks":                           "tasks",
		"params.env":                      "params['env']",
		"params['env']":                   "params['env']",
		"nested.n.task_key":               "nested['n'].task_key",
	} {
		got, err := ChangePath(job, structpath.MustParsePath(in), sliceKeys)
		require.NoError(t, err, in)
		assert.Equal(t, want, got.String(), in)
	}

	_, err := ChangePath(job, structpath.MustParsePath("tasks[5].task_key"), sliceKeys)
	assert.Error(t, err)
}
