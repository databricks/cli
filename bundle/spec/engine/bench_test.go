package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/phases"
	"github.com/databricks/cli/libs/dbr"
	"github.com/databricks/cli/libs/iamutil"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/stretchr/testify/require"
)

// Large bundle: 20 included files, each with 100 jobs of 10 tasks: 2,000 jobs and 20,000 tasks,
// under the development target. The files are written once, outside the timed loops.
const (
	benchFiles       = 20
	benchJobsPerFile = 100
	benchTasksPerJob = 10
)

// benchBundle writes the large bundle into a temp folder and returns its path. With refs, every job
// has a reference in its name and one as the whole value of an int field.
func benchBundle(b *testing.B, host string, refs bool) string {
	dir := b.TempDir()
	var root strings.Builder
	name, runs := "job", "1"
	if refs {
		name, runs = "${var.prefix} ${bundle.target}", "${var.runs}"
		root.WriteString("variables:\n  prefix:\n    default: job\n  runs:\n    default: 1\n")
	}
	fmt.Fprintf(&root, "bundle:\n  name: big\nworkspace:\n  host: %s\ninclude:\n", host)
	for f := range benchFiles {
		fmt.Fprintf(&root, "  - jobs_%02d.yml\n", f)
	}
	root.WriteString("targets:\n  dev:\n    mode: development\n")
	require.NoError(b, os.WriteFile(filepath.Join(dir, "databricks.yml"), []byte(root.String()), 0o644))
	for f := range benchFiles {
		var sb strings.Builder
		sb.WriteString("resources:\n  jobs:\n")
		for j := range benchJobsPerFile {
			fmt.Fprintf(&sb, "    job_%02d_%03d:\n      name: %s %d %d\n      max_concurrent_runs: %s\n      tasks:\n", f, j, name, f, j, runs)
			for t := range benchTasksPerJob {
				fmt.Fprintf(&sb, "        - task_key: t%d\n          existing_cluster_id: c%d\n", t, t)
			}
		}
		require.NoError(b, os.WriteFile(filepath.Join(dir, fmt.Sprintf("jobs_%02d.yml", f)), []byte(sb.String()), 0o644))
	}
	return dir
}

// benchHost is a local server for the old pipeline's one workspace call, shared by the benchmarks.
func benchHost(b *testing.B) string {
	b.Setenv("DATABRICKS_TOKEN", "dapi-offline-test")
	return fakeWorkspace(b)
}

// oldLoad is the old pipeline up to the target merge: the load of the files, the target selected
// and merged.
func oldLoad(b *testing.B, dir, target string) *bundle.Bundle {
	ctx := dbr.DetectRuntime(logdiag.InitContext(b.Context()))
	logdiag.SetCollect(ctx, true)
	bd, err := bundle.Load(ctx, dir)
	require.NoError(b, err)
	phases.LoadNamedTarget(ctx, bd, target)
	logdiag.FlushCollected(ctx)
	return bd
}

// oldFull is the old pipeline to the end of the initialize phase.
func oldFull(b *testing.B, dir, target string) *bundle.Bundle {
	ctx := dbr.DetectRuntime(logdiag.InitContext(b.Context()))
	logdiag.SetCollect(ctx, true)
	bd, err := bundle.Load(ctx, dir)
	require.NoError(b, err)
	phases.LoadNamedTarget(ctx, bd, target)
	bd.Config.Workspace.CurrentUser = &config.User{User: testUser, ShortName: iamutil.GetShortUserName(testUser), DomainFriendlyName: iamutil.GetShortUserDomainFriendlyName(testUser)}
	phases.Initialize(ctx, bd)
	logdiag.FlushCollected(ctx)
	return bd
}

func benchOld(b *testing.B, dir string, full bool) {
	b.ReportAllocs()
	for b.Loop() {
		if full {
			oldFull(b, dir, "dev")
		} else {
			oldLoad(b, dir, "dev")
		}
	}
}

// benchNew is the new engine: loadFiles is the decode and merge of the files (the old load's
// counterpart without the target merge); Load is the whole slice, target merge and rules included.
func benchNew(b *testing.B, dir string, full bool) {
	b.ReportAllocs()
	for b.Loop() {
		if full {
			Load(b.Context(), dir, Inputs{Target: "dev", User: testUser})
		} else {
			_, _, _, _, err := loadFiles(dir)
			require.NoError(b, err)
		}
	}
}

var tinyDir = filepath.Join("..", "testdata", "01_basic")

func BenchmarkTinyOldLoad(b *testing.B) { benchOld(b, materializedTiny(b), false) }
func BenchmarkTinyOldFull(b *testing.B) { benchOld(b, materializedTiny(b), true) }
func BenchmarkTinyNewLoad(b *testing.B) { benchNew(b, materializedTiny(b), false) }
func BenchmarkTinyNewFull(b *testing.B) { benchNew(b, materializedTiny(b), true) }

func BenchmarkLargeOldLoad(b *testing.B) { benchOld(b, largeDir(b), false) }
func BenchmarkLargeOldFull(b *testing.B) { benchOld(b, largeDir(b), true) }
func BenchmarkLargeNewLoad(b *testing.B) { benchNew(b, largeDir(b), false) }
func BenchmarkLargeNewFull(b *testing.B) { benchNew(b, largeDir(b), true) }

// The large bundle with two references per job: the cost of the rounds over a config that has some.
func BenchmarkLargeRefsOldFull(b *testing.B) { benchOld(b, benchBundle(b, benchHost(b), true), true) }

func BenchmarkLargeRefsNewFull(b *testing.B) { benchNew(b, benchBundle(b, benchHost(b), true), true) }

// materializedTiny copies the tiny bundle with the local host, so both pipelines read the same file.
func materializedTiny(b *testing.B) string {
	return materializeForBench(b, tinyDir)
}

func materializeForBench(b *testing.B, src string) string {
	host := benchHost(b)
	entries, err := os.ReadDir(src)
	require.NoError(b, err)
	dst := b.TempDir()
	for _, e := range entries {
		data, err := os.ReadFile(filepath.Join(src, e.Name()))
		require.NoError(b, err)
		out := strings.ReplaceAll(string(data), "https://acme.test", host)
		require.NoError(b, os.WriteFile(filepath.Join(dst, e.Name()), []byte(out), 0o644))
	}
	return dst
}

// largeDir is the large bundle, written once per benchmark.
func largeDir(b *testing.B) string {
	return benchBundle(b, benchHost(b), false)
}
