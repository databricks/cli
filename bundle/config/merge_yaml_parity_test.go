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
