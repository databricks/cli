package engine

import (
	"fmt"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// places are the locations of path as "file:line:column", the file relative to the bundle root.
func places(t *testing.T, meta *Meta, dir, path string) []string {
	var out []string
	for _, l := range meta.LocateString(path) {
		rel, err := filepath.Rel(dir, l.File)
		require.NoError(t, err)
		out = append(out, fmt.Sprintf("%s:%d:%d", filepath.ToSlash(rel), l.Line, l.Column))
	}
	return out
}

func TestLocatePaths(t *testing.T) {
	dir := writeBundle(t, map[string]string{"databricks.yml": `bundle:
  name: one
sync:
  paths:
    - a
    - b
variables:
  v:
    default:
      nested: 1
resources:
  jobs:
    my.job:
      name: n
      tags:
        team: x
      tasks:
        - task_key: t0
        - task_key: t1
          notebook_task:
            notebook_path: ./nb
`})
	_, meta, diags := LoadAt(t.Context(), dir, StageLoad, Inputs{})
	require.NotNil(t, meta, "%v", diags)
	for path, want := range map[string][]string{
		"bundle":                             {"databricks.yml:2:3"},
		"bundle.name":                        {"databricks.yml:2:9"},
		"sync.paths":                         {"databricks.yml:5:5"},
		"sync.paths[1]":                      {"databricks.yml:6:7"},
		"resources.jobs":                     {"databricks.yml:13:5"},
		"resources.jobs['my.job']":           {"databricks.yml:14:7"},
		"resources.jobs['my.job'].name":      {"databricks.yml:14:13"},
		"resources.jobs['my.job'].tags.team": {"databricks.yml:16:15"},
		"resources.jobs['my.job'].tasks":     {"databricks.yml:18:9"},
		"resources.jobs['my.job'].tasks[1]":  {"databricks.yml:19:11"},
		"resources.jobs['my.job'].tasks[1].notebook_task.notebook_path": {"databricks.yml:21:28"},
		// what is inside a value of type any is at the place of the field
		"variables.v.default.nested": {"databricks.yml:10:7"},
		// a value no file wrote, and paths that lead nowhere
		"bundle.target":                     nil,
		"workspace.host":                    nil,
		"resources.jobs.other":              nil,
		"resources.jobs['my.job'].tasks[2]": nil,
		"resources.jobs['my.job'].nope":     nil,
		"sync.paths[2]":                     nil,
	} {
		assert.Equal(t, want, places(t, meta, dir, path), path)
	}
	// the path of a diagnostic, as the engine builds it
	node := structpath.NewPath(nil, "resources", "jobs", "my.job", "tasks", 0, "task_key")
	assert.Equal(t, []diag.Location{{File: filepath.Join(dir, "databricks.yml"), Line: 18, Column: 21}}, meta.Locate(node))
}

// A value that several files write has all their places: an object, a list or a map is reported
// where it was first written, a scalar where it was last written, as the old merge keeps them.
func TestLocateSeveralFiles(t *testing.T) {
	dir := writeBundle(t, map[string]string{
		"databricks.yml": `bundle:
  name: one
include:
  - a.yml
  - b.yml
variables:
  v:
    default: root
`,
		"a.yml": `resources:
  jobs:
    j:
      name: from a
      tasks:
        - task_key: t
          timeout_seconds: 1
variables:
  v:
    default: from a
`,
		"b.yml": `resources:
  jobs:
    j:
      name: from b
      tasks:
        - task_key: t
          timeout_seconds: 2
    only_b:
      name: b
variables:
  v:
    default:
`,
	})
	_, meta, diags := LoadAt(t.Context(), dir, StageLoad, Inputs{})
	require.NotNil(t, meta, "%v", diags)
	for path, want := range map[string][]string{
		"resources":              {"a.yml:2:3", "b.yml:2:3"},
		"resources.jobs.j":       {"a.yml:4:7", "b.yml:4:7"},
		"resources.jobs.j.name":  {"b.yml:4:13", "a.yml:4:13"},
		"resources.jobs.j.tasks": {"a.yml:6:9", "b.yml:6:9"},
		// the elements of a keyed list are merged by the initialize phase
		"resources.jobs.j.tasks[0]":                 {"a.yml:6:11"},
		"resources.jobs.j.tasks[1].timeout_seconds": {"b.yml:7:28"},
		"resources.jobs.only_b":                     {"b.yml:9:7"},
		// a later null keeps the value and is one more place of it
		"variables.v.default": {"a.yml:10:14", "databricks.yml:8:14", "b.yml:12:13"},
		"bundle.name":         {"databricks.yml:2:9"},
	} {
		assert.Equal(t, want, places(t, meta, dir, path), path)
	}
}

// The elements of a keyed list that have the same key are one element after the initialize phase,
// with the places of both.
func TestLocateKeyedElementOfATarget(t *testing.T) {
	dir := writeBundle(t, map[string]string{
		"databricks.yml": `bundle:
  name: b
resources:
  jobs:
    j:
      tasks:
        - task_key: t
          timeout_seconds: 1
targets:
  dev:
    resources:
      jobs:
        j:
          tasks:
            - task_key: t
              timeout_seconds: 2
`,
	})
	_, meta, diags := LoadAt(t.Context(), dir, StageInit, Inputs{Target: "dev", User: testUser})
	require.NotNil(t, meta, "%v", diags)
	for path, want := range map[string][]string{
		"resources.jobs.j.tasks[0]":                 {"databricks.yml:7:11", "databricks.yml:15:15"},
		"resources.jobs.j.tasks[0].timeout_seconds": {"databricks.yml:16:32", "databricks.yml:8:28"},
	} {
		assert.Equal(t, want, places(t, meta, dir, path), path)
	}
}

// The override of a target is one more place: acceptance/bundle/validate/terraform-config-deprecated
// prints the two places of bundle.terraform, the root's first.
func TestLocateTargetOverride(t *testing.T) {
	dir := writeBundle(t, map[string]string{"databricks.yml": `bundle:
  name: one
  terraform:
    exec_path: /a
workspace:
  root_path: /Workspace/root
targets:
  dev:
    default: true
    bundle:
      terraform:
        exec_path: /b
    workspace:
      root_path: /Workspace/dev
`})
	_, meta, diags := LoadAt(t.Context(), dir, StageTarget, Inputs{})
	require.NotNil(t, meta, "%v", diags)
	assert.Equal(t, []string{"databricks.yml:4:5", "databricks.yml:12:9"}, places(t, meta, dir, "bundle.terraform"))
	assert.Equal(t, []string{"databricks.yml:12:20", "databricks.yml:4:16"}, places(t, meta, dir, "bundle.terraform.exec_path"))
	assert.Equal(t, []string{"databricks.yml:14:18", "databricks.yml:6:14"}, places(t, meta, dir, "workspace.root_path"))
}

// A bundle whose values are each written once keeps no table of other places.
func TestLocateNoTableForValuesWrittenOnce(t *testing.T) {
	_, meta, _ := LoadAt(t.Context(), filepath.Join("..", "testdata", "01_basic"), StageInit, Inputs{User: testUser})
	require.NotNil(t, meta)
	assert.Nil(t, meta.more)
}
