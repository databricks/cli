package config

import (
	"bytes"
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

// parseForMerge parses and rewrites the file like LoadFromBytes, or returns nil.
func parseForMerge(t *testing.T, path string) *structvar.YAMLDocument {
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	node, err := structvar.ParseYAML(bytes.NewReader(raw))
	if err != nil || structvar.ValidateYAMLNode(path, node) != nil || scalarTargetsError(path, node).HasError() {
		return nil
	}
	node, err = rewriteShorthands(node)
	if err != nil {
		return nil
	}
	return &structvar.YAMLDocument{File: path, Node: node}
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

// mergeOneByOne is the reference: each document decoded on its own and merged.
func mergeOneByOne(base *Root, docs []structvar.YAMLDocument) (*Root, []diag.Diagnostics, error) {
	var diags []diag.Diagnostics
	var roots []*Root
	for _, doc := range docs {
		r, d, err := LoadFromNode(doc.File, doc.Node, nil)
		diags = append(diags, d)
		if err != nil {
			return nil, diags, err
		}
		roots = append(roots, r)
	}
	return base, diags, base.Merge(roots...)
}

func loadBase(t *testing.T, doc structvar.YAMLDocument) *Root {
	r, _, err := LoadFromNode(doc.File, doc.Node, nil)
	if err != nil {
		return nil
	}
	var base Root
	require.NoError(t, base.Merge(r))
	return &base
}

func checkParity(t *testing.T, docs []structvar.YAMLDocument) {
	want := loadBase(t, docs[0])
	got := loadBase(t, docs[0])
	if want == nil {
		return
	}
	want, wantDiags, wantErr := mergeOneByOne(want, docs[1:])
	sv := got.vars()
	gotDiags, gotErr := sv.MergeYAML(docs[1:])
	got.store(sv)
	if wantErr != nil {
		assert.EqualError(t, gotErr, wantErr.Error())
		return
	}
	require.NoError(t, gotErr)
	assert.Equal(t, diagsDump(wantDiags), diagsDump(gotDiags))
	assert.Equal(t, want.refs, got.refs)
	assert.Equal(t, locationsDump(want.locations), locationsDump(got.locations))
	w, g := *want, *got
	w.refs, w.locations, g.refs, g.locations = nil, nil, nil, nil
	if !reflect.DeepEqual(w, g) {
		assert.Equal(t, w, g)
	}
}

// TestMergeYAMLParity merges the YAML files of every acceptance test bundle with
// MergeYAML and one by one, in both orders, and expects the same result.
func TestMergeYAMLParity(t *testing.T) {
	root := "../../acceptance/bundle"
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
		var docs []structvar.YAMLDocument
		first := parseForMerge(t, filepath.Join(dir, "databricks.yml"))
		if first == nil {
			continue
		}
		docs = append(docs, *first)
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
			if doc := parseForMerge(t, path); doc != nil {
				docs = append(docs, *doc)
			}
			return nil
		})
		if len(docs) < 2 {
			continue
		}
		n++
		t.Run(dir, func(t *testing.T) {
			checkParity(t, docs)
			reversed := slices.Clone(docs[1:])
			slices.Reverse(reversed)
			checkParity(t, append([]structvar.YAMLDocument{docs[0]}, reversed...))
			// Every document merged into the root a second time overlaps everything.
			checkParity(t, append(slices.Clone(docs), docs...))
		})
	}
	t.Logf("%d bundles", n)
}

// TestMergeYAMLParityCases merges files that set the same values in different ways.
func TestMergeYAMLParityCases(t *testing.T) {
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
		"zeros":           {"resources:\n  jobs:\n    a:\n      max_concurrent_runs: 0\n      tags: null\n      queue:\n        enabled: false\n"},
	}
	for name, files := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			var docs []structvar.YAMLDocument
			for i, content := range append([]string{root}, files...) {
				path := filepath.Join(dir, fmt.Sprintf("f%d.yml", i))
				require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
				doc := parseForMerge(t, path)
				require.NotNil(t, doc)
				docs = append(docs, *doc)
			}
			checkParity(t, docs)
			checkParity(t, append(slices.Clone(docs), docs...))
		})
	}
}
