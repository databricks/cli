package engine

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/databricks/cli/bundle/spec/yamlevent"
	"github.com/stretchr/testify/require"
)

// FuzzDecode decodes any input that reads as YAML: the decoder walks the events by index and follows
// aliases, so an input must never take it out of the stream. The seeds are the files of the spec's
// test bundles and a few values of the wrong kind.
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
		decodeStream(&Meta{Files: []string{""}, Refs: []string{""}}, "f.yml", s)
	})
}
