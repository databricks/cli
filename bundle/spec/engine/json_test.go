package engine

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/variable"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// encodeAt loads the bundle of one file to stage and returns the JSON of its tree, compact.
func encodeAt(t *testing.T, text string, stage Stage) string {
	dir := writeBundle(t, map[string]string{"databricks.yml": text})
	cfg, meta, diags := LoadAt(t.Context(), dir, stage, Inputs{User: testUser})
	require.NotNil(t, cfg, "%v", diags)
	// the placeholder target of a bundle without targets is not what the tests are about
	cfg.Targets = nil
	buf, err := AppendJSON(nil, cfg, meta, false)
	require.NoError(t, err)
	return string(buf)
}

// The text of the encoder is the text encoding/json writes for the same tree as a map: the keys in
// order, the escaping, the numbers and the layout. Checked on every test bundle, compact and
// indented.
func TestJSONTextIsEncodingJSONs(t *testing.T) {
	entries, err := os.ReadDir(filepath.Join("..", "testdata"))
	require.NoError(t, err)
	for _, e := range entries {
		dir := filepath.Join("..", "testdata", e.Name())
		if _, err := findRoot(dir); err != nil {
			continue
		}
		for _, stage := range []Stage{StageLoad, StageInit} {
			cfg, meta, _ := LoadAt(t.Context(), dir, stage, Inputs{Host: "https://acme.test", User: testUser})
			if cfg == nil {
				continue
			}
			compact, err := AppendJSON(nil, cfg, meta, false)
			require.NoError(t, err, e.Name())
			var tree any
			require.NoError(t, json.Unmarshal(compact, &tree), "%s: %s", e.Name(), compact)
			want, err := json.Marshal(tree)
			require.NoError(t, err)
			require.Equal(t, string(want), string(compact), e.Name())

			indented, err := AppendJSON(nil, cfg, meta, true)
			require.NoError(t, err)
			want, err = json.MarshalIndent(tree, "", "  ")
			require.NoError(t, err)
			require.Equal(t, string(want), string(indented), e.Name())
		}
	}
}

func TestJSONScalars(t *testing.T) {
	cfg := &config.Root{Variables: map[string]*variable.Variable{"v": {Default: map[string]any{
		"text":  "a<b>&\"\\\n\t\x01 é\xff",
		"float": []any{1.5, 1e21, 1e-7, float64(3), math.Copysign(0, -1)},
		"int":   []any{int64(-7), 0, json.Number("12")},
		"other": []any{true, nil, []string{"x"}, map[string]string{"k": "v"}},
	}}}}
	got, err := AppendJSON(nil, cfg, nil, false)
	require.NoError(t, err)
	want, err := json.Marshal(map[string]any{"variables": map[string]any{"v": map[string]any{"default": cfg.Variables["v"].Default}}})
	require.NoError(t, err)
	assert.Equal(t, string(want), string(got))

	cfg.Variables["v"].Default = struct{}{}
	_, err = AppendJSON(nil, cfg, nil, false)
	assert.ErrorContains(t, err, "struct {}")
}

func TestJSONWrittenZeros(t *testing.T) {
	got := encodeAt(t, `
bundle:
  name: ""
  git:
    branch: ""
presets:
  name_prefix: ""
  jobs_max_concurrent_runs: 0
resources:
  jobs:
    a:
      name: ""
      max_concurrent_runs: 0
      tags: {}
      tasks: []
`, StageLoad)
	// bundle.name has no omitempty; the presets and the job list the zeros they send; the empty
	// branch of bundle.git, an omitempty field of a struct without such a list, is not kept
	assert.JSONEq(t, `{
		"bundle": {"name": "", "git": {}},
		"presets": {"name_prefix": "", "jobs_max_concurrent_runs": 0},
		"resources": {"jobs": {"a": {"name": "", "max_concurrent_runs": 0, "tags": {}, "tasks": []}}}
	}`, got)
}

func TestJSONNulls(t *testing.T) {
	got := encodeAt(t, `
bundle:
  name: n
  git:
experimental:
sync:
  paths:
resources:
  pipelines:
    gone:
  jobs:
    a:
      name:
      tasks:
      schedule:
      queue:
      tags:
`, StageLoad)
	// a null block of a struct held by value is null, and one behind a pointer with omitempty
	// (experimental) is left out, as a null list of sync is; a job lists what it sends, so its
	// nulls are kept: a string as "", the rest as null
	assert.JSONEq(t, `{
		"bundle": {"name": "n", "git": null},
		"sync": {},
		"resources": {
			"pipelines": {"gone": null},
			"jobs": {"a": {"name": "", "tasks": null, "schedule": null, "queue": null, "tags": null}}
		}
	}`, got)
}

func TestJSONPendingReferences(t *testing.T) {
	text := `
bundle:
  name: n
variables:
  runs:
    default: 3
resources:
  jobs:
    a:
      name: ${var.runs}
      max_concurrent_runs: ${var.runs}
      timeout_seconds: ${resources.jobs.b.max_concurrent_runs}
      queue: ${resources.jobs.b.queue}
      tasks: ${resources.jobs.b.tasks}
      tags: ${resources.jobs.b.tags}
    b:
      max_concurrent_runs: 1
`
	// as written, every reference is text: in a string field it is the value, in the others the
	// typed tree holds a zero and the meta the text
	assert.JSONEq(t, `{
		"bundle": {"name": "n"},
		"variables": {"runs": {"default": 3}},
		"resources": {"jobs": {
			"a": {
				"name": "${var.runs}",
				"max_concurrent_runs": "${var.runs}",
				"timeout_seconds": "${resources.jobs.b.max_concurrent_runs}",
				"queue": "${resources.jobs.b.queue}",
				"tasks": "${resources.jobs.b.tasks}",
				"tags": "${resources.jobs.b.tags}"
			},
			"b": {"max_concurrent_runs": 1}
		}}
	}`, encodeAt(t, text, StageLoad))

	// after the rules the variable is resolved to a number, and the references to resources stay
	var tree struct {
		Resources struct {
			Jobs map[string]map[string]any `json:"jobs"`
		} `json:"resources"`
	}
	require.NoError(t, json.Unmarshal([]byte(encodeAt(t, text, StageInit)), &tree))
	a := tree.Resources.Jobs["a"]
	assert.Equal(t, "3", a["name"])
	assert.EqualValues(t, 3, a["max_concurrent_runs"])
	assert.Equal(t, "${resources.jobs.b.max_concurrent_runs}", a["timeout_seconds"])
	assert.Equal(t, "${resources.jobs.b.tasks}", a["tasks"])
	assert.Equal(t, "${resources.jobs.b.tags}", a["tags"])
}

// A value that is not zero is written whatever the meta says: a caller writes typed fields between
// the stages of a session, with no meta.
func TestJSONValueWithoutMeta(t *testing.T) {
	enabled := false
	cfg := &config.Root{Bundle: config.Bundle{Name: "n", Force: true}}
	cfg.Workspace.Profile = "p"
	cfg.Presets.PipelinesDevelopment = &enabled
	got, err := AppendJSON(nil, cfg, nil, false)
	require.NoError(t, err)
	assert.JSONEq(t, `{"bundle": {"name": "n", "force": true}, "workspace": {"profile": "p"}, "presets": {"pipelines_development": false}}`, string(got))
}
