package main

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"

	"github.com/databricks/cli/bundle/spec/engine"
	"github.com/databricks/cli/bundle/spec/interp"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
)

// A recording is what the old pipeline gave for one pair at one stage: its config as the comparison
// reads it and its diagnostics, written by -record and read back by -replay as the old side, so the
// comparison runs without the old pipeline. The values of the run that differ from run to run are
// written as names: the folder of the copy as $ROOT, the fake workspace as $HOST, the commit of the
// copy's repository as $COMMIT and the repository as $REPO.

var (
	// recordDir is the folder -record writes the recordings of the run to, "" for none.
	recordDir string
	// replayDir is the folder -replay reads the old side from, "" to run the old pipeline.
	replayDir string
)

type recording struct {
	// Source is the hash of the bundle's files the recording was made from (sourceHash).
	Source      string            `json:"source"`
	Config      any               `json:"config"`
	Diagnostics []recordedDiag    `json:"diagnostics,omitempty"`
	Error       string            `json:"error,omitempty"`
	Panic       string            `json:"panic,omitempty"`
	Python      map[string]pyFile `json:"python,omitempty"`
}

type recordedDiag struct {
	Severity diag.Severity `json:"severity"`
	Summary  string        `json:"summary"`
	Detail   string        `json:"detail,omitempty"`
	// Paths are the text of each path, or its segments when the text does not parse back to it
	// (a key such as "*"): pathSegment lists.
	Paths     []any           `json:"paths,omitempty"`
	Locations []diag.Location `json:"locations,omitempty"`
	ID        diag.ID         `json:"id,omitempty"`
}

// pyFile is the run of one Python phase; the files are JSON text, kept as strings so that the names
// of the run apply to them too.
type pyFile struct {
	Input       string `json:"input"`
	Output      string `json:"output,omitempty"`
	Locations   string `json:"locations,omitempty"`
	Diagnostics string `json:"diagnostics,omitempty"`
}

// oldSide is the old pipeline's result for a pair: a run of it, or with -replay the recording.
type oldSide struct {
	cfg              any
	diags            diag.Diagnostics
	err              error
	pyLoad, pyMutate *interp.PythonRun
}

// runNames are the values of a run that a recording names.
type runNames struct {
	root, host, commit string
}

// repoRoot is the absolute folder of the repository (-root): the files of the Python package that
// the Python phases name are under it, and a recording names it $REPO.
var repoRoot string

func (n runNames) replacer(toNames bool) *strings.Replacer {
	pairs := [][2]string{{filepath.ToSlash(n.root), "$ROOT"}, {n.host, "$HOST"}, {filepath.ToSlash(repoRoot), "$REPO"}}
	if n.commit != "" {
		pairs = append(pairs, [2]string{n.commit, "$COMMIT"})
	}
	var args []string
	for _, p := range pairs {
		if toNames {
			args = append(args, p[0], p[1])
		} else {
			args = append(args, p[1], p[0])
		}
	}
	return strings.NewReplacer(args...)
}

// recordFile is the file of a pair's recording: one folder per stage and output mode.
func recordFile(dir string, st engine.Stage, name string) string {
	mode := "typed"
	if encoderMode {
		mode = "encoder"
	}
	file := strings.NewReplacer("/", "__", string(filepath.Separator), "__").Replace(name) + ".json"
	return filepath.Join(dir, fmt.Sprintf("%s-%s", stageName(st), mode), file)
}

func stageName(st engine.Stage) string {
	switch st {
	case engine.StageLoad:
		return "load"
	case engine.StageTarget:
		return "target"
	default:
		return "init"
	}
}

// writeRecording writes the old side of a pair; a panic of the run is recorded and raised again.
func writeRecording(file, source string, names runNames, run func() oldSide) oldSide {
	rec := recording{Source: source}
	var side oldSide
	func() {
		defer func() {
			if r := recover(); r != nil {
				rec.Panic = fmt.Sprint(r)
			}
		}()
		side = run()
	}()
	if rec.Panic == "" {
		cfg, err := toAny(side.cfg)
		if err != nil {
			panic(fmt.Sprintf("record %s: %v", file, err))
		}
		rec.Config = cfg
		if side.err != nil {
			rec.Error = side.err.Error()
		}
		for _, d := range side.diags {
			rd := recordedDiag{Severity: d.Severity, Summary: d.Summary, Detail: d.Detail, Locations: d.Locations, ID: d.ID}
			for _, p := range d.Paths {
				rd.Paths = append(rd.Paths, recordPath(p))
			}
			rec.Diagnostics = append(rec.Diagnostics, rd)
		}
		for phase, r := range map[string]*interp.PythonRun{"load_resources": side.pyLoad, "apply_mutators": side.pyMutate} {
			if r == nil {
				continue
			}
			if rec.Python == nil {
				rec.Python = map[string]pyFile{}
			}
			rec.Python[phase] = pyFile{Input: string(r.Input), Output: string(r.Output), Locations: string(r.Locations), Diagnostics: string(r.Diagnostics)}
		}
	}
	buf, err := json.MarshalIndent(rec, "", " ")
	if err != nil {
		panic(fmt.Sprintf("record %s: %v", file, err))
	}
	buf = []byte(names.replacer(true).Replace(string(buf)))
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		panic(err)
	}
	if err := os.WriteFile(file, append(buf, '\n'), 0o644); err != nil {
		panic(err)
	}
	if rec.Panic != "" {
		panic(rec.Panic)
	}
	return side
}

// errNoRecording is the error of a pair the replay folder has no recording for.
var errNoRecording = errors.New("no recording of the old pipeline")

// errStaleRecording is the error of a pair whose bundle changed since its recording was made.
var errStaleRecording = errors.New("the bundle changed since the old pipeline's side was recorded")

// readRecording reads the old side of a pair; a recorded panic is raised again.
func readRecording(file, source string, names runNames) (oldSide, error) {
	buf, err := readReplayFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return oldSide{}, errNoRecording
	}
	if err != nil {
		return oldSide{}, err
	}
	var rec recording
	if err := json.Unmarshal([]byte(names.replacer(false).Replace(string(buf))), &rec); err != nil {
		return oldSide{}, fmt.Errorf("%s: %w", file, err)
	}
	if rec.Source != source {
		return oldSide{}, errStaleRecording
	}
	if rec.Panic != "" {
		panic(rec.Panic)
	}
	side := oldSide{cfg: rec.Config}
	if rec.Error != "" {
		side.err = errors.New(rec.Error)
	}
	for _, rd := range rec.Diagnostics {
		d := diag.Diagnostic{Severity: rd.Severity, Summary: rd.Summary, Detail: rd.Detail, Locations: rd.Locations, ID: rd.ID}
		for _, rp := range rd.Paths {
			p, err := readPath(rp)
			if err != nil {
				return oldSide{}, fmt.Errorf("%s: path %v: %w", file, rp, err)
			}
			d.Paths = append(d.Paths, p)
		}
		side.diags = append(side.diags, d)
	}
	if r, ok := rec.Python["load_resources"]; ok {
		side.pyLoad = r.run()
	}
	if r, ok := rec.Python["apply_mutators"]; ok {
		side.pyMutate = r.run()
	}
	return side, nil
}

// readReplayFile reads a file of the replay folder, or of the archive the replay names (a
// .tar.gz of such a folder, read once).
func readReplayFile(file string) ([]byte, error) {
	if !strings.HasSuffix(replayDir, ".tar.gz") {
		return os.ReadFile(file)
	}
	files, err := replayArchive()
	if err != nil {
		return nil, err
	}
	rel, err := filepath.Rel(replayDir, file)
	if err != nil {
		return nil, err
	}
	buf, ok := files[filepath.ToSlash(rel)]
	if !ok {
		return nil, os.ErrNotExist
	}
	return buf, nil
}

var replayArchive = sync.OnceValues(func() (map[string][]byte, error) {
	f, err := os.Open(replayDir)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	files := map[string][]byte{}
	tr := tar.NewReader(zr)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return files, nil
		}
		if err != nil {
			return nil, err
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		buf, err := io.ReadAll(tr)
		if err != nil {
			return nil, err
		}
		files[path.Clean(h.Name)] = buf
	}
})

// sourceHash is a hash of the files of a bundle folder, by their paths and contents, so that a
// recording of an older version of the bundle is not taken for the bundle as it is.
func sourceHash(dir string) (string, error) {
	h := sha256.New()
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		fmt.Fprintf(h, "%s\x00%d\x00", filepath.ToSlash(rel), len(data))
		h.Write(data)
		return nil
	})
	return hex.EncodeToString(h.Sum(nil)), err
}

func (f pyFile) run() *interp.PythonRun {
	return &interp.PythonRun{Input: []byte(f.Input), Output: []byte(f.Output), Locations: []byte(f.Locations), Diagnostics: []byte(f.Diagnostics)}
}

// recordPath is a path as a recording holds it: nil, its text, or its segments.
func recordPath(p *structpath.PathNode) any {
	if p == nil {
		return nil
	}
	text := p.String()
	if back, err := structpath.ParsePath(text); err == nil && back.String() == text && sameSegments(back, p) {
		return text
	}
	var segs []any
	for _, n := range p.AsSlice() {
		if i, ok := n.Index(); ok {
			segs = append(segs, map[string]any{"index": i})
		} else if k, v, ok := n.KeyValue(); ok {
			segs = append(segs, map[string]any{"key": k, "value": v})
		} else if s, ok := n.DotString(); ok {
			segs = append(segs, map[string]any{"dot": s})
		} else if s, ok := n.BracketString(); ok {
			segs = append(segs, map[string]any{"bracket": s})
		}
	}
	return segs
}

func sameSegments(a, b *structpath.PathNode) bool {
	x, y := a.AsSlice(), b.AsSlice()
	if len(x) != len(y) {
		return false
	}
	for i := range x {
		xi, xok := x[i].Index()
		yi, yok := y[i].Index()
		xs, _ := x[i].StringKey()
		ys, _ := y[i].StringKey()
		if xok != yok || xi != yi || xs != ys || x[i].IsDotString() != y[i].IsDotString() {
			return false
		}
	}
	return true
}

// readPath is the path recordPath wrote.
func readPath(rp any) (*structpath.PathNode, error) {
	switch x := rp.(type) {
	case nil:
		return nil, nil
	case string:
		return structpath.ParsePath(x)
	case []any:
		var p *structpath.PathNode
		for _, seg := range x {
			m, ok := seg.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("segment %v", seg)
			}
			switch {
			case m["index"] != nil:
				p = structpath.NewIndex(p, int(m["index"].(float64)))
			case m["value"] != nil:
				p = structpath.NewKeyValue(p, m["key"].(string), m["value"].(string))
			case m["dot"] != nil:
				p = structpath.NewDotString(p, m["dot"].(string))
			case m["bracket"] != nil:
				p = structpath.NewBracketString(p, m["bracket"].(string))
			default:
				return nil, fmt.Errorf("segment %v", seg)
			}
		}
		return p, nil
	}
	return nil, fmt.Errorf("path %v", rp)
}
