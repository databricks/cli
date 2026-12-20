package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/libs/diag"
	"github.com/stretchr/testify/require"
)

// The benchmarks of the two readers of a file: the YAML library's node tree with the node decoder
// (Typed) against the event stream with the stream decoder (Stream), on the bundles of bench_test.go
// and on two more shapes.

// benchLoad runs a load to a stage with one of the readers. StageLoad is the load of the files only.
func benchLoad(b *testing.B, dir string, stage Stage, stream bool) {
	old := StreamLoad
	StreamLoad = stream
	defer func() { StreamLoad = old }()
	in := Inputs{Target: "dev", User: testUser}
	b.ReportAllocs()
	for b.Loop() {
		if stage == StageLoad {
			_, err := loadFiles(dir)
			require.NoError(b, err)
			continue
		}
		_, _, diags := LoadAt(b.Context(), dir, stage, in)
		for _, d := range diags {
			require.NotEqual(b, diag.Error, d.Severity, d.Summary)
		}
	}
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

func BenchmarkLoadTinyTyped(b *testing.B) {
	benchLoad(b, materializedTiny(b), StageLoad, false)
}

func BenchmarkLoadTinyStream(b *testing.B) {
	benchLoad(b, materializedTiny(b), StageLoad, true)
}

func BenchmarkFullTinyTyped(b *testing.B) {
	benchLoad(b, materializedTiny(b), StageInit, false)
}

func BenchmarkFullTinyStream(b *testing.B) {
	benchLoad(b, materializedTiny(b), StageInit, true)
}

func BenchmarkLoadLargeTyped(b *testing.B) {
	benchLoad(b, largeDir(b), StageLoad, false)
}

func BenchmarkLoadLargeStream(b *testing.B) {
	benchLoad(b, largeDir(b), StageLoad, true)
}

func BenchmarkFullLargeTyped(b *testing.B) {
	benchLoad(b, largeDir(b), StageInit, false)
}

func BenchmarkFullLargeStream(b *testing.B) {
	benchLoad(b, largeDir(b), StageInit, true)
}

func BenchmarkFullLargeRefsTyped(b *testing.B) {
	benchLoad(b, benchBundle(b, benchHost(b), true), StageInit, false)
}

func BenchmarkFullLargeRefsStream(b *testing.B) {
	benchLoad(b, benchBundle(b, benchHost(b), true), StageInit, true)
}

func BenchmarkLoadSingleTyped(b *testing.B) {
	benchLoad(b, singleFileBundle(b), StageLoad, false)
}

func BenchmarkLoadSingleStream(b *testing.B) {
	benchLoad(b, singleFileBundle(b), StageLoad, true)
}

func BenchmarkFullSingleTyped(b *testing.B) {
	benchLoad(b, singleFileBundle(b), StageInit, false)
}

func BenchmarkFullSingleStream(b *testing.B) {
	benchLoad(b, singleFileBundle(b), StageInit, true)
}

func BenchmarkTargetTargetsTyped(b *testing.B) {
	benchLoad(b, targetsBundle(b), StageTarget, false)
}

func BenchmarkTargetTargetsStream(b *testing.B) {
	benchLoad(b, targetsBundle(b), StageTarget, true)
}

func BenchmarkFullTargetsTyped(b *testing.B) {
	benchLoad(b, targetsBundle(b), StageInit, false)
}

func BenchmarkFullTargetsStream(b *testing.B) {
	benchLoad(b, targetsBundle(b), StageInit, true)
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

// BenchmarkPassParse is the YAML library alone: the files read and parsed to nodes, one after another.
func BenchmarkPassParse(b *testing.B) {
	_, files := largeFiles(b)
	b.ReportAllocs()
	for b.Loop() {
		for _, f := range files {
			_, err := parseFile(f)
			require.NoError(b, err)
		}
	}
}

// BenchmarkPassTokenize is the event stream of the 20 files, and BenchmarkPassDecodeStream the generated
// stream decoder over them: together the per-file work of the stream load.
func BenchmarkPassTokenize(b *testing.B) {
	_, files := largeFiles(b)
	b.ReportAllocs()
	for b.Loop() {
		for _, f := range files {
			require.NoError(b, readStream(f).err)
		}
	}
}

func BenchmarkPassDecodeStream(b *testing.B) {
	meta, files := largeFiles(b)
	var read []streamFile
	for _, f := range files {
		read = append(read, readStream(f))
		require.NotNil(b, read[len(read)-1].s)
	}
	b.ReportAllocs()
	for b.Loop() {
		for i, f := range read {
			d := &sdec{meta: meta, file: int32(i + 2), ev: f.s.Events, buf: f.s.Buf}
			d.sdecodeRoot(0, &config.Root{}, &RootMeta{})
			if len(d.diags) > 0 {
				b.Fatal(d.diags)
			}
		}
	}
}
