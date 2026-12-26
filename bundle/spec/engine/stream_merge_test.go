package engine

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/databricks/cli/libs/diag"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The check of a file reports what the decoder reports when it decodes the file: a value is reported
// by the one or by the other, so a warning the check misses is lost, and one it adds is new. Every
// YAML and JSON file of the acceptance tests and of the test bundles is checked and decoded.
func TestCheckMatchesDecoder(t *testing.T) {
	compared, warnings := 0, 0
	for _, top := range []string{"../../../acceptance", "../testdata"} {
		err := filepath.WalkDir(top, func(p string, e fs.DirEntry, err error) error {
			if err != nil || e.IsDir() || !slices.Contains([]string{".yml", ".yaml", ".json"}, filepath.Ext(p)) {
				return err
			}
			// a file that is not YAML is not decoded
			s, _ := readStream(p)
			checked, _ := readStream(p)
			if s == nil || checked == nil {
				return nil
			}
			_, _, d := decodeStream(&Meta{Files: []string{""}, Refs: []string{""}}, p, s)
			c := newCheck([]string{"", p}, 1, checked)
			c.check()
			want, err := json.Marshal(d.diags)
			require.NoError(t, err)
			got, err := json.Marshal(c.diags)
			require.NoError(t, err)
			assert.Equal(t, string(want), string(got), p)
			compared++
			warnings += len(d.diags)
			return nil
		})
		require.NoError(t, err)
	}
	t.Logf("%d files compared, %d warnings", compared, warnings)
	assert.Greater(t, compared, 2000)
	assert.Greater(t, warnings, 500)
}

// loadedJSON is the tree of the bundle after the load, as JSON, and its warnings.
func loadedJSON(t *testing.T, files map[string]string) (map[string]any, []string, *Meta, string) {
	dir := writeBundle(t, files)
	cfg, meta, diags := LoadAt(t.Context(), dir, StageLoad, Inputs{})
	var summaries []string
	for _, d := range diags {
		summaries = append(summaries, d.Summary)
	}
	if cfg == nil {
		return nil, summaries, nil, dir
	}
	raw, err := json.Marshal(cfg)
	require.NoError(t, err)
	var out map[string]any
	require.NoError(t, json.Unmarshal(raw, &out))
	return out, summaries, meta, dir
}

// at is the value at a dotted path of a tree of JSON.
func at(tree map[string]any, path string) any {
	var v any = tree
	for k := range strings.SplitSeq(path, ".") {
		m, ok := v.(map[string]any)
		if !ok {
			return nil
		}
		v = m[k]
	}
	return v
}

func TestMergeFilesOnTheStream(t *testing.T) {
	tree, warns, meta, dir := loadedJSON(t, map[string]string{
		"databricks.yml": `bundle:
  name: root
  cluster_id: [not, a, string]
include:
  - a.yml
  - b.yml
variables:
  complex:
    default:
      keep: 1
      over: root
      list: [1]
  only_null:
    description: d
    default:
sync:
  paths: [x, y]
resources:
  jobs:
    j:
      name: root
      tags:
        a: root
        b: root
      tasks:
        - task_key: t
`,
		"a.yml": `bundle:
  name:
  cluster_id: from-a
variables:
  complex:
    default:
      over: a
      list: [2]
      added: true
sync:
  paths: [y, z]
resources:
  jobs:
    j:
      name: 7
      tags:
        b: a
      tasks:
        - task_key: t
          timeout_seconds: 1
      unknown_here: 1
`,
		"b.yml": `bundle:
  cluster_id: {wrong: kind}
resources:
  jobs:
    j:
      max_concurrent_runs: many
      tags:
    k:
      name: only b
`,
	})
	require.NotNil(t, tree, "%v", warns)
	// a null changes nothing, a value of the wrong kind does not take part, the last scalar wins
	assert.Equal(t, "root", at(tree, "bundle.name"))
	assert.Equal(t, "from-a", at(tree, "bundle.cluster_id"))
	assert.Equal(t, "7", at(tree, "resources.jobs.j.name"))
	assert.Nil(t, at(tree, "resources.jobs.j.max_concurrent_runs"))
	assert.Equal(t, "only b", at(tree, "resources.jobs.k.name"))
	// maps are merged per key, also below a value of type any; lists are joined
	assert.Equal(t, map[string]any{"a": "root", "b": "a"}, at(tree, "resources.jobs.j.tags"))
	assert.Equal(t, map[string]any{"keep": 1.0, "over": "a", "list": []any{1.0, 2.0}, "added": true}, at(tree, "variables.complex.default"))
	assert.Nil(t, at(tree, "variables.only_null.default"))
	// an element written in two files is there twice (libs/dyn/merge/merge.go:103-114); the elements of a
	// keyed list wait for the initialize phase
	assert.Equal(t, []any{"x", "y", "y", "z"}, at(tree, "sync.paths"))
	assert.Len(t, at(tree, "resources.jobs.j.tasks"), 2)
	// every file is checked on its own
	assert.ElementsMatch(t, []string{
		"expected string, found sequence",
		"expected a string value, found null",
		"unknown field: unknown_here",
		"expected string, found map",
		`cannot parse "many" as an integer`,
		// the files are merged, and then a resource that more than one file defines is refused
		"multiple resources or scripts have been defined with the same key: j",
	}, warns)
	// the places of a value several files wrote
	assert.Equal(t, []string{"a.yml:15:13", "databricks.yml:21:13"}, places(t, meta, dir, "resources.jobs.j.name"))
	assert.Equal(t, []string{"databricks.yml:23:9", "a.yml:17:9", "b.yml:7:12"}, places(t, meta, dir, "resources.jobs.j.tags"))
	assert.Equal(t, []string{"databricks.yml:2:9", "a.yml:2:8"}, places(t, meta, dir, "bundle.name"))
}

func TestMergeKindMismatchEndsTheLoad(t *testing.T) {
	for name, tc := range map[string]struct{ root, inc, want string }{
		"map with string":    {"variables:\n  v:\n    default: {a: 1}\n", "variables:\n  v:\n    default: text\n", "cannot merge map with string"},
		"int with string":    {"variables:\n  v:\n    default: 1\n", "variables:\n  v:\n    default: text\n", "cannot merge int with string"},
		"sequence with map":  {"variables:\n  v:\n    default: [1]\n", "variables:\n  v:\n    default: {a: 1}\n", "cannot merge sequence with map"},
		"map with reference": {"resources:\n  jobs:\n    j:\n      name: x\n", "resources:\n  jobs: ${var.jobs}\n", "cannot merge map with string"},
	} {
		t.Run(name, func(t *testing.T) {
			tree, diags, _, _ := loadedJSON(t, map[string]string{
				"databricks.yml": "bundle:\n  name: b\ninclude: [inc.yml]\n" + tc.root,
				"inc.yml":        tc.inc,
			})
			assert.Nil(t, tree)
			assert.Equal(t, []string{tc.want}, diags)
		})
	}
}

// An alias and a YAML merge key are written out by the merge, in the file that has them, before
// its values meet the other files'.
func TestMergeFilesWithAnchors(t *testing.T) {
	tree, warns, _, _ := loadedJSON(t, map[string]string{
		"databricks.yml": `bundle:
  name: b
include: [inc.yml]
resources:
  jobs:
    base: &base
      name: base
      tags: &tags
        team: data
      max_concurrent_runs: 2
    other:
      <<: *base
      name: other
targets:
  dev:
    variables:
      short: 1
      full:
        default: 2
`,
		"inc.yml": `resources:
  jobs:
    other:
      tags:
        env: inc
    third:
      tags: *shared
      name: third
targets:
  dev:
    variables:
      short:
        description: from inc
`,
	})
	// inc.yml has an alias without an anchor: the file is not YAML
	assert.Nil(t, tree, "%v", warns)

	tree, warns, _, _ = loadedJSON(t, map[string]string{
		"databricks.yml": `bundle:
  name: b
include: [inc.yml]
resources:
  jobs:
    base: &base
      name: base
      tags: &tags
        team: data
      max_concurrent_runs: 2
    other:
      <<: *base
      name: other
    copy: *base
targets:
  dev:
    variables:
      short: 1
      full:
        default: 2
`,
		"inc.yml": `resources:
  jobs:
    other:
      tags:
        env: inc
    copy:
      max_concurrent_runs: 5
targets:
  dev:
    variables:
      full:
        default: 3
        description: from inc
`,
	})
	require.NotNil(t, tree, "%v", warns)
	// The merge is what the test reads; the load then refuses the jobs that two files define. The
	// anchor is named with them: an alias has the place of its anchor, so the second place of the
	// copy is one of the anchor's too.
	assert.ElementsMatch(t, []string{
		"multiple resources or scripts have been defined with the same key: base",
		"multiple resources or scripts have been defined with the same key: copy",
		"multiple resources or scripts have been defined with the same key: other",
	}, warns)
	assert.Equal(t, "other", at(tree, "resources.jobs.other.name"))
	assert.InDelta(t, 2.0, at(tree, "resources.jobs.other.max_concurrent_runs"), 0)
	assert.Equal(t, map[string]any{"team": "data", "env": "inc"}, at(tree, "resources.jobs.other.tags"))
	assert.Equal(t, map[string]any{"team": "data"}, at(tree, "resources.jobs.base.tags"))
	assert.Equal(t, "base", at(tree, "resources.jobs.copy.name"))
	assert.InDelta(t, 5.0, at(tree, "resources.jobs.copy.max_concurrent_runs"), 0)
	assert.InDelta(t, 1.0, at(tree, "targets.dev.variables.short.default"), 0)
	assert.InDelta(t, 3.0, at(tree, "targets.dev.variables.full.default"), 0)
	assert.Equal(t, "from inc", at(tree, "targets.dev.variables.full.description"))
}

// A zero written to a field that does not record it is absent once the files are merged: an
// included file's zero takes the earlier value away, a target's zero changes nothing. A field that
// records keeps its zero (spec §4, N7).
func TestWrittenZeros(t *testing.T) {
	dir := writeBundle(t, map[string]string{
		"databricks.yml": `bundle:
  name: b
  git:
    branch: main
include: [inc.yml]
workspace:
  root_path: /root
  file_path: /files
resources:
  jobs:
    j:
      max_concurrent_runs: 3
      timeout_seconds: 5
targets:
  t:
    bundle:
      git:
        branch: ""
    workspace:
      file_path: ""
    resources:
      jobs:
        j:
          timeout_seconds: 0
`,
		"inc.yml": `workspace:
  root_path: ""
presets:
  jobs_max_concurrent_runs: 0
`,
	})
	cfg, meta, diags := LoadAt(t.Context(), dir, StageTarget, Inputs{Target: "t"})
	require.NotNil(t, cfg, "%v", diags)
	assert.Empty(t, cfg.Workspace.RootPath)
	assert.Empty(t, places(t, meta, dir, "workspace.root_path"))
	assert.Equal(t, "/files", cfg.Workspace.FilePath)
	assert.Equal(t, "main", cfg.Bundle.Git.Branch)
	assert.Equal(t, 0, cfg.Presets.JobsMaxConcurrentRuns)
	j := cfg.Resources.Jobs["j"]
	assert.Equal(t, 3, j.MaxConcurrentRuns)
	assert.Equal(t, 0, j.TimeoutSeconds)
	assert.Contains(t, j.ForceSendFields, "TimeoutSeconds")
}

// A file may write workspace.current_user, with any of its keys: the struct embeds the SDK user
// through a pointer, and the rules read its fields without a test. The section a file wrote is the
// current user; the one of the effect is not copied over it.
func TestWrittenCurrentUser(t *testing.T) {
	dir := writeBundle(t, map[string]string{"databricks.yml": `bundle:
  name: b
workspace:
  host: https://acme.test
resources:
  jobs:
    j:
      name: job of ${workspace.current_user.userName}
targets:
  root_only: {}
  short:
    workspace:
      current_user:
        short_name: someone
  full:
    workspace:
      current_user:
        userName: other@example.com
        groups:
          - display: admins
`})
	for _, target := range []string{"root_only", "short", "full"} {
		cfg, _, diags := LoadAt(t.Context(), dir, StageInit, Inputs{Target: target, Command: "validate", Host: "https://acme.test", User: testUser})
		require.NotNil(t, cfg, "%s: %v", target, diags)
		require.NotNil(t, cfg.Workspace.CurrentUser, target)
		require.NotNil(t, cfg.Workspace.CurrentUser.User, target)
		want := map[string]string{"root_only": testUser.UserName, "short": "", "full": "other@example.com"}[target]
		assert.Equal(t, want, cfg.Workspace.CurrentUser.UserName, target)
	}
}

// The resources of a target are decoded when the target is selected. The warnings of the load are
// those of every target, as the old loader reported them: it normalized a file with all its targets.
func TestTargetResourcesAreDecodedForTheSelectedTarget(t *testing.T) {
	dir := t.TempDir()
	write := func(name, text string) {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644))
	}
	write("databricks.yml", `bundle: {name: b}
include: [more.yml]
resources: {jobs: {j: {name: root}}}
targets:
  dev:
    default: true
    resources: {jobs: {j: {name: dev, tasks: [{task_key: a}]}}}
  prod:
    resources: {jobs: {j: {name: [1], nope: 2}}}
`)
	write("more.yml", `targets:
  prod:
    resources: {jobs: {j: {tasks: [{task_key: a, wrong: 1}]}, k: {name: more}}}
  dev:
    resources: {jobs: {j: {tasks: [{task_key: b}]}}}
`)

	// the warnings the old loader gave for this bundle
	root := filepath.ToSlash(dir)
	want := []string{
		root + "/databricks.yml:000009:000034 expected string, found sequence at targets.prod.resources.jobs.j.name",
		root + "/databricks.yml:000009:000039 unknown field: nope at targets.prod.resources.jobs.j",
		root + "/more.yml:000003:000050 unknown field: wrong at targets.prod.resources.jobs.j.tasks[0]",
	}

	se, diags := Open(t.Context(), dir, OpenInputs{})
	require.Equal(t, want, diagTexts(plainDiags(diags)))
	cfg := se.Config()
	require.Nil(t, cfg.Targets["dev"].Resources)
	require.Nil(t, cfg.Targets["prod"].Resources)
	require.Empty(t, se.Select(SelectInputs{Target: "dev"}))
	j := se.Config().Resources.Jobs["j"]
	require.Equal(t, "dev", j.Name)
	require.Len(t, j.Tasks, 2)
	require.Nil(t, se.targets["prod"].Resources)

	// the tree of Result is whole
	se, _ = Open(t.Context(), dir, OpenInputs{})
	require.Equal(t, "more", se.Result().Config.Targets["prod"].Resources.Jobs["k"].Name)
	require.Len(t, se.Config().Targets["dev"].Resources.Jobs["j"].Tasks, 2)
}

// The warnings of a bundle with included files are those of the check of each file, file by file.
// Within a file they are in the order of the text; the check reports a value that an alias names
// where the alias is, so the order differs for such a value, and the bundles where it does are
// logged.
func TestLoadWarningsAreTheChecksOfTheFiles(t *testing.T) {
	var dirs []string
	for _, top := range []string{"../../../acceptance/bundle", "../testdata"} {
		err := filepath.WalkDir(top, func(p string, e fs.DirEntry, err error) error {
			if err == nil && e.IsDir() {
				dirs = append(dirs, p)
			}
			return err
		})
		require.NoError(t, err)
	}
	bundles, warnings := 0, 0
	for _, p := range dirs {
		want, ok := checkedFiles(p)
		l, err := loadFiles(p)
		if !ok || err != nil {
			continue
		}
		bundles++
		warnings += len(want)
		if !assert.Equal(t, diagTexts(want), diagTexts(l.diags), p) {
			continue
		}
		for i := range want {
			if want[i].Summary != l.diags[i].Summary || want[i].Locations[0] != l.diags[i].Locations[0] || want[i].Paths[0].String() != l.diags[i].Paths[0].String() {
				t.Logf("%s: the order of the warnings differs from the check's", p)
				break
			}
		}
	}
	t.Logf("%d bundles with included files, %d warnings", bundles, warnings)
	assert.Greater(t, bundles, 40)
}

// checkedFiles are the warnings of the check of each file of the bundle in dir, in the order of the
// load. It is false for a folder that is not a bundle with included files that can be read.
func checkedFiles(dir string) (diag.Diagnostics, bool) {
	rootPath, err := findRoot(dir)
	if err != nil {
		return nil, false
	}
	root, err := readStream(rootPath)
	if err != nil {
		return nil, false
	}
	paths := includeFiles(dir, includePatterns(root))
	files := append([]string{"", rootPath}, paths...)
	var out diag.Diagnostics
	for i, f := range files[1:] {
		s, err := readStream(f)
		if err != nil {
			return nil, false
		}
		c := newCheck(files, int32(i+1), s)
		c.check()
		out = append(out, c.diags...)
	}
	return out, len(paths) > 0
}
