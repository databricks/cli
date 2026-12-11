package plantext

import (
	"strings"
	"testing"

	"github.com/databricks/cli/bundle/deployplan"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPathSegments(t *testing.T) {
	cases := []struct {
		path string
		want []string
	}{
		{
			path: "name",
			want: []string{"name"},
		},
		{
			path: "trigger.periodic.interval",
			want: []string{"trigger", "periodic", "interval"},
		},
		{
			path: "tasks[task_key='main'].libraries[0].whl",
			want: []string{"tasks[task_key='main']", "libraries[0]", "whl"},
		},
		{
			path: "spark_conf['spark.executor.memory']",
			want: []string{"spark_conf['spark.executor.memory']"},
		},
		{
			path: "[group_name='data-team'].level",
			want: []string{"[group_name='data-team']", "level"},
		},
		{
			path: "[principal='a@example.test'].privileges[1]",
			want: []string{"[principal='a@example.test']", "privileges[1]"},
		},
		{
			path: "matrix[0][1].value",
			want: []string{"matrix[0][1]", "value"},
		},
		{
			path: "tags['it''s']",
			want: []string{"tags['it''s']"},
		},
		{
			path: "",
			want: nil,
		},
	}
	for _, c := range cases {
		t.Run(c.path, func(t *testing.T) {
			got, err := pathSegments(c.path)
			require.NoError(t, err)
			assert.Equal(t, c.want, got)
		})
	}
}

func TestPathSegmentsError(t *testing.T) {
	_, err := pathSegments("not a [path")
	assert.ErrorContains(t, err, `parsing change path "not a [path"`)

	_, err = buildTree(deployplan.Changes{"not a [path": {Action: deployplan.Update}}, false)
	assert.ErrorContains(t, err, `parsing change path "not a [path"`)
}

func TestCompareNatural(t *testing.T) {
	sorted := []string{
		"",
		"libraries[2]",
		"libraries[10]",
		"libraries[10].whl",
		"libraries[010]x",
		"task01",
		"task1",
		"task1b",
		"task2a",
		"task10",
		"tasks",
	}
	for i, a := range sorted {
		for j, b := range sorted {
			got := compareNatural(a, b)
			switch {
			case i < j:
				assert.Negative(t, got, "%q < %q", a, b)
			case i > j:
				assert.Positive(t, got, "%q > %q", a, b)
			default:
				assert.Zero(t, got, "%q", a)
			}
		}
	}
}

// outline prints the tree, one node per line, with a star on a changed field.
func outline(n *node, depth int) string {
	var out strings.Builder
	for _, c := range n.children {
		out.WriteString(strings.Repeat("  ", depth) + c.label)
		if c.change != nil {
			out.WriteString(" *")
		}
		out.WriteString("\n")
		out.WriteString(outline(c, depth+1))
	}
	return out.String()
}

func TestBuildTree(t *testing.T) {
	cases := []struct {
		name  string
		paths []string
		skip  []string
		want  string
	}{
		{
			name:  "single field",
			paths: []string{"name"},
			want:  "name *\n",
		},
		{
			name:  "a chain without branches is one level",
			paths: []string{"tasks[task_key='a'].new_cluster.autoscale.max_workers"},
			want:  "tasks[task_key='a'].new_cluster.autoscale.max_workers *\n",
		},
		{
			name: "a level appears where paths branch",
			paths: []string{
				"tasks[task_key='a'].new_cluster.autoscale.max_workers",
				"tasks[task_key='a'].new_cluster.autoscale.min_workers",
				"tasks[task_key='a'].timeout_seconds",
				"tasks[task_key='b'].timeout_seconds",
				"name",
			},
			want: `name *
tasks[task_key='a']
  new_cluster.autoscale
    max_workers *
    min_workers *
  timeout_seconds *
tasks[task_key='b'].timeout_seconds *
`,
		},
		{
			name:  "list items are in numeric order",
			paths: []string{"libraries[10].whl", "libraries[9].whl", "libraries[1].whl"},
			want:  "libraries[1].whl *\nlibraries[9].whl *\nlibraries[10].whl *\n",
		},
		{
			name:  "skipped changes are left out",
			paths: []string{"name"},
			skip:  []string{"email_notifications", "tasks[task_key='a'].run_if"},
			want:  "name *\n",
		},
		{
			name:  "nothing to show",
			paths: nil,
			skip:  []string{"email_notifications"},
			want:  "",
		},
		{
			name:  "a block that changed as a whole keeps its changed fields below it",
			paths: []string{"schedule", "schedule.timezone_id"},
			want:  "schedule *\n  timezone_id *\n",
		},
		{
			name:  "a changed block with one changed field is not folded into it",
			paths: []string{"a.b", "a.b.c.d"},
			want:  "a.b *\n  c.d *\n",
		},
		{
			name:  "a list that changed as a whole keeps its changed elements below it",
			paths: []string{"tasks", "tasks[task_key='a'].description", "tasks[task_key='b']"},
			want:  "tasks *\n  [task_key='a'].description *\n  [task_key='b'] *\n",
		},
		{
			name:  "a skipped list does not nest its elements",
			paths: []string{"tasks[task_key='a'].description"},
			skip:  []string{"tasks"},
			want:  "tasks[task_key='a'].description *\n",
		},
		{
			name:  "a nested list that changed as a whole",
			paths: []string{"matrix[0]", "matrix[0][1].value"},
			want:  "matrix[0] *\n  [1].value *\n",
		},
		{
			name:  "paths that start with a selector",
			paths: []string{"[group_name='admins'].level", "[group_name='users']"},
			want:  "[group_name='admins'].level *\n[group_name='users'] *\n",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			changes := deployplan.Changes{}
			for _, p := range c.paths {
				changes[p] = &deployplan.ChangeDesc{Action: deployplan.Update}
			}
			for _, p := range c.skip {
				changes[p] = &deployplan.ChangeDesc{Action: deployplan.Skip}
			}
			tree, err := buildTree(changes, false)
			require.NoError(t, err)
			assert.Equal(t, c.want, outline(tree, 0))
		})
	}
}

// The order must not depend on the order of the map of changes.
func TestBuildTreeIsDeterministic(t *testing.T) {
	changes := deployplan.Changes{}
	for _, p := range []string{"b", "a.x", "a.y", "c[2]", "c[10]", "d.e.f"} {
		changes[p] = &deployplan.ChangeDesc{Action: deployplan.Update}
	}
	for _, p := range []string{"task1", "task01", "x[1]", "x[01]"} {
		changes[p] = &deployplan.ChangeDesc{Action: deployplan.Update}
	}
	tree, err := buildTree(changes, false)
	require.NoError(t, err)
	first := outline(tree, 0)
	for range 50 {
		tree, err := buildTree(changes, false)
		require.NoError(t, err)
		assert.Equal(t, first, outline(tree, 0))
	}
}
