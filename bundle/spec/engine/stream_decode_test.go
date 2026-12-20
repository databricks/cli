package engine

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/spec/yamlevent"
	"github.com/databricks/cli/libs/diag"
	"github.com/stretchr/testify/require"
)

// FuzzDecode decodes any input that reads as YAML: the decoder walks the events by index and follows
// aliases, so an input must never take it out of the stream. The input is also loaded the way a
// bundle is: checked, merged as events (alone, and with itself as a second file, so every value has
// two definitions) and decoded from the merged events; the check must report what the decoder
// reports. The seeds are the files of the spec's test bundles and a few values of the wrong kind.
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
		for _, n := range []int{1, 2} {
			meta := &Meta{Files: []string{"", "f.yml", "g.yml"}, Refs: []string{""}, Root: &RootMeta{}}
			var files []*sdec
			for i := range n {
				s, err := yamlevent.Read(meta.Files[i+1], src)
				require.NoError(t, err)
				c := newCheck(meta.Files, int32(i+1), s)
				c.check()
				require.Equal(t, d.diags, withFile(c.diags, "f.yml"))
				c.quiet = true
				files = append(files, c)
			}
			ev, from, err := mergeStreams(meta, files)
			if err != nil {
				continue
			}
			m := &sdec{ev: ev, src: from, bufs: [][]byte{nil, files[0].buf, files[n-1].buf}}
			m.meta, m.quiet = meta, true
			if len(ev) > 0 {
				m.sreflRoot(0, &config.Root{}, meta.Root)
			}
		}
	})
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
