package dynvar_test

import (
	"fmt"
	"testing"

	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/dynvar"
)

// A bundle-like tree: many jobs whose fields are mostly not strings, with a few references.
func benchmarkTree() dyn.Value {
	jobs := map[string]dyn.Value{}
	for i := range 500 {
		var tasks []dyn.Value
		for j := range 5 {
			tasks = append(tasks, dyn.V(map[string]dyn.Value{
				"task_key":    dyn.V(fmt.Sprintf("t%d", j)),
				"max_retries": dyn.V(3),
				"timeout":     dyn.V(600),
				"enabled":     dyn.V(true),
				"libraries":   dyn.V([]dyn.Value{dyn.V(map[string]dyn.Value{"whl": dyn.V("${var.whl}")})}),
			}))
		}
		jobs[fmt.Sprintf("job%d", i)] = dyn.V(map[string]dyn.Value{"tasks": dyn.V(tasks), "max_concurrent_runs": dyn.V(1)})
	}
	return dyn.V(map[string]dyn.Value{
		"var":       dyn.V(map[string]dyn.Value{"whl": dyn.V("dist/x.whl")}),
		"resources": dyn.V(map[string]dyn.Value{"jobs": dyn.V(jobs)}),
	})
}

func BenchmarkResolve(b *testing.B) {
	in := benchmarkTree()
	b.ReportAllocs()
	for b.Loop() {
		if _, err := dynvar.Resolve(in, dynvar.DefaultLookup(in)); err != nil {
			b.Fatal(err)
		}
	}
}
