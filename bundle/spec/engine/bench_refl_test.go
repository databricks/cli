package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/databricks/cli/bundle/config"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"
)

// The benchmarks of the reflection decoder: every load design with ReflDecode on, on the bundles
// of bench_nodes_test.go, and the decode passes on their own.

func benchRefl(b *testing.B, dir string, stage Stage, design int) {
	ReflDecode = true
	b.Cleanup(func() { ReflDecode = false })
	benchLoad(b, dir, stage, design)
}

func BenchmarkFullTinyTypedRefl(b *testing.B) {
	benchRefl(b, materializedTiny(b), StageInit, loadTyped)
}

func BenchmarkFullTinyNodesRefl(b *testing.B) {
	benchRefl(b, materializedTiny(b), StageInit, loadByNodes)
}

func BenchmarkFullTinyStreamRefl(b *testing.B) {
	benchRefl(b, materializedTiny(b), StageInit, loadByStreams)
}

func BenchmarkLoadLargeTypedRefl(b *testing.B) { benchRefl(b, largeDir(b), StageLoad, loadTyped) }
func BenchmarkLoadLargeNodesRefl(b *testing.B) { benchRefl(b, largeDir(b), StageLoad, loadByNodes) }

func BenchmarkLoadLargeStreamRefl(b *testing.B) { benchRefl(b, largeDir(b), StageLoad, loadByStreams) }
func BenchmarkFullLargeTypedRefl(b *testing.B)  { benchRefl(b, largeDir(b), StageInit, loadTyped) }
func BenchmarkFullLargeNodesRefl(b *testing.B)  { benchRefl(b, largeDir(b), StageInit, loadByNodes) }

func BenchmarkFullLargeStreamRefl(b *testing.B) { benchRefl(b, largeDir(b), StageInit, loadByStreams) }

func BenchmarkFullLargeRefsTypedRefl(b *testing.B) {
	benchRefl(b, benchBundle(b, benchHost(b), true), StageInit, loadTyped)
}

func BenchmarkFullLargeRefsNodesRefl(b *testing.B) {
	benchRefl(b, benchBundle(b, benchHost(b), true), StageInit, loadByNodes)
}

func BenchmarkFullLargeRefsStreamRefl(b *testing.B) {
	benchRefl(b, benchBundle(b, benchHost(b), true), StageInit, loadByStreams)
}

func BenchmarkFullSingleTypedRefl(b *testing.B) {
	benchRefl(b, singleFileBundle(b), StageInit, loadTyped)
}

func BenchmarkFullSingleNodesRefl(b *testing.B) {
	benchRefl(b, singleFileBundle(b), StageInit, loadByNodes)
}

func BenchmarkFullSingleStreamRefl(b *testing.B) {
	benchRefl(b, singleFileBundle(b), StageInit, loadByStreams)
}

func BenchmarkTargetTargetsTypedRefl(b *testing.B) {
	benchRefl(b, targetsBundle(b), StageTarget, loadTyped)
}

func BenchmarkTargetTargetsNodesRefl(b *testing.B) {
	benchRefl(b, targetsBundle(b), StageTarget, loadByNodes)
}

func BenchmarkTargetTargetsStreamRefl(b *testing.B) {
	benchRefl(b, targetsBundle(b), StageTarget, loadByStreams)
}

func BenchmarkFullTargetsTypedRefl(b *testing.B) {
	benchRefl(b, targetsBundle(b), StageInit, loadTyped)
}

func BenchmarkFullTargetsNodesRefl(b *testing.B) {
	benchRefl(b, targetsBundle(b), StageInit, loadByNodes)
}

func BenchmarkFullTargetsStreamRefl(b *testing.B) {
	benchRefl(b, targetsBundle(b), StageInit, loadByStreams)
}

// BenchmarkPassDecodeRefl is BenchmarkPassDecodeGenerated with the reflection decoder.
func BenchmarkPassDecodeRefl(b *testing.B) {
	meta, docs := parsedLarge(b)
	b.ReportAllocs()
	for b.Loop() {
		for i, doc := range docs {
			d := &decoder{meta: meta, file: int32(i + 2), packed: true}
			d.reflRoot(doc.Content[0], &config.Root{}, &RootMeta{})
			if len(d.diags) > 0 {
				b.Fatal(d.diags)
			}
		}
	}
}

// BenchmarkPassDecodeMergedRefl is BenchmarkPassDecodeMerged with the reflection decoder.
func BenchmarkPassDecodeMergedRefl(b *testing.B) {
	meta, docs := parsedLarge(b)
	roots := make([]*yaml.Node, len(docs))
	for i, doc := range docs {
		_, err := checkFile(meta, int32(i+2), doc)
		require.NoError(b, err)
		roots[i] = doc.Content[0]
	}
	var m nodeMerger
	tree := m.merge(roots, schemaRoot, scAppend, 0)
	b.ReportAllocs()
	for b.Loop() {
		d := &decoder{meta: meta, packed: true}
		d.reflRoot(tree, &config.Root{}, &RootMeta{})
	}
}

// BenchmarkPassDecodeStreamRefl is BenchmarkPassDecodeStream with the reflection decoder.
func BenchmarkPassDecodeStreamRefl(b *testing.B) {
	meta, _ := parsedLarge(b)
	var files []streamFile
	for _, f := range meta.Files[2:] {
		files = append(files, readStream(f))
		require.NotNil(b, files[len(files)-1].s)
	}
	b.ReportAllocs()
	for b.Loop() {
		for i, f := range files {
			d := &sdec{meta: meta, file: int32(i + 2), ev: f.s.Events, buf: f.s.Buf}
			d.sreflRoot(0, &config.Root{}, &RootMeta{})
			if len(d.diags) > 0 {
				b.Fatal(d.diags)
			}
		}
	}
}

// reflForget drops the struct tables, so the next decode builds them again as a new process does.
func reflForget() {
	reflStructs.Range(func(_, v any) bool {
		for i := range v.(*reflStruct).fields {
			forgetType(v.(*reflStruct).fields[i].t)
		}
		return true
	})
	reflStructs = sync.Map{}
	rootReflType.st.Store(nil)
}

func forgetType(t *reflType) {
	t.st.Store(nil)
	if t.elem != nil {
		forgetType(t.elem)
	}
}

// BenchmarkFullTinyStreamReflCold is the tiny bundle with the struct tables built in every
// iteration: against BenchmarkFullTinyStreamRefl it gives the cost of the first call of a process.
func BenchmarkFullTinyStreamReflCold(b *testing.B) {
	ReflDecode = true
	b.Cleanup(func() { ReflDecode = false })
	dir := materializedTiny(b)
	in := Inputs{Target: "dev", User: testUser}
	b.ReportAllocs()
	for b.Loop() {
		reflForget()
		loadAt(b.Context(), dir, StageInit, in, loadByStreams)
	}
}

// BenchmarkReflTablesLarge builds the struct tables that the large bundle reaches.
func BenchmarkReflTablesLarge(b *testing.B) {
	var types []reflect.Type
	var metas []reflect.Type
	ReflDecode = true
	b.Cleanup(func() { ReflDecode = false })
	reflForget()
	_, _, _, _, err := loadFiles(largeDir(b))
	require.NoError(b, err)
	var collect func(t *reflType)
	collect = func(t *reflType) {
		if t.kind == rObj && t.st.Load() != nil {
			types, metas = append(types, t.typ), append(metas, t.metaTyp)
		}
		if t.elem != nil {
			collect(t.elem)
		}
	}
	collect(rootReflType)
	reflStructs.Range(func(_, v any) bool {
		for i := range v.(*reflStruct).fields {
			collect(v.(*reflStruct).fields[i].t)
		}
		return true
	})
	b.ReportMetric(float64(len(types)), "types")
	b.ReportAllocs()
	for b.Loop() {
		for i := range types {
			buildReflStruct(types[i], metas[i])
		}
	}
}

// denseFile is 200 jobs of 10 tasks with about 25 written keys per task: a file with many keys per
// object, where the lookup of a key and the write of a field weigh more than in the large bundle.
func denseFile(b *testing.B) string {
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
			sb.WriteString("          libraries:\n            - pypi:\n                package: x\n            - whl: a.whl\n          depends_on:\n            - task_key: t0\n")
		}
	}
	p := filepath.Join(b.TempDir(), "dense.yml")
	require.NoError(b, os.WriteFile(p, []byte(sb.String()), 0o644))
	return p
}

func benchDenseNodes(b *testing.B, refl bool) {
	p := denseFile(b)
	doc, err := parseFile(p)
	require.NoError(b, err)
	meta := &Meta{Files: []string{"", p}, Refs: []string{""}}
	b.ReportAllocs()
	for b.Loop() {
		d := &decoder{meta: meta, file: 1}
		if refl {
			d.reflRoot(doc.Content[0], &config.Root{}, &RootMeta{})
		} else {
			d.decodeRoot(doc.Content[0], &config.Root{}, &RootMeta{})
		}
		if len(d.diags) > 0 {
			b.Fatal(d.diags)
		}
	}
}

func benchDenseStream(b *testing.B, refl bool) {
	p := denseFile(b)
	f := readStream(p)
	require.NotNil(b, f.s)
	meta := &Meta{Files: []string{"", p}, Refs: []string{""}}
	b.ReportAllocs()
	for b.Loop() {
		d := &sdec{meta: meta, file: 1, ev: f.s.Events, buf: f.s.Buf}
		if refl {
			d.sreflRoot(0, &config.Root{}, &RootMeta{})
		} else {
			d.sdecodeRoot(0, &config.Root{}, &RootMeta{})
		}
		if len(d.diags) > 0 {
			b.Fatal(d.diags)
		}
	}
}

func BenchmarkPassDenseGenerated(b *testing.B)  { benchDenseNodes(b, false) }
func BenchmarkPassDenseRefl(b *testing.B)       { benchDenseNodes(b, true) }
func BenchmarkPassDenseStream(b *testing.B)     { benchDenseStream(b, false) }
func BenchmarkPassDenseStreamRefl(b *testing.B) { benchDenseStream(b, true) }

func BenchmarkPassDenseParse(b *testing.B) {
	p := denseFile(b)
	for b.Loop() {
		_, err := parseFile(p)
		require.NoError(b, err)
	}
}

func BenchmarkPassDenseTokenize(b *testing.B) {
	p := denseFile(b)
	for b.Loop() {
		require.NoError(b, readStream(p).err)
	}
}
