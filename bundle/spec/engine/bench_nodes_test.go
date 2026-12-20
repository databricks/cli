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
	"github.com/databricks/cli/libs/diag"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"
)

// The benchmarks of the load design experiment: the typed load (decode every file, merge structs)
// against the node load (check every file, merge nodes, decode once), on the bundles of
// bench_test.go and on two more shapes.

// benchLoad runs one load design to a stage. StageLoad is the load of the files only.
func benchLoad(b *testing.B, dir string, stage Stage, design int) {
	in := Inputs{Target: "dev", User: testUser}
	b.ReportAllocs()
	for b.Loop() {
		switch {
		case stage != StageLoad:
			_, _, diags := loadAt(b.Context(), dir, stage, in, design)
			for _, d := range diags {
				require.NotEqual(b, diag.Error, d.Severity, d.Summary)
			}
		case design == loadByNodes:
			_, _, _, _, err := loadNodes(dir, StageLoad, in)
			require.NoError(b, err)
		case design == loadByStreams:
			_, _, _, _, err := loadStreams(dir)
			require.NoError(b, err)
		default:
			_, _, _, _, err := loadFiles(dir)
			require.NoError(b, err)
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

func BenchmarkLoadTinyTyped(b *testing.B) { benchLoad(b, materializedTiny(b), StageLoad, loadTyped) }

func BenchmarkLoadTinyNodes(b *testing.B) { benchLoad(b, materializedTiny(b), StageLoad, loadByNodes) }

func BenchmarkFullTinyTyped(b *testing.B) { benchLoad(b, materializedTiny(b), StageInit, loadTyped) }

func BenchmarkFullTinyNodes(b *testing.B)  { benchLoad(b, materializedTiny(b), StageInit, loadByNodes) }
func BenchmarkLoadLargeTyped(b *testing.B) { benchLoad(b, largeDir(b), StageLoad, loadTyped) }
func BenchmarkLoadLargeNodes(b *testing.B) { benchLoad(b, largeDir(b), StageLoad, loadByNodes) }
func BenchmarkFullLargeTyped(b *testing.B) { benchLoad(b, largeDir(b), StageInit, loadTyped) }
func BenchmarkFullLargeNodes(b *testing.B) { benchLoad(b, largeDir(b), StageInit, loadByNodes) }

func BenchmarkFullLargeRefsTyped(b *testing.B) {
	benchLoad(b, benchBundle(b, benchHost(b), true), StageInit, loadTyped)
}

func BenchmarkFullLargeRefsNodes(b *testing.B) {
	benchLoad(b, benchBundle(b, benchHost(b), true), StageInit, loadByNodes)
}

func BenchmarkLoadSingleTyped(b *testing.B) { benchLoad(b, singleFileBundle(b), StageLoad, loadTyped) }

func BenchmarkLoadSingleNodes(b *testing.B) {
	benchLoad(b, singleFileBundle(b), StageLoad, loadByNodes)
}

func BenchmarkFullSingleTyped(b *testing.B) { benchLoad(b, singleFileBundle(b), StageInit, loadTyped) }

func BenchmarkFullSingleNodes(b *testing.B) {
	benchLoad(b, singleFileBundle(b), StageInit, loadByNodes)
}

// The target stage is the load and the merge of the selected target, without the rules.
func BenchmarkTargetTargetsTyped(b *testing.B) {
	benchLoad(b, targetsBundle(b), StageTarget, loadTyped)
}

func BenchmarkTargetTargetsNodes(b *testing.B) {
	benchLoad(b, targetsBundle(b), StageTarget, loadByNodes)
}

func BenchmarkFullTargetsTyped(b *testing.B) { benchLoad(b, targetsBundle(b), StageInit, loadTyped) }

func BenchmarkFullTargetsNodes(b *testing.B) { benchLoad(b, targetsBundle(b), StageInit, loadByNodes) }

func BenchmarkLoadTinyStream(b *testing.B) {
	benchLoad(b, materializedTiny(b), StageLoad, loadByStreams)
}

func BenchmarkFullTinyStream(b *testing.B) {
	benchLoad(b, materializedTiny(b), StageInit, loadByStreams)
}
func BenchmarkLoadLargeStream(b *testing.B) { benchLoad(b, largeDir(b), StageLoad, loadByStreams) }
func BenchmarkFullLargeStream(b *testing.B) { benchLoad(b, largeDir(b), StageInit, loadByStreams) }
func BenchmarkFullLargeRefsStream(b *testing.B) {
	benchLoad(b, benchBundle(b, benchHost(b), true), StageInit, loadByStreams)
}

func BenchmarkLoadSingleStream(b *testing.B) {
	benchLoad(b, singleFileBundle(b), StageLoad, loadByStreams)
}

func BenchmarkFullSingleStream(b *testing.B) {
	benchLoad(b, singleFileBundle(b), StageInit, loadByStreams)
}

func BenchmarkTargetTargetsStream(b *testing.B) {
	benchLoad(b, targetsBundle(b), StageTarget, loadByStreams)
}

func BenchmarkFullTargetsStream(b *testing.B) {
	benchLoad(b, targetsBundle(b), StageInit, loadByStreams)
}

// The passes of a load on their own, over the 20 parsed files of the large bundle. The files are
// parsed once: a pass leaves a valid file as it is.

func parsedLarge(b *testing.B) (*Meta, []*yaml.Node) {
	dir := largeDir(b)
	meta := &Meta{Files: []string{"", "databricks.yml"}, Refs: []string{""}}
	var docs []*yaml.Node
	for f := range benchFiles {
		p := filepath.Join(dir, fmt.Sprintf("jobs_%02d.yml", f))
		doc, err := parseFile(p)
		require.NoError(b, err)
		docs = append(docs, doc)
		meta.Files = append(meta.Files, p)
	}
	return meta, docs
}

// BenchmarkPassParse is the YAML library alone: the files read and parsed to nodes, one after another.
func BenchmarkPassParse(b *testing.B) {
	meta, _ := parsedLarge(b)
	b.ReportAllocs()
	for b.Loop() {
		for _, f := range meta.Files[2:] {
			_, err := parseFile(f)
			require.NoError(b, err)
		}
	}
}

// BenchmarkPassCheckTable is the per-file check of the node load: the walker over the flat schema.
func BenchmarkPassCheckTable(b *testing.B) {
	meta, docs := parsedLarge(b)
	b.ReportAllocs()
	for b.Loop() {
		for i, doc := range docs {
			diags, err := checkFile(meta, int32(i+2), doc)
			if err != nil || len(diags) > 0 {
				b.Fatal(diags, err)
			}
		}
	}
}

// BenchmarkPassDecodeGenerated is the generated decoder of the typed load on the same files: the
// check a file gets today, with the structs and metas it builds.
func BenchmarkPassDecodeGenerated(b *testing.B) {
	meta, docs := parsedLarge(b)
	b.ReportAllocs()
	for b.Loop() {
		for i, doc := range docs {
			d := &decoder{meta: meta, file: int32(i + 2), packed: true}
			d.decodeRoot(doc.Content[0], &config.Root{}, &RootMeta{})
			if len(d.diags) > 0 {
				b.Fatal(d.diags)
			}
		}
	}
}

// BenchmarkPassCheckReflect is the same check by a reflection walker with the fields of each struct
// type kept after the first use.
func BenchmarkPassCheckReflect(b *testing.B) {
	_, docs := parsedLarge(b)
	root := reflect.TypeFor[config.Root]()
	b.ReportAllocs()
	for b.Loop() {
		for _, doc := range docs {
			if n := reflectCheck(doc.Content[0], root); n != 0 {
				b.Fatal(n)
			}
		}
	}
}

// BenchmarkPassDecodeReflect decodes the files into the structs by reflection, with no meta.
func BenchmarkPassDecodeReflect(b *testing.B) {
	_, docs := parsedLarge(b)
	b.ReportAllocs()
	for b.Loop() {
		for _, doc := range docs {
			var cfg config.Root
			if n := reflectDecode(doc.Content[0], reflect.ValueOf(&cfg).Elem()); n != 0 {
				b.Fatal(n)
			}
		}
	}
}

// BenchmarkPassMergeNodes is the merge of the 20 checked files as nodes, and BenchmarkPassDecodeMerged
// the one decode of the merged tree.
func BenchmarkPassMergeNodes(b *testing.B) {
	_, docs := parsedLarge(b)
	roots := make([]*yaml.Node, len(docs))
	b.ReportAllocs()
	for b.Loop() {
		for i, doc := range docs {
			roots[i] = doc.Content[0]
		}
		var m nodeMerger
		m.merge(roots, schemaRoot, scAppend, 0)
	}
}

func BenchmarkPassDecodeMerged(b *testing.B) {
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
		d.decodeRoot(tree, &config.Root{}, &RootMeta{})
	}
}

// BenchmarkPassMergeTyped is the typed merge of the 20 decoded files.
func BenchmarkPassMergeTyped(b *testing.B) {
	meta, docs := parsedLarge(b)
	cfgs := make([]*config.Root, len(docs))
	metas := make([]*RootMeta, len(docs))
	b.ReportAllocs()
	for b.Loop() {
		b.StopTimer()
		for i, doc := range docs {
			d := &decoder{meta: meta, file: int32(i + 2), packed: true}
			cfgs[i], metas[i] = &config.Root{}, &RootMeta{}
			d.decodeRoot(doc.Content[0], cfgs[i], metas[i])
		}
		b.StartTimer()
		acc, accMeta := &config.Root{}, &RootMeta{}
		for i := range cfgs {
			mergeRoot(acc, accMeta, cfgs[i], metas[i])
		}
	}
}

// structFields are the JSON keys of a struct type and the index path of each, kept per type.
var structFields sync.Map

func fieldsOf(t reflect.Type) map[string][]int {
	if v, ok := structFields.Load(t); ok {
		return v.(map[string][]int)
	}
	out := map[string][]int{}
	for _, f := range reflect.VisibleFields(t) {
		if f.Anonymous || !f.IsExported() {
			continue
		}
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if name == "" || name == "-" {
			continue
		}
		if _, dup := out[name]; !dup {
			out[name] = f.Index
		}
	}
	structFields.Store(t, out)
	return out
}

// reflectCheck counts the unknown fields and the values of the wrong kind of a node against a type.
func reflectCheck(n *yaml.Node, t reflect.Type) int {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	n = deref(n)
	if isNull(n) {
		return 0
	}
	bad := 0
	switch t.Kind() {
	case reflect.Struct:
		if n.Kind != yaml.MappingNode {
			return 1
		}
		fields := fieldsOf(t)
		for i := 0; i+1 < len(n.Content); i += 2 {
			index, ok := fields[n.Content[i].Value]
			if !ok {
				bad++
				continue
			}
			bad += reflectCheck(n.Content[i+1], t.FieldByIndex(index).Type)
		}
	case reflect.Map:
		if n.Kind != yaml.MappingNode {
			return 1
		}
		for i := 0; i+1 < len(n.Content); i += 2 {
			bad += reflectCheck(n.Content[i+1], t.Elem())
		}
	case reflect.Slice:
		if n.Kind != yaml.SequenceNode {
			return 1
		}
		for _, c := range n.Content {
			bad += reflectCheck(c, t.Elem())
		}
	case reflect.Interface:
	case reflect.String:
		if _, ok := scalarText(n); n.Kind != yaml.ScalarNode || !ok {
			return 1
		}
	case reflect.Bool:
		if _, ok := boolValue(n.Value); n.Kind != yaml.ScalarNode || !ok && !isPureRef(n.Value) {
			return 1
		}
	default:
		// a number
		if _, ok := intValue(n.Value); n.Kind != yaml.ScalarNode || !ok && !isPureRef(n.Value) {
			return 1
		}
	}
	return bad
}

// reflectDecode sets v from a node and counts what it could not place.
func reflectDecode(n *yaml.Node, v reflect.Value) int {
	n = deref(n)
	if isNull(n) {
		return 0
	}
	t := v.Type()
	bad := 0
	switch t.Kind() {
	case reflect.Pointer:
		v.Set(reflect.New(t.Elem()))
		return reflectDecode(n, v.Elem())
	case reflect.Struct:
		if n.Kind != yaml.MappingNode {
			return 1
		}
		fields := fieldsOf(t)
		for i := 0; i+1 < len(n.Content); i += 2 {
			index, ok := fields[n.Content[i].Value]
			if !ok {
				bad++
				continue
			}
			f, err := v.FieldByIndexErr(index)
			if err != nil {
				// an embedded pointer that is not set
				bad++
				continue
			}
			bad += reflectDecode(n.Content[i+1], f)
		}
	case reflect.Map:
		if n.Kind != yaml.MappingNode {
			return 1
		}
		v.Set(reflect.MakeMapWithSize(t, len(n.Content)/2))
		for i := 0; i+1 < len(n.Content); i += 2 {
			e := reflect.New(t.Elem()).Elem()
			bad += reflectDecode(n.Content[i+1], e)
			v.SetMapIndex(reflect.ValueOf(n.Content[i].Value).Convert(t.Key()), e)
		}
	case reflect.Slice:
		if n.Kind != yaml.SequenceNode {
			return 1
		}
		v.Set(reflect.MakeSlice(t, len(n.Content), len(n.Content)))
		for i, c := range n.Content {
			bad += reflectDecode(c, v.Index(i))
		}
	case reflect.Interface:
		d := decoder{meta: &Meta{}}
		v.Set(reflect.ValueOf(d.anyValue(n)))
	case reflect.String:
		text, ok := scalarText(n)
		if !ok {
			return 1
		}
		v.SetString(text)
	case reflect.Bool:
		x, _ := boolValue(n.Value)
		v.SetBool(x)
	case reflect.Float32, reflect.Float64:
		var fm FieldMeta
		d := decoder{check: true}
		x, _ := d.float(n, &fm)
		v.SetFloat(x)
	default:
		x, ok := intValue(n.Value)
		if !ok && !isPureRef(n.Value) {
			return 1
		}
		v.SetInt(x)
	}
	return bad
}

// BenchmarkPassTokenize is the event stream of the 20 files, and BenchmarkPassDecodeStream the generated
// stream decoder over them: together the per-file work of the stream load.
func BenchmarkPassTokenize(b *testing.B) {
	meta, _ := parsedLarge(b)
	b.ReportAllocs()
	for b.Loop() {
		for _, f := range meta.Files[2:] {
			require.NoError(b, readStream(f).err)
		}
	}
}

func BenchmarkPassDecodeStream(b *testing.B) {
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
			d.sdecodeRoot(0, &config.Root{}, &RootMeta{})
			if len(d.diags) > 0 {
				b.Fatal(d.diags)
			}
		}
	}
}
