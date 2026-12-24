package internal

import (
	"bytes"
	"context"
	"fmt"
	"hash/fnv"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/databricks/cli/libs/testdiff"
)

const (
	// A fixture that takes longer than this is canceled. Tests wait for their fixtures
	// before their own Timeout starts, so without it a hung download would last until the
	// go test -timeout, and fail without the fixture's name.
	fixtureTimeout = 20 * time.Minute

	// The number of output lines a failed fixture prints.
	fixtureOutputTail = 100
)

// Fixture is the implementation of a fixture (see acceptance/fixtures).
type Fixture struct {
	// Environment variables the fixture depends on as seen by the dependent test (its Env
	// and EnvMatrix). The fixture runs once per distinct combination of their values.
	Vary []string

	// Run makes the artifacts and returns what the tests that subscribe get.
	Run func(ctx context.Context, fx *FixtureContext) (FixtureExports, error)

	// Uses matches a script that uses the fixture's artifacts, so that a test that does
	// without subscribing fails with the line to add rather than with "command not found".
	Uses *regexp.Regexp

	// Sources are the directories, relative to the repository root and ending in "/", that
	// the fixture is implemented in or builds. A change under one makes the changed-test
	// selection (internal/selection) pick the tests that subscribe to the fixture. Tests,
	// docs and testdata in a source directory don't count: the fixture doesn't build them.
	Sources []string
}

// FixtureContext is what the runner passes to a fixture.
type FixtureContext struct {
	// TestRoot is the acceptance directory.
	TestRoot string

	// CacheDir is the fixture's own directory under the build directory. It persists
	// across runs, so a fixture can keep and reuse its artifacts there.
	CacheDir string

	// Env is the environment of the harness before it sandboxed HOME, plus the Vary values.
	Env []string

	// Output collects what the fixture's commands print; it is shown when the fixture fails.
	Output io.Writer
}

// Getenv returns the value of key in fx.Env, or "". The last value wins, as it does for
// the commands the fixture runs: Vary values follow the harness environment.
func (fx *FixtureContext) Getenv(key string) string {
	for _, kv := range slices.Backward(fx.Env) {
		if v, ok := strings.CutPrefix(kv, key+"="); ok {
			return v
		}
	}
	return ""
}

// Run runs a command in dir with the fixture's environment plus extraEnv, writing its
// output to fx.Output.
func (fx *FixtureContext) Run(ctx context.Context, dir string, extraEnv []string, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.Env = append(slices.Clone(fx.Env), extraEnv...)
	cmd.Stdout = fx.Output
	cmd.Stderr = fx.Output
	// The context kills only the command: a process it started that keeps the output pipe
	// open would otherwise hold up Wait for as long as it runs.
	cmd.WaitDelay = time.Minute
	fmt.Fprintf(fx.Output, "$ %s %s\n", name, strings.Join(args, " "))
	return cmd.Run()
}

// ExeSuffix is the suffix of executables on this OS.
var ExeSuffix = func() string {
	if runtime.GOOS == "windows" {
		return ".exe"
	}
	return ""
}()

// GoBuild builds pkg, relative to the module in dir, into out. It builds in place: when
// out from an earlier run is up to date, go build leaves it alone instead of linking again
// (0.3s instead of 2.5s for the CLI). extraEnv can set GOOS and GOARCH.
func (fx *FixtureContext) GoBuild(ctx context.Context, dir, out string, extraEnv, flags []string, pkg string) error {
	args := []string{"build", "-o", out}
	if runtime.GOOS == "windows" {
		// VCS stamping fails on Windows: "error obtaining VCS status: exit status 128".
		args = append(args, "-buildvcs=false")
	}
	args = append(args, flags...)
	// The package path goes last: go build reads anything after it as another package.
	args = append(args, pkg)
	return fx.Run(ctx, dir, extraEnv, "go", args...)
}

// FixtureExports is what a fixture makes available to the tests that subscribe to it.
type FixtureExports struct {
	// KEY=VALUE pairs set in the environment of the tests. A value that is an absolute
	// path is replaced with [KEY] in their output.
	Env []string

	// Directories prepended to PATH.
	Path []string

	// Literal replacements for the output of the tests.
	Repls []FixtureRepl
}

// FixtureRepl replaces Literal with New in the output of the tests that use a fixture.
type FixtureRepl struct {
	Literal string
	New     string
}

// AddFixtureRepls adds the replacements for the exports of fixtures to repls.
// An exported variable whose value is an absolute path is replaced with [NAME], like the
// paths the harness sets itself. These go first, so that a fixture's path wins over the
// [TESTROOT] and [BUILD_DIR] prefixes, and over a literal a fixture exports (a version
// that is also a directory name of a downloaded CLI).
func AddFixtureRepls(repls *testdiff.ReplacementsContext, exports []FixtureExports) {
	for _, e := range exports {
		for _, kv := range e.Env {
			key, value, _ := strings.Cut(kv, "=")
			if filepath.IsAbs(value) {
				repls.SetPath(value, "["+key+"]")
			}
		}
	}
	for _, e := range exports {
		for _, r := range e.Repls {
			repls.Set(r.Literal, r.New)
		}
	}
}

var registeredFixtures = map[string]Fixture{}

// RegisterFixture makes a fixture available to test.toml under name. Fixture packages call it
// from init, so a fixture's name and settings live next to its code.
func RegisterFixture(name string, fixture Fixture) {
	if _, ok := registeredFixtures[name]; ok {
		panic("fixture " + name + " is registered twice")
	}
	registeredFixtures[name] = fixture
}

// RegisteredFixtures returns the fixtures registered so far, by name. Import
// acceptance/fixtures to register all of them.
func RegisteredFixtures() map[string]Fixture {
	return registeredFixtures
}

// Fixtures runs the fixtures of a registry on demand, each one at most once per distinct
// value of its Vary variables.
type Fixtures struct {
	registry map[string]Fixture
	testRoot string
	buildDir string
	env      []string

	wg sync.WaitGroup

	usesCache sync.Map // script -> []string, see usedBy

	mu        sync.Mutex
	instances map[string]*FixtureInstance
	cancels   []context.CancelFunc
}

// FixtureInstance is one run of a fixture, for one combination of its Vary values.
type FixtureInstance struct {
	name    string
	done    chan struct{}
	exports FixtureExports
	err     error
	output  string
	elapsed time.Duration

	reported atomic.Bool
}

// NewFixtures returns a runner for the fixtures in registry, whose artifacts go under buildDir.
// The fixtures run with env, not with the environment of the process at the time they
// start: by then the harness has pointed HOME at a sandbox, which has no Go or uv cache,
// and the in-process CLI changes the process environment while it runs a command.
func NewFixtures(registry map[string]Fixture, testRoot, buildDir string, env []string) *Fixtures {
	return &Fixtures{
		registry:  registry,
		testRoot:  testRoot,
		buildDir:  buildDir,
		env:       env,
		instances: map[string]*FixtureInstance{},
	}
}

// Close cancels the fixtures still running, which no test waits for any more (a test timed
// out), and waits for them to exit. It returns a summary line per fixture run.
func (f *Fixtures) Close() []string {
	f.mu.Lock()
	for _, cancel := range f.cancels {
		cancel()
	}
	f.mu.Unlock()
	f.wg.Wait()

	f.mu.Lock()
	defer f.mu.Unlock()
	var summary []string
	for _, key := range slices.Sorted(maps.Keys(f.instances)) {
		inst := f.instances[key]
		status := "ok"
		if inst.err != nil {
			status = inst.err.Error()
		}
		summary = append(summary, fmt.Sprintf("fixture %s: %s in %s", key, status, inst.elapsed.Round(time.Millisecond)))
	}
	return summary
}

// Start starts the fixture name for a test whose environment is testEnv (KEY=VALUE pairs
// from its Env and EnvMatrix), unless that instance was already started. ctx is the context
// of the whole run, not of the test: the fixture keeps running for the tests that start later.
func (f *Fixtures) Start(ctx context.Context, name string, testEnv []string) (*FixtureInstance, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	fixture, ok := f.registry[name]
	if !ok {
		return nil, fmt.Errorf("unknown fixture %q (see acceptance/fixtures)", name)
	}

	key := name
	var varyEnv []string
	for _, v := range fixture.Vary {
		value, ok := lookupEnv(testEnv, v)
		if !ok {
			value, _ = lookupEnv(f.env, v)
		}
		varyEnv = append(varyEnv, v+"="+value)
	}
	// Under a directory of their own, so a fixture's name can't collide with what else is in
	// the build directory (the harness before fixtures left a "selection" binary there).
	cacheDir := filepath.Join(f.buildDir, "fixtures", name)
	if len(varyEnv) > 0 {
		key += "[" + strings.Join(varyEnv, ",") + "]"
		// The values may not be valid in a path, e.g. UV_PYTHON=/usr/bin/python3.
		h := fnv.New32a()
		h.Write([]byte(key))
		cacheDir = filepath.Join(cacheDir, fmt.Sprintf("%08x", h.Sum32()))
	}

	if inst, ok := f.instances[key]; ok {
		return inst, nil
	}
	inst := &FixtureInstance{name: key, done: make(chan struct{})}
	f.instances[key] = inst
	ctx, cancel := context.WithCancel(ctx)
	f.cancels = append(f.cancels, cancel)
	f.wg.Go(func() {
		defer close(inst.done)
		start := time.Now()
		fx := &FixtureContext{TestRoot: f.testRoot, CacheDir: cacheDir, Env: append(slices.Clone(f.env), varyEnv...)}
		inst.exports, inst.output, inst.err = runFixture(ctx, fixture, fx)
		inst.elapsed = time.Since(start)
	})
	return inst, nil
}

// Unsubscribed returns the fixtures, sorted, whose Uses matches script but that enabled
// does not enable.
func (f *Fixtures) Unsubscribed(enabled map[string]bool, script string) []string {
	var names []string
	for _, name := range f.usedBy(script) {
		if !enabled[name] {
			names = append(names, name)
		}
	}
	return names
}

// usedBy returns the fixtures script mentions, sorted. Cached by script: the EnvMatrix variants
// of a test share one merged script.
func (f *Fixtures) usedBy(script string) []string {
	if names, ok := f.usesCache.Load(script); ok {
		return names.([]string)
	}
	var names []string
	for _, name := range slices.Sorted(maps.Keys(f.registry)) {
		if uses := f.registry[name].Uses; uses != nil && uses.MatchString(script) {
			names = append(names, name)
		}
	}
	f.usesCache.Store(script, names)
	return names
}

// UsedBy reports whether script uses the fixture's artifacts, as its Uses pattern tells.
func (f *Fixtures) UsedBy(name, script string) bool {
	return slices.Contains(f.usedBy(script), name)
}

// Wait waits for the fixture to finish. On failure, only the first caller gets its output
// in the error, so a broken fixture does not print its log once per dependent test.
func (i *FixtureInstance) Wait(ctx context.Context) (FixtureExports, error) {
	select {
	case <-i.done:
	case <-ctx.Done():
		return FixtureExports{}, fmt.Errorf("fixture %s: %w", i.name, ctx.Err())
	}
	if i.err == nil {
		return i.exports, nil
	}
	if i.reported.CompareAndSwap(false, true) {
		return FixtureExports{}, fmt.Errorf("fixture %s failed: %w\n%s", i.name, i.err, tailLines(i.output, fixtureOutputTail))
	}
	return FixtureExports{}, fmt.Errorf("fixture %s failed: %w (output in the first test that waited for it)", i.name, i.err)
}

func runFixture(ctx context.Context, fixture Fixture, fx *FixtureContext) (FixtureExports, string, error) {
	var out bytes.Buffer
	fx.Output = &syncWriter{w: &out}
	exports, err := runFixtureFunc(ctx, fixture, fx)
	return exports, out.String(), err
}

func runFixtureFunc(ctx context.Context, fixture Fixture, fx *FixtureContext) (exports FixtureExports, err error) {
	// A bug in one fixture fails its tests instead of the whole test process.
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panic: %v", r)
		}
	}()
	if err := os.MkdirAll(fx.CacheDir, 0o755); err != nil {
		return exports, err
	}
	ctx, cancel := context.WithTimeout(ctx, fixtureTimeout)
	defer cancel()
	exports, err = fixture.Run(ctx, fx)
	if err != nil && ctx.Err() != nil {
		err = fmt.Errorf("%w: %w", err, ctx.Err())
	}
	return exports, err
}

// syncWriter lets a fixture run commands concurrently with one Output.
type syncWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (s *syncWriter) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.w.Write(p)
}

func tailLines(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) <= n {
		return strings.Join(lines, "\n")
	}
	return fmt.Sprintf("[%d lines skipped]\n%s", len(lines)-n, strings.Join(lines[len(lines)-n:], "\n"))
}
