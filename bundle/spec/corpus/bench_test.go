package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/phases"
	"github.com/databricks/cli/bundle/spec/engine"
	"github.com/databricks/cli/libs/dbr"
	"github.com/databricks/cli/libs/dyn/convert"
	"github.com/databricks/cli/libs/iamutil"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/stretchr/testify/require"
)

// The benchmarks time the last step of "bundle validate -o json", the text of the configuration,
// on both sides: the old pipeline converts the typed tree to a dynamic value against the dynamic
// value of the configuration and marshals it as a map (cmd/bundle/validate.go), the engine runs
// the generated encoder. The load and the initialize phase are outside the timed loop; the
// redaction of sensitive values, which both sides share, is left out.

// shape is a generated bundle: files included files of jobs each, every job with tasks tasks.
// With refs a job has a reference in a string and one as the whole value of a number. depth nests
// every task in that many for_each_task levels.
type shape struct {
	files, jobs, tasks, depth int
	refs                      bool
}

var shapes = map[string]shape{
	// 2,000 jobs of 10 tasks in 20 files
	"Large": {files: 20, jobs: 100, tasks: 10},
	// the same with two references per job
	"Refs": {files: 20, jobs: 100, tasks: 10, refs: true},
	// 200 jobs of 2 tasks, each task 30 levels deep
	"Deep": {files: 20, jobs: 10, tasks: 2, depth: 30},
	// 2,000 jobs of 2 tasks in 1,000 files
	"Includes": {files: 1000, jobs: 2, tasks: 2},
}

func writeShape(b *testing.B, host string, s shape) string {
	dir := b.TempDir()
	var root strings.Builder
	name, runs := "job", "1"
	if s.refs {
		name, runs = "${var.prefix} ${bundle.target}", "${var.runs}"
		root.WriteString("variables:\n  prefix:\n    default: job\n  runs:\n    default: 1\n")
	}
	fmt.Fprintf(&root, "bundle:\n  name: big\nworkspace:\n  host: %s\ninclude:\n  - jobs_*.yml\ntargets:\n  dev:\n    mode: development\n", host)
	require.NoError(b, os.WriteFile(filepath.Join(dir, "databricks.yml"), []byte(root.String()), 0o644))
	for f := range s.files {
		var sb strings.Builder
		sb.WriteString("resources:\n  jobs:\n")
		for j := range s.jobs {
			fmt.Fprintf(&sb, "    job_%04d_%03d:\n      name: %s %d %d\n      max_concurrent_runs: %s\n      tasks:\n", f, j, name, f, j, runs)
			for t := range s.tasks {
				indent := "        "
				fmt.Fprintf(&sb, "%s- task_key: t%d\n", indent, t)
				indent += "  "
				for d := range s.depth {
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

// benchSides loads the bundle of a shape with both pipelines to the end of the initialize phase.
func benchSides(b *testing.B, s shape) (*bundle.Bundle, *config.Root, *engine.Meta) {
	host, closeSrv := fakeWorkspace(testUser)
	b.Cleanup(closeSrv)
	b.Setenv("DATABRICKS_TOKEN", "dapi-offline-test")
	dir := writeShape(b, host, s)

	ctx := dbr.DetectRuntime(logdiag.InitContext(b.Context()))
	logdiag.SetCollect(ctx, true)
	old, err := bundle.Load(ctx, dir)
	require.NoError(b, err)
	phases.LoadNamedTarget(ctx, old, "dev")
	old.Config.Workspace.CurrentUser = &config.User{User: testUser, ShortName: iamutil.GetShortUserName(testUser), DomainFriendlyName: iamutil.GetShortUserDomainFriendlyName(testUser)}
	phases.Initialize(ctx, old)
	require.False(b, hasError(logdiag.FlushCollected(ctx)))

	cfg, meta, diags := engine.LoadAt(b.Context(), dir, engine.StageInit, engine.Inputs{Target: "dev", Host: host, User: testUser, Command: "validate"})
	require.NotNil(b, cfg, "%v", diags)
	return old, cfg, meta
}

func BenchmarkValidateJSON(b *testing.B) {
	for _, name := range []string{"Large", "Refs", "Deep", "Includes"} {
		old, cfg, meta := benchSides(b, shapes[name])
		var oldLen, newLen int
		b.Run(name+"/Old", func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				converted, err := convert.FromTyped(&old.Config, old.Config.Value())
				require.NoError(b, err)
				buf, err := json.MarshalIndent(converted.AsAny(), "", "  ")
				require.NoError(b, err)
				oldLen = len(buf)
			}
			b.ReportMetric(float64(oldLen), "bytes")
		})
		b.Run(name+"/New", func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				buf, err := engine.AppendJSON(nil, cfg, meta, true)
				require.NoError(b, err)
				newLen = len(buf)
			}
			b.ReportMetric(float64(newLen), "bytes")
		})
		// a caller that keeps its buffer from one call to the next
		b.Run(name+"/NewReuse", func(b *testing.B) {
			b.ReportAllocs()
			var buf []byte
			for b.Loop() {
				var err error
				buf, err = engine.AppendJSON(buf[:0], cfg, meta, true)
				require.NoError(b, err)
			}
		})
	}
}
