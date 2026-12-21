package engine

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/spec/yamlevent"
	"github.com/databricks/cli/libs/diag"
	"github.com/stretchr/testify/require"
)

// FuzzDecode decodes any input that reads as YAML: the decoder walks the events by index and follows
// aliases, so an input must never take it out of the stream. The input is also loaded the way a
// bundle is, merged as events and decoded from the merged events: alone, with itself as a second and
// a third file, so every value has several definitions, and with another file before and after it.
// The warnings of the load must be those of the check of each file. The seeds are the files of the
// spec's test bundles and a few values of the wrong kind.
func FuzzDecode(f *testing.F) {
	err := filepath.WalkDir(filepath.Join("..", "testdata"), func(p string, d fs.DirEntry, err error) error {
		if ext := strings.ToLower(filepath.Ext(p)); err == nil && (ext == ".yml" || ext == ".yaml") {
			src, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			f.Add(src)
		}
		return err
	})
	require.NoError(f, err)
	for _, src := range []string{
		"bundle: [1, 2]\nresources: x\ntargets:\n  a: 1\n  b: [x]\n  c: {variables: {v: 1, w: [1], x: {default: 1}, y: {a: 1}, z: null}}\n",
		"a: &x {k: v}\nresources: {jobs: {j: {<<: *x, tasks: [*x, {task_key: *x}]}}}\ntargets: {t: {variables: {v: *x}}}\n",
		"resources: {jobs: {j: {tasks: [{for_each_task: {task: {for_each_task: {task: {task_key: 1}}}}}]}}}\n",
		"variables: {v: {default: [1, {a: [true, null, 1.5, ${x}]}]}}\nbundle: {name: ${var.v}, git: ${x}}\n",
		"resources:\n  jobs:\n    j:\n      max_concurrent_runs: ${var.n}\n      tags: [1]\n      tasks: {a: 1}\n      name: [x]\n",
		"resources:\n jobs:\n  : tags:\n        :\n        :",
		"? [a]\n: 1\n",
		"1: 2\n~: 3\n",
		"[1, 2]\n",
		"x\n",
	} {
		f.Add([]byte(src))
	}
	f.Fuzz(func(t *testing.T, src []byte) {
		s, err := yamlevent.Read("f.yml", src)
		if err != nil {
			return
		}
		_, _, d := decodeStream(&Meta{Files: []string{""}, Refs: []string{""}}, "f.yml", s)
		for _, srcs := range [][][]byte{{src}, {src, src}, {src, src, src}, {src, []byte(fuzzOther)}, {[]byte(fuzzOther), src}} {
			n := len(srcs)
			l := &loaded{cfg: &config.Root{}, meta: &Meta{Files: []string{"", "f.yml", "g.yml", "h.yml"}[:n+1], Refs: []string{""}, Root: &RootMeta{}}}
			var files []*sdec
			var want diag.Diagnostics
			for i, src := range srcs {
				s, err := yamlevent.Read(l.meta.Files[i+1], src)
				require.NoError(t, err)
				c := newCheck(l.meta.Files, int32(i+1), s)
				c.check()
				want = append(want, c.diags...)
				c.diags, c.mute = nil, true
				files = append(files, c)
			}
			if n == 1 {
				require.Equal(t, d.diags, want)
			}
			if l.decodeMerged(files) != nil {
				continue
			}
			// The warnings of the load are those of the check of each file, file by file, in the
			// order of the text within a file.
			require.Equal(t, diagTexts(sortByPlace(l.meta.Files, want)), diagTexts(l.diags))
		}
	})
}

// fuzzOther is a file the fuzzed input is merged with, before it and after it: the values of the
// two meet as maps, lists, scalars and nulls, with and without an alias.
const fuzzOther = `a: &x {k: v, name: 1}
b: &l [1, {task_key: a, zzz: 1}]
bundle: {name: n, name: m, git: {branch: [1]}, unknown: 1}
variables: {v: {default: 1}, w: 2, v: {description: 3}}
sync: {include: [a, 1, null], exclude: *l, paths: null}
resources:
  jobs:
    j: {<<: *x, tasks: *l, tags: {a: 1, a: 2, b: null}, max_concurrent_runs: x, queue: null}
    k: *x
    j: {tasks: [{task_key: b, new_cluster: {num_workers: 1.5, spark_conf: {a: 1, a: 2}}}], parameters: [1]}
  pipelines: {p: {libraries: [1, {notebook: {path: 1, x: 2}}], configuration: {a: null}}}
targets:
  t: {resources: {jobs: {j: {name: 1, nope: 2, tasks: [{task_key: a, nope: 1}]}}}, variables: {v: 5, w: {default: 1, x: 2}}}
  t: {default: yes, mode: 1}
`

// diagTexts are the diagnostics as text, sorted: a value an alias names is reported once for each
// path it is read at, all at one place, in an order the load does not fix.
func diagTexts(diags diag.Diagnostics) []string {
	out := make([]string, len(diags))
	for i, d := range diags {
		l := d.Locations[0]
		out[i] = fmt.Sprintf("%s:%06d:%06d %s at %s", l.File, l.Line, l.Column, d.Summary, d.Paths[0].String())
	}
	slices.Sort(out)
	return out
}

// withFile is the diagnostics with every location in file.
func withFile(diags diag.Diagnostics, file string) diag.Diagnostics {
	var out diag.Diagnostics
	for _, d := range diags {
		locs := make([]diag.Location, len(d.Locations))
		for i, l := range d.Locations {
			l.File = file
			locs[i] = l
		}
		d.Locations = locs
		out = append(out, d)
	}
	return out
}
