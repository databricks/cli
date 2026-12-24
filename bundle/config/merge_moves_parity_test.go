package config

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structvar"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// loadable reports whether the file loads without an error.
func loadable(t *testing.T, path string) bool {
	_, diags := Load(path)
	return !diags.HasError()
}

func dumpLocations(l *structvar.Locations, prefix string, out *[]string) {
	if l == nil {
		return
	}
	if len(l.Get()) > 0 || len(l.KeyLocations()) > 0 {
		*out = append(*out, fmt.Sprintf("%s %v key=%v", prefix, l.Get(), l.KeyLocations()))
	}
	for k, c := range l.KeyItems() {
		dumpLocations(c, prefix+"."+k, out)
	}
	for i, c := range l.Elems() {
		dumpLocations(c, fmt.Sprintf("%s[%d]", prefix, i), out)
	}
}

func locationsDump(l *structvar.Locations) []string {
	var out []string
	dumpLocations(l, "", &out)
	slices.Sort(out)
	return out
}

func diagsDump(docs []diag.Diagnostics) []string {
	var out []string
	for i, ds := range docs {
		for _, d := range ds {
			out = append(out, fmt.Sprintf("%d %v %s %s %v %v", i, d.Severity, d.Summary, d.Detail, d.Locations, d.Paths))
		}
	}
	return out
}

// loadAll loads each file on its own, like Load (or LoadToMerge with toMerge).
func loadAll(t *testing.T, paths []string, toMerge bool) ([]*Root, []diag.Diagnostics) {
	var roots []*Root
	var diags []diag.Diagnostics
	for _, path := range paths {
		raw, err := os.ReadFile(path)
		require.NoError(t, err)
		r, d := loadFromBytes(path, raw, toMerge)
		require.False(t, d.HasError(), path)
		roots = append(roots, r)
		diags = append(diags, d)
	}
	return roots, diags
}

// sortForceSendFields sorts every ForceSendFields in v: a moved value keeps the order
// the fields were written in, decoding a view lists them in declaration order, and the
// order is not observable.
func sortForceSendFields(v reflect.Value) {
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		if !v.IsNil() {
			sortForceSendFields(v.Elem())
		}
	case reflect.Struct:
		for i := range v.NumField() {
			f := v.Field(i)
			if v.Type().Field(i).Name == "ForceSendFields" && f.CanSet() {
				slices.Sort(f.Interface().([]string))
				continue
			}
			if v.Type().Field(i).IsExported() {
				sortForceSendFields(f)
			}
		}
	case reflect.Map:
		for _, k := range v.MapKeys() {
			sortForceSendFields(v.MapIndex(k))
		}
	case reflect.Slice:
		for i := range v.Len() {
			sortForceSendFields(v.Index(i))
		}
	default:
	}
}

// checkParity merges the documents decoded on their own with Root.Merge, which moves
// values, and by decoding the views again, as before, and expects the same result.
func checkParity(t *testing.T, docs []string) {
	wantRoots, wantDiags := loadAll(t, docs, false)
	gotRoots, gotDiags := loadAll(t, docs, true)
	assert.Equal(t, diagsDump(wantDiags), diagsDump(gotDiags))
	var want, got Root
	var wantErr error
	for _, r := range wantRoots {
		if wantErr = want.MergeAt(nil, r.View().WrittenAll()); wantErr != nil {
			break
		}
	}
	gotErr := got.Merge(gotRoots...)
	if wantErr != nil {
		assert.EqualError(t, gotErr, wantErr.Error())
		return
	}
	require.NoError(t, gotErr)
	assert.Equal(t, want.refs, got.refs)
	assert.Equal(t, locationsDump(want.locations), locationsDump(got.locations))
	w, g := want, got
	w.refs, w.locations, g.refs, g.locations = nil, nil, nil, nil
	sortForceSendFields(reflect.ValueOf(&w))
	sortForceSendFields(reflect.ValueOf(&g))
	if !reflect.DeepEqual(w, g) {
		assert.Equal(t, w, g)
	}
}

// TestMergeMovesParity merges the YAML files of every acceptance test bundle, single-file
// ones included (the root file is merged into an empty configuration too), with
// Root.Merge of roots loaded to merge and with Merge of each root's WrittenAll view, in
// three orders (as listed, with the included files reversed, and every file twice), and
// expects the same result.
func TestMergeMovesParity(t *testing.T) {
	root := "../../acceptance"
	var dirs []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err == nil && d.Name() == "databricks.yml" {
			dirs = append(dirs, filepath.Dir(path))
		}
		return err
	})
	require.NoError(t, err)
	n := 0
	for _, dir := range dirs {
		var docs []string
		first := filepath.Join(dir, "databricks.yml")
		if !loadable(t, first) {
			continue
		}
		docs = append(docs, first)
		_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || path == filepath.Join(dir, "databricks.yml") {
				return err
			}
			if strings.HasPrefix(d.Name(), "out.") || strings.HasPrefix(d.Name(), "output") {
				return nil
			}
			if ext := filepath.Ext(path); ext != ".yml" && ext != ".yaml" {
				return nil
			}
			if loadable(t, path) {
				docs = append(docs, path)
			}
			return nil
		})
		n++
		t.Run(dir, func(t *testing.T) {
			checkParity(t, docs)
			reversed := slices.Clone(docs[1:])
			slices.Reverse(reversed)
			checkParity(t, append([]string{docs[0]}, reversed...))
			// Every document merged into the root a second time overlaps everything.
			checkParity(t, append(slices.Clone(docs), docs...))
		})
	}
	t.Logf("%d bundles", n)
}

// TestMergeMovesParityCases merges files that set the same values in different ways.
func TestMergeMovesParityCases(t *testing.T) {
	root := `bundle:
  name: base
  git:
    branch: main
workspace:
  root_path: /base
variables:
  n:
    default: 1
  c:
    type: complex
    default: {a: 1}
resources:
  jobs:
    a: &job
      name: a
      max_concurrent_runs: ${var.n}
      tags: {x: "1"}
      tasks:
        - task_key: t1
    nulljob:
permissions:
  - level: CAN_VIEW
    user_name: u
`
	cases := map[string][]string{
		"scalars":         {"bundle:\n  name: other\n  git:\n    branch: \"\"\nworkspace:\n  root_path: \"\"\n"},
		"nulls":           {"resources:\n", "resources: null\nbundle:\n", "resources:\n  jobs:\n    a:\n    nulljob:\n      name: n\n"},
		"conflict":        {"resources:\n  jobs:\n    a:\n      max_concurrent_runs: 3\n"},
		"map over string": {"resources: x\n"},
		"string over map": {"bundle: {name: 5}\n", "variables:\n  c:\n    default: [1, 2]\n"},
		"dropped":         {"resources:\n  jobs:\n    a:\n      timeout_seconds: abc\n      max_concurrent_runs: [1]\n      name: {x: 1}\n"},
		"unknown fields":  {"resources:\n  jobs:\n    b:\n      zzz: 1\n      name: b\n      aaa: 2\nbundle:\n  yyy: 1\n", "bundle:\n  xxx: 1\nresources:\n  jobs:\n    b:\n      bbb: 1\n"},
		"anchors":         {"x-common: &c\n  name: common\n  tags: {y: \"2\"}\nresources:\n  jobs:\n    a:\n      <<: *c\n    d:\n      <<: *c\n      name: d\n"},
		"sequences":       {"permissions:\n  - level: CAN_MANAGE\n    group_name: g\ninclude:\n  - other.yml\nresources:\n  jobs:\n    a:\n      tasks:\n        - task_key: t2\n"},
		"empty":           {"", "# only a comment\n", "{}\n"},
		"empty maps":      {"resources:\n  jobs:\n    a:\n      tags: {}\n      tasks: []\n", "resources:\n  jobs:\n    a:\n      tags: {}\n"},
		"targets":         {"targets:\n  dev:\n    variables:\n      n: 2\n    resources:\n      jobs:\n        a:\n          name: dev\n", "targets:\n  dev:\n    mode: development\n    variables:\n      c:\n        a: 2\n  prod:\n"},
		"zeros": {
			"resources:\n  jobs:\n    a:\n      timeout_seconds: 0\n      tags: null\n      queue:\n        enabled: false\n",
			"resources:\n  jobs:\n    e:\n      timeout_seconds: 0\n      max_concurrent_runs: 0\n      tags: null\n      run_as:\n      queue:\n        enabled: false\n",
		},
	}
	for name, files := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			var docs []string
			for i, content := range append([]string{root}, files...) {
				path := filepath.Join(dir, fmt.Sprintf("f%d.yml", i))
				require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
				require.True(t, loadable(t, path))
				docs = append(docs, path)
			}
			checkParity(t, docs)
			checkParity(t, append(slices.Clone(docs), docs...))
		})
	}
}
