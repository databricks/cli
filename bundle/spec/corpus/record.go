package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/databricks/cli/bundle/spec/engine"
	"github.com/databricks/cli/bundle/spec/interp"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
)

// A recording is what the old pipeline gave for one pair at one stage: its config as the comparison
// reads it and its diagnostics, written by -record and read back by -replay as the old side, so the
// comparison runs without the old pipeline. The values of the run that differ from run to run are
// written as names: the folder of the copy as $ROOT, the fake workspace as $HOST and the commit of the
// copy's repository as $COMMIT.

var (
	// recordDir is the folder -record writes the recordings of the run to, "" for none.
	recordDir string
	// replayDir is the folder -replay reads the old side from, "" to run the old pipeline.
	replayDir string
)

type recording struct {
	Config      any               `json:"config"`
	Diagnostics []recordedDiag    `json:"diagnostics,omitempty"`
	Error       string            `json:"error,omitempty"`
	Panic       string            `json:"panic,omitempty"`
	Python      map[string]pyFile `json:"python,omitempty"`
}

type recordedDiag struct {
	Severity  diag.Severity   `json:"severity"`
	Summary   string          `json:"summary"`
	Detail    string          `json:"detail,omitempty"`
	Paths     []*string       `json:"paths,omitempty"`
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

func (n runNames) replacer(toNames bool) *strings.Replacer {
	pairs := [][2]string{{filepath.ToSlash(n.root), "$ROOT"}, {n.host, "$HOST"}}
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
func writeRecording(file string, names runNames, run func() oldSide) oldSide {
	var rec recording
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
				if p == nil {
					rd.Paths = append(rd.Paths, nil)
					continue
				}
				s := p.String()
				rd.Paths = append(rd.Paths, &s)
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

// readRecording reads the old side of a pair; a recorded panic is raised again.
func readRecording(file string, names runNames) (oldSide, error) {
	buf, err := os.ReadFile(file)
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
	if rec.Panic != "" {
		panic(rec.Panic)
	}
	side := oldSide{cfg: rec.Config}
	if rec.Error != "" {
		side.err = errors.New(rec.Error)
	}
	for _, rd := range rec.Diagnostics {
		d := diag.Diagnostic{Severity: rd.Severity, Summary: rd.Summary, Detail: rd.Detail, Locations: rd.Locations, ID: rd.ID}
		for _, s := range rd.Paths {
			if s == nil {
				d.Paths = append(d.Paths, nil)
				continue
			}
			p, err := structpath.ParsePath(*s)
			if err != nil {
				return oldSide{}, fmt.Errorf("%s: path %q: %w", file, *s, err)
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

func (f pyFile) run() *interp.PythonRun {
	return &interp.PythonRun{Input: []byte(f.Input), Output: []byte(f.Output), Locations: []byte(f.Locations), Diagnostics: []byte(f.Diagnostics)}
}
