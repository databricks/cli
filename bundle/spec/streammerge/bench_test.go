package streammerge

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/metrics"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/databricks/cli/bundle/spec/yamlevent"

	"github.com/databricks/cli/bundle/spec/engine"
	"github.com/databricks/cli/bundle/spec/interp"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"
)

// The benchmark bundles. Every job has 10 tasks, as in the typed engine's benchmark.
const benchTasks = 10

func writeJob(sb *strings.Builder, name string, n int) {
	fmt.Fprintf(sb, "    %s:\n      name: job %d\n      max_concurrent_runs: 1\n      tags:\n        team: t%d\n      tasks:\n", name, n, n%7)
	for t := range benchTasks {
		fmt.Fprintf(sb, "        - task_key: t%d\n          existing_cluster_id: c%d\n          notebook_task:\n            notebook_path: ./nb%d.py\n", t, t, t)
	}
}

const benchHeader = "bundle:\n  name: big\nworkspace:\n  host: https://bench.test\n"

// benchSingle is 2,000 jobs in the root file, with one target.
func benchSingle(b testing.TB) string {
	dir := b.TempDir()
	var sb strings.Builder
	sb.WriteString(benchHeader + "targets:\n  dev:\n    mode: development\nresources:\n  jobs:\n")
	for j := range 2000 {
		writeJob(&sb, fmt.Sprintf("job_%04d", j), j)
	}
	require.NoError(b, os.WriteFile(filepath.Join(dir, "databricks.yml"), []byte(sb.String()), 0o644))
	return dir
}

// benchSplit is the same 2,000 jobs over 20 included files.
func benchSplit(b testing.TB) string {
	dir := b.TempDir()
	root := benchHeader + "include:\n  - jobs/*.yml\ntargets:\n  dev:\n    mode: development\n"
	require.NoError(b, os.WriteFile(filepath.Join(dir, "databricks.yml"), []byte(root), 0o644))
	require.NoError(b, os.Mkdir(filepath.Join(dir, "jobs"), 0o755))
	for f := range 20 {
		var sb strings.Builder
		sb.WriteString("resources:\n  jobs:\n")
		for j := range 100 {
			writeJob(&sb, fmt.Sprintf("job_%04d", f*100+j), f*100+j)
		}
		require.NoError(b, os.WriteFile(filepath.Join(dir, "jobs", fmt.Sprintf("jobs_%02d.yml", f)), []byte(sb.String()), 0o644))
	}
	return dir
}

// benchTargets is 200 jobs and 5 targets, each overriding parts of all 200 jobs: a field, a tag,
// and one task (appended at this stage: the keyed fold is later).
func benchTargets(b testing.TB) string {
	dir := b.TempDir()
	var sb strings.Builder
	sb.WriteString(benchHeader + "resources:\n  jobs:\n")
	for j := range 200 {
		writeJob(&sb, fmt.Sprintf("job_%03d", j), j)
	}
	sb.WriteString("targets:\n")
	for tg := range 5 {
		fmt.Fprintf(&sb, "  t%d:\n    mode: development\n    workspace:\n      root_path: /t%d\n    resources:\n      jobs:\n", tg, tg)
		for j := range 200 {
			fmt.Fprintf(&sb, "        job_%03d:\n          max_concurrent_runs: %d\n          tags:\n            env: t%d\n          tasks:\n            - task_key: t0\n              existing_cluster_id: other%d\n", j, tg+2, tg, tg)
		}
	}
	require.NoError(b, os.WriteFile(filepath.Join(dir, "databricks.yml"), []byte(sb.String()), 0o644))
	return dir
}

// benchTiny is the typed engine's tiny bundle.
func benchTiny(testing.TB) string { return filepath.Join("..", "testdata", "01_basic") }

type benchCase struct {
	name   string
	dir    func(testing.TB) string
	target string
}

var benchCases = []benchCase{
	{"single2000", benchSingle, "dev"},
	{"split20x100", benchSplit, "dev"},
	{"targets5x200", benchTargets, "t2"},
	{"tiny", benchTiny, "dev"},
}

func benchFiles(b testing.TB, dir string) []string {
	res, err := Load(dir, &Schema{}, Options{})
	require.NoError(b, err)
	return res.Files
}

// runCases runs a benchmark on each bundle: setup prepares the bundle and returns the operation that
// is timed. Besides wall time it reports the process CPU time of the operations (cpu-ns/op, all
// threads, GC included): the machine the numbers were taken on is shared, and CPU time varies less
// with its load.
func runCases(b *testing.B, setup func(b *testing.B, dir, target string) func()) {
	for _, c := range benchCases {
		b.Run(c.name, func(b *testing.B) {
			op := setup(b, c.dir(b), c.target)
			b.ReportAllocs()
			cpu := processCPU()
			n := 0
			for b.Loop() {
				op()
				n++
			}
			b.ReportMetric(float64(processCPU()-cpu)/float64(n), "cpu-ns/op")
		})
	}
}

// BenchmarkStreamTokenize is the tokenize of every file of the bundle (read included), sequentially.
func BenchmarkStreamTokenize(b *testing.B) {
	runCases(b, func(b *testing.B, dir, _ string) func() {
		files := benchFiles(b, dir)
		var size int64
		for _, f := range files {
			fi, _ := os.Stat(f)
			size += fi.Size()
		}
		b.SetBytes(size)
		return func() {
			for _, f := range files {
				_, _, err := tokenizeFile(f)
				require.NoError(b, err)
			}
		}
	})
}

// BenchmarkStreamMerge is the merge alone, on streams tokenized once: load stage and target stage.
func BenchmarkStreamMerge(b *testing.B) {
	schema, _ := specSchema(b)
	for _, stage := range []string{"load", "target"} {
		b.Run(stage, func(b *testing.B) {
			runCases(b, func(b *testing.B, dir, target string) func() {
				var streams []*yamlevent.Stream
				for _, f := range benchFiles(b, dir) {
					s, _, err := tokenizeFile(f)
					require.NoError(b, err)
					streams = append(streams, s)
				}
				opts := Options{SelectTarget: stage == "target", Target: target}
				return func() {
					m := Merge(streams, schema, opts)
					require.Empty(b, m.Diags)
				}
			})
		})
	}
}

// BenchmarkStreamLoad is the whole stream side: find the files, tokenize them (concurrently), merge.
func BenchmarkStreamLoad(b *testing.B) {
	schema, _ := specSchema(b)
	for _, stage := range []string{"load", "target"} {
		b.Run(stage, func(b *testing.B) {
			runCases(b, func(b *testing.B, dir, target string) func() {
				opts := Options{SelectTarget: stage == "target", Target: target}
				return func() {
					_, err := Load(dir, schema, opts)
					require.NoError(b, err)
				}
			})
		})
	}
}

// BenchmarkEngineParse is the typed engine's parse alone (its parseFile: yaml.Unmarshal into nodes),
// the part of its load that corresponds to the tokenize.
func BenchmarkEngineParse(b *testing.B) {
	runCases(b, func(b *testing.B, dir, _ string) func() {
		files := benchFiles(b, dir)
		return func() {
			for _, f := range files {
				data, err := os.ReadFile(f)
				require.NoError(b, err)
				var doc yaml.Node
				require.NoError(b, yaml.Unmarshal(data, &doc))
			}
		}
	})
}

// BenchmarkEngineLoad is the typed engine to the load and target stages (engine.LoadAt): parse
// (concurrent per file), decode into typed structs, typed merge, and the rules of those phases.
func BenchmarkEngineLoad(b *testing.B) {
	for _, st := range []engine.Stage{engine.StageLoad, engine.StageTarget} {
		b.Run(stageName(st), func(b *testing.B) {
			runCases(b, func(b *testing.B, dir, target string) func() {
				return func() {
					cfg, _, _ := engine.LoadAt(b.Context(), dir, st, engine.Inputs{Target: target})
					require.NotNil(b, cfg)
				}
			})
		})
	}
}

// BenchmarkInterpLoad is the reference interpreter's construction at the load stage: the spec parse
// and compile, then its tree load (parse, per-file normalization, tree merge). "empty" is the spec
// part alone, on a folder with no bundle.
func BenchmarkInterpLoad(b *testing.B) {
	_, spec := specSchema(b)
	b.Run("empty", func(b *testing.B) {
		dir := b.TempDir()
		b.ReportAllocs()
		for b.Loop() {
			_, err := interp.New(spec, dir, engine.StageLoad, engine.Inputs{Command: "validate", Env: map[string]string{}})
			require.NoError(b, err)
		}
	})
	runCases(b, func(b *testing.B, dir, target string) func() {
		in := engine.Inputs{Command: "validate", Target: target, Env: map[string]string{}}
		return func() {
			_, err := interp.New(spec, dir, engine.StageLoad, in)
			require.NoError(b, err)
		}
	})
}

// TestPeakHeap reports the peak heap of one run of each side on each bundle, sampled every 100µs
// above the heap before the run, and the heap the result keeps. It is a measurement, gated like the
// corpus oracles.
func TestPeakHeap(t *testing.T) {
	if os.Getenv(corpusEnv) == "" {
		t.Skip("set " + corpusEnv + "=1 to measure")
	}
	schema, spec := specSchema(t)
	for _, c := range benchCases {
		dir := c.dir(t)
		sides := []struct {
			name string
			run  func() any
		}{
			{"stream target", func() any {
				r, _ := Load(dir, schema, Options{SelectTarget: true, Target: c.target})
				return r
			}},
			{"engine target", func() any {
				cfg, meta, _ := engine.LoadAt(t.Context(), dir, engine.StageTarget, engine.Inputs{Target: c.target})
				return []any{cfg, meta}
			}},
			{"interp load", func() any {
				it, _ := interp.New(spec, dir, engine.StageLoad, engine.Inputs{Target: c.target, Env: map[string]string{}})
				return it
			}},
		}
		for _, s := range sides {
			peak, kept := measureHeap(s.run)
			t.Logf("%-14s %-14s peak %7.1f MB  result %7.1f MB", c.name, s.name, float64(peak)/1e6, float64(kept)/1e6)
		}
	}
}

func heapBytes() uint64 {
	sample := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
	metrics.Read(sample)
	return sample[0].Value.Uint64()
}

func measureHeap(run func() any) (peak, kept uint64) {
	runtime.GC()
	base := heapBytes()
	var max atomic.Uint64
	done := make(chan struct{})
	go func() {
		for {
			select {
			case <-done:
				return
			default:
			}
			if h := heapBytes(); h > max.Load() {
				max.Store(h)
			}
			time.Sleep(100 * time.Microsecond)
		}
	}()
	res := run()
	close(done)
	runtime.GC()
	after := heapBytes()
	runtime.KeepAlive(res)
	if after > base {
		kept = after - base
	}
	if m := max.Load(); m > base {
		peak = m - base
	}
	return peak, kept
}
