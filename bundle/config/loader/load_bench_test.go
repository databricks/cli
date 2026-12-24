package loader_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config/loader"
	"github.com/stretchr/testify/require"
)

// writeBenchBundle writes a bundle whose root includes files of jobs of tasks each.
func writeBenchBundle(b *testing.B, files, jobs, tasks int) string {
	dir := b.TempDir()
	var root strings.Builder
	root.WriteString("bundle:\n  name: bench\ninclude:\n")
	for f := range files {
		fmt.Fprintf(&root, "  - jobs_%02d.yml\n", f)
	}
	root.WriteString("targets:\n  dev:\n    mode: development\n    default: true\n")
	require.NoError(b, os.WriteFile(filepath.Join(dir, "databricks.yml"), []byte(root.String()), 0o644))
	for f := range files {
		var sb strings.Builder
		sb.WriteString("resources:\n  jobs:\n")
		for j := range jobs {
			fmt.Fprintf(&sb, "    job_%02d_%03d:\n      name: job %d %d\n      max_concurrent_runs: 1\n      tasks:\n", f, j, f, j)
			for t := range tasks {
				fmt.Fprintf(&sb, "        - task_key: t%d\n          existing_cluster_id: c%d\n", t, t)
			}
		}
		require.NoError(b, os.WriteFile(filepath.Join(dir, fmt.Sprintf("jobs_%02d.yml", f)), []byte(sb.String()), 0o644))
	}
	return dir
}

// BenchmarkLoadIncludes loads a bundle of 20 included files of 100 jobs of 10 tasks.
func BenchmarkLoadIncludes(b *testing.B) {
	dir := writeBenchBundle(b, 20, 100, 10)
	b.ReportAllocs()
	for b.Loop() {
		bb := &bundle.Bundle{BundleRootPath: dir}
		diags := bundle.ApplySeq(b.Context(), bb, loader.EntryPoint(), loader.ProcessRootIncludes())
		require.NoError(b, diags.Error())
		require.Len(b, bb.Config.Resources.Jobs, 2000)
	}
}
