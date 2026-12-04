package structvar_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/databricks/cli/libs/structs/structvar"
	"github.com/stretchr/testify/require"
)

type benchConfig struct {
	Items map[string]apiTask `json:"items"`
}

func decodeBench(b *testing.B, from, to int) *structvar.StructVar {
	var sb strings.Builder
	sb.WriteString("items:\n")
	for i := from; i < to; i++ {
		fmt.Fprintf(&sb, "  job_%d:\n    task_key: k\n    timeout_seconds: ${var.t%d}\n", i, i)
	}
	var c benchConfig
	sv, _, err := structvar.DecodeYAML("f.yml", strings.NewReader(sb.String()), &c)
	require.NoError(b, err)
	return sv
}

// BenchmarkMergeIncludes merges 100 files of 20 jobs, each with a reference in a
// non-string field, the way a bundle's includes are merged into its root.
func BenchmarkMergeIncludes(b *testing.B) {
	var files []*structvar.StructVar
	for f := range 100 {
		files = append(files, decodeBench(b, f*20, f*20+20))
	}
	b.ResetTimer()
	for b.Loop() {
		root := &structvar.StructVar{Value: &benchConfig{}}
		for _, f := range files {
			require.NoError(b, root.Merge(nil, f.View()))
		}
	}
}
