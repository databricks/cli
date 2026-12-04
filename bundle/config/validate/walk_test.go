package validate

import (
	"fmt"
	"strings"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/walk"
	"github.com/databricks/cli/libs/diag"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func loadBundle(t *testing.T, yaml string) *bundle.Bundle {
	root, diags := config.LoadFromBytes("databricks.yml", []byte(yaml))
	require.Empty(t, diags)
	return &bundle.Bundle{Config: *root}
}

// summarize renders diagnostics as "summary at path (line)".
func summarize(diags diag.Diagnostics) []string {
	var out []string
	for _, d := range diags {
		line := 0
		if len(d.Locations) > 0 {
			line = d.Locations[0].Line
		}
		out = append(out, fmt.Sprintf("%s at %s (%d)", d.Summary, d.Paths[0], line))
	}
	return out
}

func TestRequiredWalkNestedTasks(t *testing.T) {
	b := loadBundle(t, `
bundle:
  name: test-bundle
resources:
  jobs:
    job:
      tasks:
        - task_key: outer
          for_each_task:
            inputs: "[1, 2]"
            task:
              notebook_task: {}
        - depends_on:
            - outcome: "true"
          task_key: ""
`)
	diags := bundle.Apply(t.Context(), b, Required())
	assert.Equal(t, []string{
		`required field "notebook_path" is not set at resources.jobs.job.tasks[0].for_each_task.task.notebook_task (12)`,
		`required field "task_key" is not set at resources.jobs.job.tasks[0].for_each_task.task (12)`,
		`required field "task_key" is not set at resources.jobs.job.tasks[1].depends_on[0] (14)`,
	}, summarize(diags))
}

func TestRequiredWalkSetValues(t *testing.T) {
	// A pure reference sets a field; null does not. A null block (run_job_task) is not sent,
	// so its fields are not checked. An explicit zero of a field that has no
	// ForceSendFields (here value: 0) is set: it was written.
	b := loadBundle(t, `
bundle:
  name: test-bundle
variables:
  threshold:
    default: 10
resources:
  jobs:
    job:
      health:
        rules:
          - metric: RUN_DURATION_SECONDS
            op: GREATER_THAN
            value: ${var.threshold}
          - metric: RUN_DURATION_SECONDS
            op: GREATER_THAN
            value: 0
      tasks:
        - task_key: run
          run_job_task:
        - task_key: dbt
          dbt_task:
            commands: null
`)
	diags := bundle.Apply(t.Context(), b, Required())
	assert.Equal(t, []string{
		`required field "commands" is not set at resources.jobs.job.tasks[1].dbt_task (23)`,
	}, summarize(diags))
}

func TestEnumWalk(t *testing.T) {
	b := loadBundle(t, `
bundle:
  name: test-bundle
resources:
  jobs:
    job:
      tasks:
        - task_key: a
          run_if: SOMETIMES
          notebook_task:
            notebook_path: ./nb.py
            source: ${var.source}
        - task_key: b
          run_if: ALL_DONE
`)
	diags := bundle.Apply(t.Context(), b, Enum())
	assert.Equal(t, []string{
		`invalid value "SOMETIMES" for enum field. Valid values are [ALL_DONE ALL_FAILED ALL_SUCCESS AT_LEAST_ONE_FAILED AT_LEAST_ONE_SUCCESS NONE_FAILED] at resources.jobs.job.tasks[0].run_if (9)`,
	}, summarize(diags))
}

func TestEnumWalkOrdersTiesByPath(t *testing.T) {
	// Diagnostics without a location tie in the sort; the path breaks the tie.
	b := loadBundle(t, `
bundle:
  name: test-bundle
resources:
  jobs:
    zeta:
      tasks:
        - task_key: a
          run_if: SOMETIMES
    alpha:
      tasks:
        - task_key: a
          run_if: SOMETIMES
    mid:
      tasks:
        - task_key: a
          run_if: SOMETIMES
`)
	diags := bundle.Apply(t.Context(), b, Enum())
	var paths []string
	for _, d := range diags {
		paths = append(paths, d.Paths[0].String())
	}
	assert.Equal(t, []string{
		"resources.jobs.alpha.tasks[0].run_if",
		"resources.jobs.mid.tasks[0].run_if",
		"resources.jobs.zeta.tasks[0].run_if",
	}, paths)
}

func TestWalksSkipEmptyMapKeys(t *testing.T) {
	// The dynamic walk these replace never matched an empty key against a wildcard.
	b := loadBundle(t, `
bundle:
  name: test-bundle
variables:
  "":
    type: bogus
resources:
  jobs:
    "": {}
`)
	var paths []string
	for _, d := range bundle.Apply(t.Context(), b, Enum()) {
		paths = append(paths, d.Paths[0].String())
	}
	for _, d := range bundle.Apply(t.Context(), b, Required()) {
		paths = append(paths, d.Paths[0].String())
	}
	assert.Empty(t, paths)
}

// TestWalksDeeplyNestedForEachTask checks that the walks handle a path longer than the
// first block of the walk's node arena.
func TestWalksDeeplyNestedForEachTask(t *testing.T) {
	const depth = 100
	var sb strings.Builder
	sb.WriteString("bundle:\n  name: test-bundle\nresources:\n  jobs:\n    job:\n      tasks:\n        - task_key: t0\n")
	indent := "          "
	for i := 1; i <= depth; i++ {
		fmt.Fprintf(&sb, "%sfor_each_task:\n%s  inputs: \"[1]\"\n%s  task:\n%s    task_key: t%d\n", indent, indent, indent, indent, i)
		indent += "    "
	}
	fmt.Fprintf(&sb, "%snotebook_task:\n%s  notebook_path: ${var.missing}\n%s  source: INVALID\n", indent, indent, indent)
	b := loadBundle(t, sb.String())

	diags := bundle.ApplySeq(t.Context(), b, Required(), Enum())
	assert.Len(t, diags, 1)
	assert.Contains(t, diags[0].Summary, `invalid value "INVALID"`)

	var refs []string
	walk.Strings(&b.Config, walk.WithReferences, func(_ *walk.Node, s string) (string, bool) {
		refs = append(refs, s)
		return "", false
	})
	assert.Equal(t, []string{"${var.missing}"}, refs)
}
