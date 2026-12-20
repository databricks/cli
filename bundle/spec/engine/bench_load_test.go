package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/spec/yamlevent"
	"github.com/databricks/cli/libs/diag"
	"github.com/stretchr/testify/require"
)

// The benchmarks of the load, by the shape of the bundle and by the stage it runs to: Load is the
// files read, decoded and merged; Target adds the rules of the load and the selection of the target;
// Full is the whole slice. Each reports the CPU time of the process per run (cpu-ms/op), which holds
// on a machine that runs other work, where the wall time does not.

// loadShapes are the bundles of the benchmarks, by name.
var loadShapes = []struct {
	name string
	dir  func(b *testing.B) string
}{
	{"Tiny", materializedTiny},
	// 2,000 jobs of 10 tasks in 20 included files
	{"Large", largeDir},
	// the same with two references per job
	{"LargeRefs", func(b *testing.B) string { return benchBundle(b, benchHost(b), true) }},
	// the 2,000 jobs in one file
	{"Single", singleFileBundle},
	// 200 jobs and 5 targets that each override parts of every job
	{"Targets", targetsBundle},
	// 200 jobs of 2 tasks, every task 30 for_each_task levels deep
	{"Deep", func(b *testing.B) string { return shapeBundle(b, 20, 10, 2, 30) }},
	// 2,000 jobs of 2 tasks in 1,000 included files
	{"Includes", func(b *testing.B) string { return shapeBundle(b, 1000, 2, 2, 0) }},
	// 200 jobs of 10 tasks with about 25 written keys per task, in one file
	{"Dense", denseBundle},
}

// benchStage runs every shape to a stage.
func benchStage(b *testing.B, stage Stage, load bool) {
	in := Inputs{Target: "dev", User: testUser}
	for _, shape := range loadShapes {
		b.Run(shape.name, func(b *testing.B) {
			dir := shape.dir(b)
			b.ReportAllocs()
			cpu := processCPU()
			for b.Loop() {
				if load {
					_, err := loadFiles(dir)
					require.NoError(b, err)
					continue
				}
				_, _, diags := LoadAt(b.Context(), dir, stage, in)
				for _, d := range diags {
					require.NotEqual(b, diag.Error, d.Severity, d.Summary)
				}
			}
			b.ReportMetric(float64(processCPU()-cpu)/float64(b.N)/1e6, "cpu-ms/op")
		})
	}
}

func BenchmarkLoad(b *testing.B)   { benchStage(b, StageLoad, true) }
func BenchmarkTarget(b *testing.B) { benchStage(b, StageTarget, false) }
func BenchmarkFull(b *testing.B)   { benchStage(b, StageInit, false) }

// shapeBundle is a bundle with the given number of included files, of jobs in each file and of
// tasks in each job; depth is the number of for_each_task levels every task is nested in.
func shapeBundle(b *testing.B, files, jobs, tasks, depth int) string {
	dir := b.TempDir()
	root := fmt.Sprintf("bundle:\n  name: big\nworkspace:\n  host: %s\ninclude:\n  - jobs_*.yml\ntargets:\n  dev:\n    mode: development\n", benchHost(b))
	require.NoError(b, os.WriteFile(filepath.Join(dir, "databricks.yml"), []byte(root), 0o644))
	for f := range files {
		var sb strings.Builder
		sb.WriteString("resources:\n  jobs:\n")
		for j := range jobs {
			fmt.Fprintf(&sb, "    job_%04d_%03d:\n      name: job %d %d\n      max_concurrent_runs: 1\n      tasks:\n", f, j, f, j)
			for t := range tasks {
				indent := "        "
				fmt.Fprintf(&sb, "%s- task_key: t%d\n", indent, t)
				indent += "  "
				for d := range depth {
					fmt.Fprintf(&sb, "%sfor_each_task:\n%s  inputs: \"[1]\"\n%s  task:\n%s    task_key: t%d_%d\n", indent, indent, indent, indent, t, d)
					indent += "    "
				}
				fmt.Fprintf(&sb, "%sexisting_cluster_id: c%d\n", indent, t)
			}
		}
		require.NoError(b, os.WriteFile(filepath.Join(dir, fmt.Sprintf("jobs_%04d.yml", f)), []byte(sb.String()), 0o644))
	}
	return dir
}

// singleFileBundle is the large bundle in one file: nothing to merge.
func singleFileBundle(b *testing.B) string {
	dir := b.TempDir()
	var sb strings.Builder
	fmt.Fprintf(&sb, "bundle:\n  name: big\nworkspace:\n  host: %s\ntargets:\n  dev:\n    mode: development\nresources:\n  jobs:\n", benchHost(b))
	for j := range benchFiles * benchJobsPerFile {
		fmt.Fprintf(&sb, "    job_%04d:\n      name: job %d\n      max_concurrent_runs: 1\n      tasks:\n", j, j)
		for t := range benchTasksPerJob {
			fmt.Fprintf(&sb, "        - task_key: t%d\n          existing_cluster_id: c%d\n", t, t)
		}
	}
	require.NoError(b, os.WriteFile(filepath.Join(dir, "databricks.yml"), []byte(sb.String()), 0o644))
	return dir
}

// targetsBundle has 200 jobs of 10 tasks and 5 targets; each target overrides, in every job, two
// scalars, a tag and a field of two tasks. The target merge has an override to place in every job, and
// four of the five targets are not selected.
func targetsBundle(b *testing.B) string {
	dir := b.TempDir()
	var sb strings.Builder
	fmt.Fprintf(&sb, "bundle:\n  name: targets\nworkspace:\n  host: %s\nresources:\n  jobs:\n", benchHost(b))
	for j := range 200 {
		fmt.Fprintf(&sb, "    job_%03d:\n      name: job %d\n      max_concurrent_runs: 1\n      tags:\n        team: a\n      tasks:\n", j, j)
		for t := range benchTasksPerJob {
			fmt.Fprintf(&sb, "        - task_key: t%d\n          existing_cluster_id: c%d\n", t, t)
		}
	}
	sb.WriteString("targets:\n")
	for _, name := range []string{"dev", "qa", "staging", "prod", "dr"} {
		fmt.Fprintf(&sb, "  %s:\n    mode: development\n    resources:\n      jobs:\n", name)
		for j := range 200 {
			fmt.Fprintf(&sb, "        job_%03d:\n          name: job %d %s\n          max_concurrent_runs: 2\n          tags:\n            env: %s\n          tasks:\n", j, j, name, name)
			fmt.Fprintf(&sb, "            - task_key: t0\n              timeout_seconds: 60\n            - task_key: t5\n              existing_cluster_id: %s\n", name)
		}
	}
	require.NoError(b, os.WriteFile(filepath.Join(dir, "databricks.yml"), []byte(sb.String()), 0o644))
	return dir
}

// largeFiles are the 20 included files of the large bundle and a meta that names them.
func largeFiles(b *testing.B) (*Meta, []string) {
	dir := largeDir(b)
	meta := &Meta{Files: []string{"", "databricks.yml"}, Refs: []string{""}}
	for f := range benchFiles {
		meta.Files = append(meta.Files, filepath.Join(dir, fmt.Sprintf("jobs_%02d.yml", f)))
	}
	return meta, meta.Files[2:]
}

// BenchmarkPassTokenize is the event stream of the 20 files, and BenchmarkPassDecodeStream the generated
// stream decoder over them: together the per-file work of the stream load.
func BenchmarkPassTokenize(b *testing.B) {
	_, files := largeFiles(b)
	b.ReportAllocs()
	cpu := processCPU()
	defer func() { b.ReportMetric(float64(processCPU()-cpu)/float64(b.N)/1e6, "cpu-ms/op") }()
	for b.Loop() {
		for _, f := range files {
			_, err := readStream(f)
			require.NoError(b, err)
		}
	}
}

func BenchmarkPassDecodeStream(b *testing.B) {
	meta, files := largeFiles(b)
	var read []*yamlevent.Stream
	for _, f := range files {
		s, err := readStream(f)
		require.NoError(b, err)
		read = append(read, s)
	}
	b.ReportAllocs()
	cpu := processCPU()
	defer func() { b.ReportMetric(float64(processCPU()-cpu)/float64(b.N)/1e6, "cpu-ms/op") }()
	for b.Loop() {
		for i, f := range read {
			d := &sdec{meta: meta, file: int32(i + 2), ev: f.Events, buf: f.Buf}
			if generatedDecode {
				d.sdecodeRoot(0, &config.Root{}, &RootMeta{})
			} else {
				d.sreflRoot(0, &config.Root{}, &RootMeta{})
			}
			if len(d.diags) > 0 {
				b.Fatal(d.diags)
			}
		}
	}
}

// denseBundle is 200 jobs of 10 tasks with about 25 written keys per task: a file with many keys per
// object, where the work per key shows more than the allocation of the structs.
func denseBundle(b *testing.B) string {
	dir := b.TempDir()
	root := fmt.Sprintf("bundle:\n  name: dense\nworkspace:\n  host: %s\ninclude:\n  - jobs_*.yml\ntargets:\n  dev:\n    mode: development\n", benchHost(b))
	require.NoError(b, os.WriteFile(filepath.Join(dir, "databricks.yml"), []byte(root), 0o644))
	var sb strings.Builder
	sb.WriteString("resources:\n  jobs:\n")
	for j := range 200 {
		fmt.Fprintf(&sb, "    job_%03d:\n      name: job %d\n      description: a job\n      max_concurrent_runs: 2\n      timeout_seconds: 3600\n", j, j)
		sb.WriteString("      tags:\n        team: data\n        env: dev\n      email_notifications:\n        on_failure:\n          - a@example.com\n      tasks:\n")
		for t := range 10 {
			fmt.Fprintf(&sb, "        - task_key: t%d\n          description: a task\n          max_retries: 2\n          min_retry_interval_millis: 1000\n", t)
			sb.WriteString("          retry_on_timeout: true\n          timeout_seconds: 600\n          run_if: ALL_SUCCESS\n")
			sb.WriteString("          notebook_task:\n            notebook_path: /a/b\n            source: WORKSPACE\n            base_parameters:\n              a: b\n              c: d\n")
			sb.WriteString("          new_cluster:\n            spark_version: 15.4.x-scala2.12\n            node_type_id: i3.xlarge\n            num_workers: 2\n")
			sb.WriteString("            data_security_mode: SINGLE_USER\n            spark_conf:\n              a.b: c\n              d.e: f\n            custom_tags:\n              k: v\n")
			sb.WriteString("          libraries:\n            - pypi:\n                package: x\n            - whl: a.whl\n")
			if t > 0 {
				sb.WriteString("          depends_on:\n            - task_key: t0\n")
			}
		}
	}
	require.NoError(b, os.WriteFile(filepath.Join(dir, "jobs_dense.yml"), []byte(sb.String()), 0o644))
	return dir
}
