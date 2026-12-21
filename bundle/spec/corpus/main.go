// Command corpus runs the old bundle pipeline and the new engine over every bundle of the acceptance
// corpus, and reports where they differ. It is the oracle of the spec: a difference is either a bug
// in the engine or a documented, deliberate change (a Δn in the spec).
//
//	go run ./bundle/spec/corpus -stage init -out /tmp/spec-corpus
//
// Each (bundle, target) pair is copied to a temp folder, with every host replaced by a local server
// that serves only the current user, so nothing reaches a workspace. The old pipeline runs in
// process up to the stage: load (files merged, DefaultMutators), target (target selected), or init
// (Initialize, with the current user set). The new engine runs to the same cut point. The configs
// are compared as JSON and the diagnostics by severity and path. The JSON is json.Marshal of the
// typed tree of each side, or with -encoder the text "bundle validate -o json" prints: the old
// side's through its dynamic value, the new side's from the generated encoder. Differences are grouped into
// classes (the path pattern and the kind of difference), so the work can be ordered.
//
// The tool writes report.json and report.txt to the -out folder. It is test tooling: it uses
// reflection to name the map keys in a difference, which the engine itself never does.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/mutator"
	"github.com/databricks/cli/bundle/config/variable"
	"github.com/databricks/cli/bundle/direct/dresources"
	bundleenv "github.com/databricks/cli/bundle/env"
	"github.com/databricks/cli/bundle/internal/bundletest"
	"github.com/databricks/cli/bundle/phases"
	"github.com/databricks/cli/bundle/spec/engine"
	"github.com/databricks/cli/bundle/spec/interp"
	"github.com/databricks/cli/internal/build"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/dbr"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/git"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/service/iam"
	"go.yaml.in/yaml/v4"
)

// rootNames are the bundle root file names, as the loader looks for them.
var rootNames = map[string]bool{"databricks.yml": true, "databricks.yaml": true, "bundle.yml": true, "bundle.yaml": true}

// testUser is the current user the fake workspace serves. Both sides receive it through their own
// calls: the old pipeline through its current user call, the engine through its effect input.
var testUser = &iam.User{UserName: "steve@example.com", DisplayName: "Steve", Id: "1"}

// pair is one bundle under one target.
type pair struct {
	dir    string // the bundle in the acceptance corpus
	rel    string // dir relative to the root of the corpus, for the report
	target string // "" for a bundle without targets
	// in are the inputs the bundle declares (inputs.json), nil when it has none.
	in *bundleInputs
}

// result is the comparison of one pair at one stage.
type result struct {
	Name      string `json:"name"`
	Status    string `json:"status"` // clean, differ, skipped, panic, stale
	Skip      string `json:"skip,omitempty"`
	ErrorPair bool   `json:"errorPair,omitempty"` // the old side reports an error: diagnostics only
	Diffs     []diff `json:"-"`
	// Expected are the Δn markers of the expected differences of the pair (expected.go)
	Expected []string `json:"expected,omitempty"`
	// Unsupported counts the fields the interpreter left out, by reason (side interp only).
	Unsupported map[string]int `json:"unsupported,omitempty"`
	// InterpOnly marks a pair the old pipeline cannot be driven for (inputs.json lets): the
	// interpreter's output is compared with the expected file of the bundle.
	InterpOnly bool `json:"interpOnly,omitempty"`
	// Stop is the stop point the interpreter's Initialize ended at (spec G5): the tree of such an error
	// pair is compared too.
	Stop string `json:"stop,omitempty"`
}

// diff is one difference of the configs (JSON) or of the diagnostics.
type diff struct {
	Class   string // kind and path pattern
	Old     string
	New     string
	Message string
}

// class groups the differences that have the same kind and path pattern.
type class struct {
	Key      string   `json:"key"`
	Kind     string   `json:"kind"`
	Pattern  string   `json:"pattern"`
	Count    int      `json:"count"`
	Pairs    int      `json:"pairs"`
	Examples []string `json:"examples"`
}

func main() {
	root := flag.String("root", ".", "the repository root")
	stage := flag.String("stage", "init", "the cut point: load, target or init")
	out := flag.String("out", "/tmp/spec-corpus", "the folder for report.json and report.txt")
	jobs := flag.Int("j", runtime.NumCPU(), "pairs run in parallel")
	filter := flag.String("filter", "", "only bundles whose path matches this regexp")
	flag.BoolVar(&strictProjection, "strict", false, "side interp: report a scalar the config types convert, or a value they drop, as a difference")
	bundles := flag.String("bundles", filepath.Join("acceptance", "bundle"), "the folder of the bundles (relative to the root, or absolute): the acceptance corpus, or bundle/spec/testdata")
	verbose := flag.Bool("v", false, "print every difference of every pair that differs")
	flag.BoolVar(&updateExpected, "update", false, "write the expected file of every interpreter-only pair (inputs.json lets) from the interpreter's output")
	flag.BoolVar(&errorTrees, "error-trees", false, "side interp: compare the tree of every error pair too, not only of those that end at a stop point (spec G5): a measure of how far the tree after an error is Go's")
	flag.BoolVar(&dumpSides, "dump", false, "write the config and the diagnostics of both sides of every pair to the -out folder (use with -filter)")
	flag.BoolVar(&encoderMode, "encoder", false, "compare the JSON \"bundle validate -o json\" prints, not json.Marshal of the typed trees (old: the typed tree converted through its dynamic value; side typed: the generated encoder; side interp: the interpreter's tree converted the way the old side's is)")
	flag.StringVar(&recordDir, "record", "", "write the old side of every pair to this folder (one file per pair, stage and -encoder), for -replay")
	flag.StringVar(&replayDir, "replay", "", "read the old side of every pair from this folder (written by -record), or from a .tar.gz of it, instead of running the old pipeline")
	side := flag.String("side", sideTyped, "typed: old vs typed engine; interp: old vs interpreter; vs-typed: typed engine vs interpreter; old: the old pipeline only (with -record)")
	flag.Parse()
	if err := run(*root, *stage, *out, *jobs, *filter, *side, *bundles, *verbose); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(root, stage, out string, jobs int, filter, side, bundles string, verbose bool) error {
	st, err := parseStage(stage)
	if err != nil {
		return err
	}
	if side != sideTyped && side != sideInterp && side != sideVsTyped && side != sideOld {
		return fmt.Errorf("unknown side %q: want typed, interp, vs-typed or old", side)
	}
	if side == sideOld && recordDir == "" {
		return errors.New("-side old only writes recordings: use it with -record")
	}
	if encoderMode && side == sideVsTyped {
		return errors.New("-encoder compares a side with the old pipeline: use it with -side typed or -side interp")
	}
	var specSrc string
	if side == sideInterp || side == sideVsTyped {
		b, err := os.ReadFile(filepath.Join(root, "bundle", "spec", "initialize.dspec"))
		if err != nil {
			return err
		}
		specSrc = string(b)
	}
	if !filepath.IsAbs(bundles) {
		bundles = filepath.Join(root, bundles)
	}
	if repoRoot, err = filepath.Abs(root); err != nil {
		return err
	}
	pythonRoot = root
	pairs, err := discover(bundles, filter)
	if err != nil {
		return err
	}
	host, closeSrv := fakeWorkspace(testUser)
	defer closeSrv()
	// The old pipeline reads the workspace and the environment from these. Its file cache of the current
	// user is off: it is keyed by the host and outlives the run, and the port of a fake workspace of an
	// earlier run (with another user, inputs.json user_name) may be this run's.
	for k, v := range map[string]string{"DATABRICKS_HOST": host, "DATABRICKS_TOKEN": "dapi-offline-test", "DATABRICKS_CONFIG_FILE": filepath.Join(out, "no-such-cfg"), "DATABRICKS_CACHE_ENABLED": "false"} {
		if err := os.Setenv(k, v); err != nil {
			return err
		}
	}

	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	dumpDir = out
	results := make([]result, len(pairs))
	ch := make(chan int)
	var wg sync.WaitGroup
	for range jobs {
		wg.Go(func() {
			for i := range ch {
				results[i] = comparePair(pairs[i], st, host, side, specSrc)
			}
		})
	}
	for i := range pairs {
		ch <- i
	}
	close(ch)
	wg.Wait()

	if verbose {
		for _, r := range results {
			if r.Status == "clean" {
				continue
			}
			fmt.Printf("== %s: %s %s\n", r.Name, r.Status, r.Skip)
			for _, d := range r.Diffs {
				fmt.Printf("   %s\n      old=%s\n      new=%s %s\n", d.Class, d.Old, d.New, d.Message)
			}
		}
	}
	rep := summarize(stage, pairs, results)
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	buf, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(out, "report.json"), buf, 0o644); err != nil {
		return err
	}
	text := renderText(rep)
	if side == sideInterp {
		// the rules of the spec that no pair of this run exercised
		un := firings.unfired()
		text += fmt.Sprintf("\nrules that never fired (%d of %d):\n  %s\n", len(un), len(firings.rules), strings.Join(un, "\n  "))
		// fired.json: the rules of the stage and how often each fired, for bundle/spec/firing.py
		fired, err := json.MarshalIndent(map[string]any{"rules": firings.rules, "fired": firings.fired}, "", "  ")
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(out, "fired.json"), fired, 0o644); err != nil {
			return err
		}
	}
	if err := os.WriteFile(filepath.Join(out, "report.txt"), []byte(text), 0o644); err != nil {
		return err
	}
	fmt.Print(text[:min(len(text), 1200)])
	fmt.Printf("\nreport: %s\n", filepath.Join(out, "report.txt"))
	if rep.Stale > 0 {
		return fmt.Errorf("%d pairs have a stale recording of the old pipeline: see bundle/spec/testdata/old_pipeline/README.md", rep.Stale)
	}
	return nil
}

func parseStage(s string) (engine.Stage, error) {
	switch s {
	case "load":
		return engine.StageLoad, nil
	case "target":
		return engine.StageTarget, nil
	case "init":
		return engine.StageInit, nil
	}
	return 0, fmt.Errorf("unknown stage %q: want load, target or init", s)
}

// discover lists the bundles under dir, one pair per target (or one pair with no target).
func discover(dir, filter string) ([]pair, error) {
	re, err := regexp.Compile(filter)
	if err != nil {
		return nil, err
	}
	var pairs []pair
	err = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			// A folder with an inputs file is one test bundle, whatever is below it: its root file may be
			// in a folder of its own, or missing.
			in, err := readInputs(p)
			if err != nil || in == nil {
				return err
			}
			rel, _ := filepath.Rel(dir, p)
			if re.MatchString(rel) {
				pairs = append(pairs, inputPairs(p, rel, in)...)
			}
			return filepath.SkipDir
		}
		if !rootNames[d.Name()] {
			return nil
		}
		bdir := filepath.Dir(p)
		rel, _ := filepath.Rel(dir, bdir)
		if !re.MatchString(rel) {
			return nil
		}
		for _, t := range targetsOf(p) {
			pairs = append(pairs, pair{dir: bdir, rel: rel, target: t})
		}
		return nil
	})
	slices.SortFunc(pairs, func(a, b pair) int {
		if c := strings.Compare(a.rel, b.rel); c != 0 {
			return c
		}
		return strings.Compare(a.target, b.target)
	})
	return pairs, err
}

// targetsOf are the targets a bundle is run under: the ones of its root file, or the default target
// DefineDefaultTarget creates when it has none. A root file the loader rejects has no targets here: the
// comparison reports the error.
func targetsOf(rootFile string) []string {
	targets, _ := targetNames(rootFile)
	if len(targets) == 0 {
		return []string{"default"}
	}
	return targets
}

// inputPairs are the pairs of a test bundle with an inputs file: one per target of its root file, or
// the single run its inputs describe (a target flag, or a run that finds its root itself).
func inputPairs(dir, rel string, in *bundleInputs) []pair {
	if in.Target != nil || in.Environment != "" {
		// the run of a command line: the bundle target flag is what the root command reads from it
		target, err := in.targetFlag()
		if err != nil {
			panic(fmt.Sprintf("%s: %v", rel, err))
		}
		return []pair{{dir: dir, rel: rel, target: target, in: in}}
	}
	if in.discovers() {
		return []pair{{dir: dir, rel: rel, in: in}}
	}
	var pairs []pair
	for _, name := range config.FileNames {
		p := filepath.Join(dir, in.Root, name)
		if _, err := os.Stat(p); err != nil {
			continue
		}
		for _, t := range targetsOf(p) {
			pairs = append(pairs, pair{dir: dir, rel: rel, target: t, in: in})
		}
		break
	}
	if len(pairs) == 0 {
		pairs = []pair{{dir: dir, rel: rel, in: in}}
	}
	return pairs
}

// targetNames are the keys of the root file's targets section (or of its old name), sorted.
func targetNames(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var doc struct {
		Targets      map[string]yaml.Node `yaml:"targets"`
		Environments map[string]yaml.Node `yaml:"environments"`
	}
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	var names []string
	for k := range doc.Targets {
		names = append(names, k)
	}
	if len(doc.Targets) == 0 {
		// the old name of the section
		for k := range doc.Environments {
			names = append(names, k)
		}
	}
	slices.Sort(names)
	return names, nil
}

// fakeWorkspace serves the current user and nothing else: any other call is a 404, which the
// comparison reports as a call that needs a workspace.
func fakeWorkspace(user *iam.User) (string, func()) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/2.0/preview/scim/v2/Me" {
			w.Header().Set("Content-Type", "application/json")
			data, _ := json.Marshal(user)
			_, _ = w.Write(data)
			return
		}
		http.NotFound(w, r)
	}))
	return srv.URL, srv.Close
}

var hostLine = regexp.MustCompile(`(?m)^(\s*host:\s*).*$`)

// materialize copies a bundle into a temp folder, in a git repository of its own (the bundle is one
// folder below the repository root, so bundle_root_path is not ".") and points its hosts at the fake
// workspace. It returns the bundle folder; the repository is its parent.
func materialize(src, host string) (string, error) {
	root, err := os.MkdirTemp("", "spec-corpus-")
	if err != nil {
		return "", err
	}
	dst := filepath.Join(root, "bundle")
	if err := os.Mkdir(dst, 0o755); err != nil {
		return "", err
	}
	if err := initRepo(root); err != nil {
		return "", err
	}
	err = filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if ext := filepath.Ext(p); ext == ".yml" || ext == ".yaml" {
			data = hostLine.ReplaceAll(data, []byte("${1}"+host))
		}
		return os.WriteFile(target, data, 0o644)
	})
	if err != nil {
		return "", err
	}
	return dst, commitAll(root)
}

// initRepo makes root a git repository on main, with a fixed origin, so the git effect is set.
func initRepo(root string) error {
	for _, args := range [][]string{
		{"init", "-q"},
		{"symbolic-ref", "HEAD", "refs/heads/main"},
		{"remote", "add", "origin", "https://git.example.test/corpus/bundles.git"},
	} {
		if out, err := exec.Command("git", append([]string{"-C", root}, args...)...).CombinedOutput(); err != nil {
			return fmt.Errorf("git %v: %w: %s", args, err, out)
		}
	}
	return nil
}

// commitAll commits the copied files, so the repository has a latest commit.
func commitAll(root string) error {
	for _, args := range [][]string{
		{"add", "-A"},
		{"-c", "user.name=corpus", "-c", "user.email=corpus@example.test", "commit", "-q", "-m", "corpus", "--allow-empty"},
	} {
		if out, err := exec.Command("git", append([]string{"-C", root}, args...)...).CombinedOutput(); err != nil {
			return fmt.Errorf("git %v: %w: %s", args, err, out)
		}
	}
	return nil
}

// repoInfo is the git effect of the bundle folder: what the old pipeline reads from the same
// repository (libs/git), given to the engine as its input.
func repoInfo(dir string) (*engine.GitInfo, error) {
	info, err := git.FetchRepositoryInfo(context.Background(), dir, nil)
	if err != nil {
		return nil, err
	}
	return &engine.GitInfo{Worktree: info.WorktreeRoot, Branch: info.CurrentBranch, Commit: info.LatestCommit, OriginURL: info.OriginURL}, nil
}

// usesScripts reports whether a YAML file of the bundle has a scripts section.
func usesScripts(dir string) bool {
	found := false
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if ext := filepath.Ext(p); ext != ".yml" && ext != ".yaml" {
			return nil
		}
		if data, err := os.ReadFile(p); err == nil && scriptsRe.Match(data) {
			found = true
		}
		return nil
	})
	return found
}

// usesPython reports whether a YAML file of the bundle has a python section, at the top level or under
// experimental (its old place, and experimental.pydabs before it): the old pipeline then runs the
// Python phases in initialize.
func usesPython(dir string) bool {
	found := false
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if ext := filepath.Ext(p); ext != ".yml" && ext != ".yaml" {
			return nil
		}
		if data, err := os.ReadFile(p); err == nil && (pythonRe.Match(data) || experimentalRe.Match(data) && legacyPythonRe.Match(data)) {
			found = true
		}
		return nil
	})
	return found
}

var pythonRe = regexp.MustCompile(`(?m)^python:`)

// The python section under its old place, experimental.python (and experimental.pydabs before it).
var (
	experimentalRe = regexp.MustCompile(`(?m)^experimental:`)
	legacyPythonRe = regexp.MustCompile(`(?m)^\s+(python|pydabs):\s*$`)
)

// scriptsRe finds a scripts section, whose commands the old pipeline would run: the corpus skips
// those bundles (an effect the comparison does not model).
var scriptsRe = regexp.MustCompile(`(?m)^\s*scripts:`)

func comparePair(p pair, st engine.Stage, host, side, specSrc string) (res result) {
	res.Name = p.rel + "/" + p.target
	if p.target == "" {
		res.Name = p.rel
	}
	if usesScripts(p.dir) && (p.in == nil || p.in.ScriptExit == nil) {
		res.Status, res.Skip = "skipped", "scripts section runs commands"
		return res
	}
	python := usesPython(p.dir)
	if python && st == engine.StageInit {
		if side != sideInterp && side != sideOld {
			res.Status, res.Skip = "skipped", "python section: the Python phases are compared with -side interp"
			return res
		}
		if replayDir == "" && pythonReady() != nil {
			res.Status, res.Skip = "skipped", "python section: no Python to run the phases with"
			return res
		}
	}
	user := testUser
	if p.in != nil && p.in.UserName != nil {
		// a pair with a user of its own has a workspace of its own
		user = &iam.User{UserName: *p.in.UserName, DisplayName: testUser.DisplayName, Id: testUser.Id}
		var closeSrv func()
		host, closeSrv = fakeWorkspace(user)
		defer closeSrv()
	}
	if p.in != nil && p.in.CLIVersion != "" {
		buildMu.Lock()
		defer buildMu.Unlock()
		was := build.GetInfo().Version
		build.SetBuildVersion(p.in.CLIVersion)
		defer build.SetBuildVersion(was)
	} else {
		buildMu.RLock()
		defer buildMu.RUnlock()
	}
	top, err := materialize(p.dir, host)
	if err != nil {
		res.Status, res.Skip = "skipped", "copy failed: "+err.Error()
		return res
	}
	defer os.RemoveAll(filepath.Dir(top))
	// dir is the folder of the bundle root file; start is where the run begins when it finds the root
	// itself (a test bundle with inputs may have its root in a folder of its own).
	dir, start := top, ""
	inputs := engine.Inputs{Command: "validate", Target: p.target, Host: host, User: user, Lookup: lookupAt(host)}
	if p.in != nil {
		dir = filepath.Join(top, p.in.Root)
		if p.in.discovers() {
			start = filepath.Join(top, p.in.StartDir)
		}
		if err := p.in.writeOverrides(dir); err != nil {
			res.Status, res.Skip = "skipped", "copy failed: "+err.Error()
			return res
		}
		inputs.Env, inputs.Vars, inputs.Flags = p.in.env(top), p.in.Vars, p.in.Flags
		inputs.ScriptExit, inputs.CLIVersion = p.in.ScriptExit, p.in.CLIVersion
		if p.in.Command != "" {
			inputs.Command = p.in.Command
		}
	}
	gitInfo, err := repoInfo(dir)
	if err != nil {
		res.Status, res.Skip = "skipped", "git: "+err.Error()
		return res
	}
	defer func() {
		if rec := recover(); rec != nil {
			res.Status, res.Skip = "panic", fmt.Sprint(rec)+"\n"+panicSite(debug.Stack())
		}
	}()
	if p.in != nil && len(p.in.Lets) > 0 {
		if side != sideInterp || st != engine.StageInit {
			res.Status, res.Skip = "skipped", "interpreter only: the old pipeline cannot be driven (run with -side interp -stage init)"
			return res
		}
		inputs.Git = gitInfo
		return interpOnly(p, res, specSrc, dir, top, inputs)
	}

	// The old side runs the phases as "bundle validate" does, so that is the command of both sides
	// unless the bundle names another.
	inputs.Git = gitInfo
	var oldCfg any
	var oldDiags diag.Diagnostics
	var oldErr error
	// the runs of the Python phases of the old side: the new side is given their files (spec §9)
	var pyLoad, pyMutate *interp.PythonRun
	if side == sideVsTyped {
		// The reference is the typed engine itself: the interpreter is compared with the compiled code.
		cfg, _, ds := engine.LoadAt(context.Background(), dir, st, inputs)
		oldCfg, oldDiags = cfg, plainDiags(ownedDiags(ds))
	} else {
		names := runNames{root: filepath.Dir(top), host: host}
		if gitInfo != nil {
			names.commit = gitInfo.Commit
		}
		source, err := sourceHash(p.dir)
		if err != nil {
			res.Status, res.Skip = "skipped", "source: "+err.Error()
			return res
		}
		var o oldSide
		switch {
		case replayDir != "":
			o, err = readRecording(recordFile(replayDir, st, res.Name), source, names)
			if err != nil {
				if errors.Is(err, errStaleRecording) {
					// a difference of its own: the comparison of the pair is not made
					res.Status = "stale"
					res.Diffs = []diff{{Class: "stale recording: the bundle changed since the old side was recorded", Message: res.Name}}
					return res
				}
				res.Status, res.Skip = "skipped", "replay: "+err.Error()
				return res
			}
		case recordDir != "":
			o = writeRecording(recordFile(recordDir, st, res.Name), source, names, func() oldSide {
				return runOldSide(dir, start, top, st, inputs, python)
			})
		default:
			o = runOldSide(dir, start, top, st, inputs, python)
		}
		oldCfg, oldDiags, oldErr, pyLoad, pyMutate = o.cfg, o.diags, o.err, o.pyLoad, o.pyMutate
		if side == sideOld {
			res.Status, res.Skip = "skipped", "recorded"
			return res
		}
	}
	if oldErr == nil && st == engine.StageInit && side != sideVsTyped {
		if skip := needsWorkspace(oldDiags); skip != "" {
			res.Status, res.Skip = "skipped", skip
			return res
		}
	}
	var newCfg any
	var newDiags engine.Diagnostics
	// marks are the Δ markers of the kernel statements that applied in the interpreter's run.
	var marks map[string]int
	// stop is the stop point the interpreter's Initialize ended at (spec G5).
	var stop string
	if side == sideInterp || side == sideVsTyped {
		interpDir := dir
		if start != "" {
			interpDir = start
		}
		tree, unsup, m, ds, at, err := runInterp(specSrc, interpDir, st, inputs, pyLoad, pyMutate)
		marks, stop = m, at
		if err != nil {
			res.Status, res.Skip = "skipped", "interp: "+err.Error()
			return res
		}
		newCfg, newDiags = tree, ds
		if side == sideVsTyped {
			newDiags = ownedDiags(ds)
		}
		res.Unsupported = unsup
	} else {
		cfg, meta, ds := engine.LoadAt(context.Background(), dir, st, inputs)
		newCfg, newDiags = cfg, ds
		if encoderMode && cfg != nil {
			tree, err := newJSONTree(cfg, meta)
			if err != nil {
				res.Status, res.Skip = "skipped", "encoder: "+err.Error()
				return res
			}
			newCfg = tree
		}
	}

	if dumpSides {
		dumpPair(res.Name, oldCfg, oldDiags, newCfg, newDiags)
	}
	// An error pair (the old side reports an error) compares diagnostics only: the old pipeline stops at
	// its first failing mutator, so the config it leaves is a partial state, not a contract (P1). An
	// error at a stop point of the spec is the exception (G5): the tree is defined there, and so are the
	// diagnostics, which are compared as a set.
	res.ErrorPair = hasError(oldDiags)
	if res.ErrorPair && stop != "" && side == sideInterp {
		res.Stop = stop
		res.Diffs, res.Expected = diagDiffs(oldDiags, newDiags, plainTree(newCfg), marks)
		if encoderMode {
			res.Diffs = append(res.Diffs, interpEncoderDiffs(oldCfg, newCfg)...)
		} else {
			res.Diffs = append(res.Diffs, interpDiffs(oldCfg, newCfg)...)
		}
	} else if res.ErrorPair {
		res.Diffs, res.Expected = errorDiffs(oldDiags, newDiags, plainTree(newCfg), marks)
		if errorTrees && side == sideInterp {
			res.Diffs = append(res.Diffs, interpDiffs(oldCfg, newCfg)...)
		}
	} else {
		diags, expected := diagDiffs(oldDiags, newDiags, plainTree(newCfg), marks)
		if len(expected) > 0 {
			// a config difference may be expected only where its marker was also reported
			withDiags := map[string]int{}
			maps.Copy(withDiags, marks)
			for _, m := range expected {
				withDiags["diagnostic "+m]++
			}
			marks = withDiags
		}
		var cfgDiffs []diff
		switch {
		case encoderMode && side == sideInterp:
			cfgDiffs = interpEncoderDiffs(oldCfg, newCfg)
		case encoderMode:
			walkJSON(reflect.TypeFor[config.Root](), reflect.TypeFor[config.Root](), nil, oldCfg, newCfg, &cfgDiffs)
		case side == sideTyped:
			cfgDiffs = configDiffs(oldCfg, newCfg.(*config.Root))
		default:
			cfgDiffs = interpDiffs(oldCfg, newCfg)
		}
		if side == sideVsTyped {
			cfgDiffs = ownedDiffs(cfgDiffs)
		}
		for _, d := range cfgDiffs {
			if e := expectedClass(d, marks); e != nil {
				expected = append(expected, e.marker)
				continue
			}
			res.Diffs = append(res.Diffs, d)
		}
		res.Diffs = append(res.Diffs, diags...)
		res.Expected = expected
	}
	res.Status = "clean"
	if len(res.Diffs) > 0 {
		res.Status = "differ"
	}
	return res
}

// errorTrees makes the comparison of an error pair include its tree (-error-trees).
var errorTrees bool

// updateExpected makes every interpreter-only pair write its expected file (-update).
var updateExpected bool

// interpOnly is the comparison of a pair the old pipeline cannot be driven for: the interpreter runs
// with the lets the bundle gives, and its diagnostics and config are compared with the expected file
// checked in with the bundle (expected.<target>.json; "default" for a bundle without targets). The
// folder of the run is written as $DIR and its workspace host as $HOST, and bundle.git is left out: it
// is the repository of the run.
func interpOnly(p pair, res result, specSrc, dir, top string, in engine.Inputs) result {
	res.InterpOnly = true
	it, err := interp.NewWithLets(specSrc, dir, engine.StageInit, in, p.in.Lets)
	if err != nil {
		res.Status, res.Skip = "skipped", "interp: "+err.Error()
		return res
	}
	tree, ds := it.Output()
	firings.add(it.RuleLines(), it.Fired)
	res.Unsupported = it.Unsupported
	if m, ok := tree.(map[string]any); ok {
		if b, ok := m["bundle"].(map[string]any); ok {
			delete(b, "git")
		}
	}
	var labels []string
	for _, d := range fromInterp(ds) {
		labels = append(labels, diagLabel(d.Diagnostic))
	}
	slices.Sort(labels)
	got, err := json.MarshalIndent(map[string]any{"diagnostics": labels, "config": tree}, "", "  ")
	if err != nil {
		res.Status, res.Skip = "skipped", "interp: "+err.Error()
		return res
	}
	// the folder and the fake workspace of the run are named, not written
	got = append([]byte(strings.NewReplacer(filepath.ToSlash(top), "$DIR", in.Host, "$HOST").Replace(string(got))), '\n')
	target := p.target
	if target == "" {
		target = "default"
	}
	file := filepath.Join(p.dir, "expected."+target+".json")
	if updateExpected {
		if err := os.WriteFile(file, got, 0o644); err != nil {
			res.Status, res.Skip = "skipped", "update: "+err.Error()
			return res
		}
	}
	want, err := os.ReadFile(file)
	res.Status = "clean"
	switch {
	case err != nil:
		res.Status = "differ"
		res.Diffs = []diff{{Class: "interpreter only: no expected file (run with -update)", Message: file}}
	case string(want) != string(got):
		res.Status = "differ"
		res.Diffs = []diff{{Class: "interpreter only: the output is not the expected file", Message: firstDifference(string(want), string(got))}}
	}
	return res
}

// firstDifference is the first line at which two texts differ, as "line N: want | got".
func firstDifference(want, got string) string {
	w, g := strings.Split(want, "\n"), strings.Split(got, "\n")
	for i := range min(len(w), len(g)) {
		if w[i] != g[i] {
			return fmt.Sprintf("line %d: %s | %s", i+1, strings.TrimSpace(w[i]), strings.TrimSpace(g[i]))
		}
	}
	return fmt.Sprintf("%d lines | %d lines", len(w), len(g))
}

// dumpSides makes every pair write both sides to dumpDir (-dump): the evidence for a spec change is
// the old pipeline's output on a bundle.
var (
	dumpSides bool
	dumpDir   string
)

// dumpPair writes the config and the diagnostics of the two sides of a pair as JSON.
func dumpPair(name string, oldCfg any, oldDiags diag.Diagnostics, newCfg any, newDiags engine.Diagnostics) {
	type side struct {
		Config      any      `json:"config"`
		Diagnostics []string `json:"diagnostics"`
	}
	sides := map[string]side{"old": {Config: oldCfg}, "new": {Config: newCfg}}
	o, n := sides["old"], sides["new"]
	for _, d := range oldDiags {
		o.Diagnostics = append(o.Diagnostics, diagLabel(d))
	}
	for _, d := range newDiags {
		n.Diagnostics = append(n.Diagnostics, fmt.Sprintf("%s (spec line %d)", diagLabel(d.Diagnostic), d.Rule.Line))
	}
	for k, v := range map[string]side{"old": o, "new": n} {
		buf, err := json.MarshalIndent(v, "", "  ")
		if err != nil {
			buf = []byte(err.Error())
		}
		file := filepath.Join(dumpDir, strings.NewReplacer("/", "__", string(filepath.Separator), "__").Replace(name)+"."+k+".json")
		_ = os.WriteFile(file, buf, 0o644)
	}
}

// panicSite is the part of a stack that names where a panic came from: the frames after the runtime's.
func panicSite(stack []byte) string {
	lines := strings.Split(string(stack), "\n")
	for i, l := range lines {
		if strings.HasPrefix(l, "panic(") {
			return strings.Join(lines[i+2:min(len(lines), i+10)], "\n")
		}
	}
	return ""
}

func hasError(ds diag.Diagnostics) bool {
	for _, d := range ds {
		if d.Severity == diag.Error {
			return true
		}
	}
	return false
}

// lookupAt is the lookup effect of the engine against the local server: the resolvers of the old
// pipeline with a client of that host, so a lookup fails on both sides with the same text.
func lookupAt(host string) engine.LookupFunc {
	return func(ctx context.Context, l *variable.Lookup) (string, error) {
		w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: host, Token: "dapi-offline-test"})
		if err != nil {
			return "", err
		}
		return l.Resolve(ctx, w)
	}
}

// runOldSide runs the old pipeline for a pair, with the runs of its Python phases.
func runOldSide(dir, start, top string, st engine.Stage, inputs engine.Inputs, python bool) oldSide {
	oldIn := inputs
	if python && st == engine.StageInit {
		// the old pipeline keeps the files of the Python process under this folder
		oldIn.Env = maps.Clone(inputs.Env)
		if oldIn.Env == nil {
			oldIn.Env = map[string]string{}
		}
		oldIn.Env[pythonTmpVar] = filepath.Join(filepath.Dir(top), "python-tmp")
	}
	var o oldSide
	o.cfg, o.diags, o.err = runOld(dir, start, st, oldIn)
	if python && st == engine.StageInit {
		o.pyLoad, o.pyMutate = pythonRuns(oldIn.Env[pythonTmpVar])
	}
	return o
}

// runOld runs the old pipeline to stage and returns its config as JSON-ready data and its
// diagnostics. The config is nil when the pipeline stops with an error before the stage. The inputs
// reach it the way a command gives them: the environment through the context, the flags through
// the calls the commands make (cmd/root/bundle.go configureBundle, cmd/bundle/utils ProcessBundleRet,
// cmd/bundle/deploy.go). start is the working directory of a run that finds its bundle root itself,
// "" for a run that is given dir.
func runOld(dir, start string, st engine.Stage, in engine.Inputs) (any, diag.Diagnostics, error) {
	// a mutator may print a note for the user (override_compute.go); it is not compared
	ctx := logdiag.InitContext(cmdio.MockDiscard(context.Background()))
	for k, v := range in.Env {
		ctx = env.Set(ctx, k, v) //nolint:fatcontext // one value per variable, set once before the run
	}
	ctx = dbr.DetectRuntime(ctx)
	logdiag.SetCollect(ctx, true)
	b, err := loadOld(ctx, dir, start)
	if err != nil {
		return nil, logdiag.FlushCollected(ctx), err
	}
	target := in.Target
	if target == "" {
		target, _ = bundleenv.Target(ctx)
	}
	switch {
	case st == engine.StageLoad:
		mutator.DefaultMutators(ctx, b)
	case target == "":
		phases.LoadDefaultTarget(ctx, b)
	default:
		phases.LoadNamedTarget(ctx, b, target)
	}
	if st == engine.StageInit && !logdiag.HasError(ctx) {
		bundle.ApplyFuncContext(ctx, b, func(ctx context.Context, b *bundle.Bundle) {
			if err := b.Config.InitializeVariables(in.Vars); err != nil {
				logdiag.LogError(ctx, err)
			}
		})
	}
	if st == engine.StageInit && !logdiag.HasError(ctx) {
		// the commands set these inside a mutator (ProcessOptions.InitFunc), so the typed value is kept
		bundle.ApplyFuncContext(ctx, b, func(_ context.Context, b *bundle.Bundle) {
			b.AllowStarInResourceKey = slices.Contains([]string{"destroy", "summary", "unbind"}, in.Command)
			b.AllowTerraformEngineConfig = slices.Contains([]string{"summary", "run"}, in.Command)
			for _, name := range []string{"compute-id", "cluster-id"} {
				if v, ok := in.Flags[name]; ok {
					b.Config.Bundle.ClusterId = v
				}
			}
		})
		phases.Initialize(ctx, b)
	}
	diags := logdiag.FlushCollected(ctx)
	if logdiag.HasError(ctx) && len(diags) == 0 {
		return nil, diags, errors.New("pipeline stopped")
	}
	if encoderMode {
		tree, err := oldJSONTree(b)
		return tree, diags, err
	}
	return &b.Config, diags, nil
}

// encoderMode compares the JSON output of the two sides, as "bundle validate -o json" builds it,
// where the default compares json.Marshal of the typed trees. The output shows what the typed tree
// alone does not: a zero a file wrote, the text of a reference that is pending in a field that is
// not a string, a null.
var encoderMode bool

// oldJSONTree is the JSON the old pipeline prints for the configuration (cmd/bundle/validate.go
// renderJsonOutput): the redacted typed tree converted to a dynamic value, with the dynamic value
// of the configuration as the reference.
func oldJSONTree(b *bundle.Bundle) (any, error) {
	redacted, err := dresources.RedactSensitiveConfigValues(&b.Config)
	if err != nil {
		return nil, err
	}
	tree, err := bundletest.ValidateOutput(b, redacted)
	if err != nil {
		return nil, err
	}
	return toAny(tree)
}

// newJSONTree is the JSON the generated encoder writes for the engine's tree, redacted the same way.
func newJSONTree(cfg *config.Root, meta *engine.Meta) (any, error) {
	redacted, err := dresources.RedactSensitiveConfigValues(cfg)
	if err != nil {
		return nil, err
	}
	buf, err := engine.AppendJSON(nil, redacted, meta, false)
	if err != nil {
		return nil, err
	}
	var out any
	if err := json.Unmarshal(buf, &out); err != nil {
		return nil, fmt.Errorf("the encoder wrote invalid JSON: %w", err)
	}
	return out, nil
}

// loadOld finds and opens the bundle as the old pipeline does: the folder dir, or for a run that
// starts in the folder start the root that bundle.MustLoad finds from the working directory and the
// environment. The working directory is the process's, so such a run excludes every other one.
func loadOld(ctx context.Context, dir, start string) (*bundle.Bundle, error) {
	if start == "" {
		cwdMu.RLock()
		defer cwdMu.RUnlock()
		return bundle.Load(ctx, dir)
	}
	cwdMu.Lock()
	defer cwdMu.Unlock()
	wd, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	if err := os.Chdir(start); err != nil {
		return nil, err
	}
	defer func() { _ = os.Chdir(wd) }()
	b := bundle.MustLoad(ctx)
	if b == nil {
		return nil, errors.New("no bundle root")
	}
	return b, nil
}

// needsWorkspace reports the first diagnostic that comes from a call the fake workspace does not
// serve, so the pair is skipped and counted, not compared.
func needsWorkspace(ds diag.Diagnostics) string {
	for _, d := range ds {
		if strings.Contains(d.Summary, "/api/") || strings.Contains(d.Detail, "/api/") {
			return "needs a workspace API"
		}
	}
	return ""
}

// configDiffs compares the configs as JSON, typed, with the same encoder for both sides.
func configDiffs(old any, nw *config.Root) []diff {
	oj, err := toAny(old)
	if err != nil {
		return []diff{{Class: "config: old encode", Message: err.Error()}}
	}
	nj, err := toAny(nw)
	if err != nil {
		return []diff{{Class: "config: new encode", Message: err.Error()}}
	}
	var out []diff
	walkJSON(reflect.TypeFor[config.Root](), reflect.TypeFor[config.Root](), nil, oj, nj, &out)
	return out
}

func toAny(v any) (any, error) {
	buf, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var out any
	err = json.Unmarshal(buf, &out)
	return out, err
}

// walkJSON reports where two JSON values differ. The path pattern names every map key "*" and
// every array element "[]", using the config types to tell a map key from a struct field.
func walkJSON(root, t reflect.Type, path []pathSeg, a, b any, out *[]diff) {
	if reflect.DeepEqual(a, b) {
		return
	}
	pat := pattern(root, path)
	switch av := a.(type) {
	case map[string]any:
		bv, ok := b.(map[string]any)
		if !ok {
			*out = append(*out, diff{Class: "type: map vs " + jsonKind(b) + " at " + pat, Old: short(a), New: short(b)})
			return
		}
		keys := map[string]bool{}
		for k := range av {
			keys[k] = true
		}
		for k := range bv {
			keys[k] = true
		}
		for _, k := range sortedKeys(keys) {
			sub := withSeg(path, pathSeg{key: k})
			x, inOld := av[k]
			y, inNew := bv[k]
			switch {
			case inOld && !inNew:
				*out = append(*out, diff{Class: "missing in new at " + pattern(root, sub), Old: short(x)})
			case !inOld && inNew:
				*out = append(*out, diff{Class: "extra in new at " + pattern(root, sub), New: short(y)})
			default:
				walkJSON(root, childType(t, k), sub, x, y, out)
			}
		}
	case []any:
		bv, ok := b.([]any)
		if !ok {
			*out = append(*out, diff{Class: "type: list vs " + jsonKind(b) + " at " + pat, Old: short(a), New: short(b)})
			return
		}
		if len(av) != len(bv) {
			*out = append(*out, diff{Class: "length of list at " + pat, Old: strconv.Itoa(len(av)), New: strconv.Itoa(len(bv))})
		}
		for i := range min(len(av), len(bv)) {
			walkJSON(root, elemType(t), withSeg(path, pathSeg{index: true}), av[i], bv[i], out)
		}
	default:
		if jsonKind(a) != jsonKind(b) {
			*out = append(*out, diff{Class: "type: " + jsonKind(a) + " vs " + jsonKind(b) + " at " + pat, Old: short(a), New: short(b)})
			return
		}
		*out = append(*out, diff{Class: "value at " + pat, Old: short(a), New: short(b)})
	}
}

// pattern is a JSON path with its map keys and list indices replaced by "*" and "[]".
func pattern(t reflect.Type, path []pathSeg) string {
	if len(path) == 0 {
		return "(root)"
	}
	var parts []string
	cur := t
	for _, seg := range path {
		if seg.index {
			parts = append(parts, "[]")
			cur = elemType(cur)
			continue
		}
		if cur != nil && deref(cur).Kind() == reflect.Map {
			parts = append(parts, "*")
		} else {
			parts = append(parts, seg.key)
		}
		cur = childType(cur, seg.key)
	}
	return strings.Join(parts, ".")
}

// pathSeg is one step of a JSON path: a key, or an index. A path is a list of steps and never text,
// so a key that holds "." or "[" is one step.
type pathSeg struct {
	key   string
	index bool
}

// withSeg is path extended by one step; path is not changed.
func withSeg(path []pathSeg, seg pathSeg) []pathSeg {
	return append(slices.Clip(path), seg)
}

// childType is the type of field or key k of t, or nil when t is not known (an any value).
func childType(t reflect.Type, k string) reflect.Type {
	if t == nil {
		return nil
	}
	t = deref(t)
	switch t.Kind() {
	case reflect.Map:
		return t.Elem()
	case reflect.Struct:
		if f, ok := jsonField(t, k); ok {
			return f.Type
		}
	default:
		// other kinds need no action here
	}
	return nil
}

// elemType is the element type of a list or map, or nil.
func elemType(t reflect.Type) reflect.Type {
	if t == nil {
		return nil
	}
	t = deref(t)
	if t.Kind() == reflect.Slice || t.Kind() == reflect.Array || t.Kind() == reflect.Map {
		return t.Elem()
	}
	return nil
}

// jsonField finds the field of struct t with JSON name k, promoted from embedded structs.
func jsonField(t reflect.Type, k string) (reflect.StructField, bool) {
	for f := range t.Fields() {
		if f.Anonymous && deref(f.Type).Kind() == reflect.Struct {
			if g, ok := jsonField(deref(f.Type), k); ok {
				return g, true
			}
			continue
		}
		if !f.IsExported() {
			continue
		}
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if name == "" {
			name = f.Name
		}
		if name == k {
			return f, true
		}
	}
	return reflect.StructField{}, false
}

func deref(t reflect.Type) reflect.Type {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t
}

func jsonKind(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case map[string]any:
		return "object"
	case []any:
		return "list"
	case string:
		return "string"
	case bool:
		return "bool"
	}
	return "number"
}

func short(v any) string {
	buf, _ := json.Marshal(v)
	s := string(buf)
	if len(s) > 120 {
		s = s[:117] + "..."
	}
	return s
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// diagDiffs matches the diagnostics of the two sides as a multiset. A diagnostic matches when its
// severity, its message, its detail and its path pattern are equal, and both sides have a location or
// neither has: a diagnostic the old pipeline reports without a path matches only one without a path
// (the rule says so with `path: none`), and one it reports without a location only one without a
// location (`location: none`). A pair of diagnostics that differ only in the location or in the detail
// is one difference of a class of its own.
func diagDiffs(old diag.Diagnostics, nw engine.Diagnostics, newCfg any, marks map[string]int) ([]diff, []string) {
	out, expected, used := matchOld(old, nw, newCfg, marks)
	for j, n := range nw {
		if used[j] {
			continue
		}
		if e := expectedFor(n); e != nil {
			expected = append(expected, e.marker)
			continue
		}
		out = append(out, diff{Class: "diagnostic extra in new: " + diagLabel(n.Diagnostic), Message: fmt.Sprintf("%s (spec line %d)", n.Summary, n.Rule.Line)})
	}
	return out, expected
}

// errorDiffs is the comparison of an error pair (P1): every error the old side reports must be
// reported by the new side. The new side may report more errors, and warnings are not compared.
func errorDiffs(old diag.Diagnostics, nw engine.Diagnostics, newCfg any, marks map[string]int) ([]diff, []string) {
	var errs diag.Diagnostics
	for _, o := range old {
		if o.Severity == diag.Error {
			errs = append(errs, o)
		}
	}
	out, expected, _ := matchOld(errs, nw, newCfg, marks)
	return out, expected
}

// matchOld finds the diagnostic of nw for each one of old: an equal one first, then one that differs
// only in the presence of a location or in the detail, which is reported as that difference.
func matchOld(old diag.Diagnostics, nw engine.Diagnostics, newCfg any, marks map[string]int) (out []diff, expected []string, used []bool) {
	used = make([]bool, len(nw))
	matched := make([]bool, len(old))
	for i, o := range old {
		if j := matchDiag(o, nw, used, true); j >= 0 {
			used[j], matched[i] = true, true
		}
	}
	for i, o := range old {
		if matched[i] {
			continue
		}
		if j := matchDiag(o, nw, used, false); j >= 0 {
			used[j] = true
			n := nw[j]
			if hasLocation(o) != hasLocation(n.Diagnostic) {
				side := "the old side has none"
				if hasLocation(o) {
					side = "the new side has none"
				}
				out = append(out, diff{Class: "diagnostic location, " + side + ": " + diagLabel(o), Message: fmt.Sprintf("%s (spec line %d)", o.Summary, n.Rule.Line)})
			}
			if o.Detail != n.Detail {
				out = append(out, diff{Class: "diagnostic detail differs: " + diagLabel(o), Old: o.Detail, New: n.Detail, Message: fmt.Sprintf("%s (spec line %d)", o.Summary, n.Rule.Line)})
			}
			continue
		}
		if e := expectedOld(o, nw, newCfg, marks); e != nil {
			expected = append(expected, e.marker)
			continue
		}
		out = append(out, diff{Class: "diagnostic missing in new: " + diagLabel(o), Message: o.Summary})
	}
	return out, expected, used
}

// hasLocation reports whether a diagnostic names a place in a file.
func hasLocation(d diag.Diagnostic) bool {
	for _, l := range d.Locations {
		if l.File != "" {
			return true
		}
	}
	return false
}

// plainTree is the config of the new side as a JSON tree, for the tests of the expected differences.
func plainTree(cfg any) any {
	if _, ok := cfg.(map[string]any); ok {
		return cfg
	}
	tree, err := toAny(cfg)
	if err != nil {
		return nil
	}
	return tree
}

// matchDiag is the first unused diagnostic of nw that matches o, or -1. With exact, the presence of a
// location and the detail are compared too.
func matchDiag(o diag.Diagnostic, nw engine.Diagnostics, used []bool, exact bool) int {
	for j, n := range nw {
		if used[j] || n.Severity != o.Severity || n.Summary != o.Summary {
			continue
		}
		if diagPath(o) != diagPath(n.Diagnostic) {
			continue
		}
		if exact && (hasLocation(o) != hasLocation(n.Diagnostic) || o.Detail != n.Detail) {
			continue
		}
		return j
	}
	return -1
}

// diagLabel is a diagnostic's severity, its path pattern and its message, for the class key.
func diagLabel(d diag.Diagnostic) string {
	return fmt.Sprintf("%s %s: %s", severityName(d.Severity), diagPath(d), d.Summary)
}

// diagPattern is the path of a diagnostic with its list indices as "[]" and the names that are user
// keys (of a resource, a target, a variable) as "*".
func diagPattern(p *structpath.PathNode) string {
	var b strings.Builder
	nodes := p.AsSlice()
	for i, n := range nodes {
		key, isKey := n.StringKey()
		root, _ := nodes[0].StringKey()
		switch {
		case !isKey:
			b.WriteString("[]")
		case (i == 2 && root == "resources") || (i == 1 && (root == "targets" || root == "variables")):
			b.WriteString(".*")
		case i == 0:
			b.WriteString(key)
		default:
			b.WriteString("." + key)
		}
	}
	return b.String()
}

func severityName(s diag.Severity) string {
	switch s {
	case diag.Error:
		return "error"
	case diag.Recommendation:
		return "recommendation"
	default:
		return "warning"
	}
}

// diagPath is the path pattern of a diagnostic's paths, or "(no path)".
func diagPath(d diag.Diagnostic) string {
	var paths []string
	for _, p := range d.Paths {
		paths = append(paths, diagPattern(p))
	}
	if len(paths) == 0 {
		return "(no path)"
	}
	return strings.Join(paths, ",")
}

// report is the whole comparison at one stage. Clean and Differ count the pairs compared in full;
// ErrClean and ErrDiffer count the error pairs, compared by their diagnostics (P1).
type report struct {
	Stage     string `json:"stage"`
	Pairs     int    `json:"pairs"`
	Clean     int    `json:"clean"`
	Differ    int    `json:"differ"`
	ErrClean  int    `json:"errClean"`
	ErrDiffer int    `json:"errDiffer"`
	Panics    int    `json:"panics"`
	// Stale counts the pairs whose recording of the old pipeline is of another version of the bundle.
	Stale   int            `json:"stale,omitempty"`
	Skipped map[string]int `json:"skipped"`
	// InterpOnly counts the pairs the old pipeline cannot be driven for (they are in Clean or Differ).
	InterpOnly int `json:"interpOnly,omitempty"`
	// Expected counts the pairs with each expected difference (expected.go), by marker.
	Expected map[string]int `json:"expected"`
	Classes  []class        `json:"classes"`
	// Unsupported sums the fields the interpreter left out, by reason (side interp only).
	Unsupported map[string]int `json:"unsupported,omitempty"`
	Results     []result       `json:"results"`
}

// summarize groups the differences of every pair into classes, ordered by the number of pairs.
func summarize(stage string, pairs []pair, results []result) report {
	rep := report{Stage: stage, Pairs: len(pairs), Skipped: map[string]int{}, Expected: map[string]int{}, Unsupported: map[string]int{}}
	byKey := map[string]*class{}
	for i, r := range results {
		rep.Results = append(rep.Results, r)
		if r.InterpOnly {
			rep.InterpOnly++
		}
		for reason, n := range r.Unsupported {
			rep.Unsupported[reason] += n
		}
		for _, m := range slices.Compact(slices.Sorted(slices.Values(r.Expected))) {
			rep.Expected[m]++
		}
		switch {
		case r.Status == "clean" && r.ErrorPair:
			rep.ErrClean++
		case r.Status == "differ" && r.ErrorPair:
			rep.ErrDiffer++
		case r.Status == "clean":
			rep.Clean++
		case r.Status == "differ":
			rep.Differ++
		case r.Status == "panic":
			rep.Panics++
		case r.Status == "stale":
			rep.Stale++
		case r.Status == "skipped":
			rep.Skipped[r.Skip]++
		}
		seen := map[string]bool{}
		for _, d := range r.Diffs {
			c := byKey[d.Class]
			if c == nil {
				c = &class{Key: d.Class, Kind: kindOf(d.Class), Pattern: d.Class}
				byKey[d.Class] = c
			}
			c.Count++
			if !seen[d.Class] {
				seen[d.Class] = true
				c.Pairs++
			}
			if len(c.Examples) < 3 {
				c.Examples = append(c.Examples, fmt.Sprintf("%s: old=%s new=%s %s", pairs[i].rel+"/"+pairs[i].target, d.Old, d.New, d.Message))
			}
		}
	}
	for _, c := range byKey {
		rep.Classes = append(rep.Classes, *c)
	}
	slices.SortFunc(rep.Classes, func(a, b class) int {
		if a.Pairs != b.Pairs {
			return b.Pairs - a.Pairs
		}
		return strings.Compare(a.Key, b.Key)
	})
	return rep
}

// kindOf is the kind part of a class key: the words before " at " or ": ".
func kindOf(key string) string {
	if k, _, ok := strings.Cut(key, " at "); ok {
		return k
	}
	return key
}

func renderText(rep report) string {
	var b strings.Builder
	fmt.Fprintf(&b, "stage %s: %d pairs, %d clean, %d differ, %d error pairs clean, %d error pairs differ, %d panics\n",
		rep.Stage, rep.Pairs, rep.Clean, rep.Differ, rep.ErrClean, rep.ErrDiffer, rep.Panics)
	if rep.Stale > 0 {
		fmt.Fprintf(&b, "STALE %d: the old pipeline's side was recorded for another version of these bundles (bundle/spec/testdata/old_pipeline/README.md)\n", rep.Stale)
	}
	var reasons []string
	for r, n := range rep.Skipped {
		reasons = append(reasons, fmt.Sprintf("%d %s", n, r))
	}
	slices.Sort(reasons)
	fmt.Fprintf(&b, "skipped %d: %s\n", rep.Pairs-rep.Clean-rep.Differ-rep.ErrClean-rep.ErrDiffer-rep.Panics, strings.Join(reasons, "; "))
	if rep.InterpOnly > 0 {
		fmt.Fprintf(&b, "interpreter only (the old pipeline cannot be driven; compared with the expected file of the bundle): %d of the pairs\n", rep.InterpOnly)
	}
	b.WriteString("\n")
	if len(rep.Unsupported) > 0 {
		var fields []string
		for r, n := range rep.Unsupported {
			fields = append(fields, fmt.Sprintf("%d %s", n, r))
		}
		slices.Sort(fields)
		fmt.Fprintf(&b, "left out by the interpreter (unsupported): %s\n\n", strings.Join(fields, "; "))
	}
	var markers []string
	for m, n := range rep.Expected {
		markers = append(markers, fmt.Sprintf("%s %d", m, n))
	}
	slices.Sort(markers)
	fmt.Fprintf(&b, "expected differences (pairs by marker): %s\n", strings.Join(markers, ", "))
	stops := map[string]int{}
	for _, r := range rep.Results {
		if r.Stop != "" {
			stops[r.Stop]++
		}
	}
	if len(stops) > 0 {
		fmt.Fprintf(&b, "error pairs compared with their tree (ended at a stop point): entry %d, user %d, root %d\n", stops["entry"], stops["user"], stops["root"])
	}
	b.WriteString("\n")
	fmt.Fprintf(&b, "classes (pairs, count, key):\n")
	for i, c := range rep.Classes {
		if i == 60 {
			break
		}
		fmt.Fprintf(&b, "%5d %6d  %s\n", c.Pairs, c.Count, c.Key)
		for _, e := range c.Examples[:min(1, len(c.Examples))] {
			fmt.Fprintf(&b, "%14s e.g. %s\n", "", e)
		}
	}
	return b.String()
}
