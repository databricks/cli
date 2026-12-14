package internal

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/BurntSushi/toml"
	"github.com/databricks/cli/libs/testdiff"
)

const (
	// FixtureScript is the entry point of a fixture. It is not named "script", which
	// would make the fixture directory a test.
	FixtureScript = "fixture.sh"

	// FixtureConfigFile optionally holds the FixtureConfig of a fixture.
	FixtureConfigFile = "fixture.toml"

	// A fixture that takes longer than this is killed, so that a hung download fails
	// its dependents with the fixture's name rather than with their own timeouts.
	fixtureTimeout = 20 * time.Minute

	// The number of output lines a failed fixture prints.
	fixtureOutputTail = 100
)

// FixtureConfig is read from fixture.toml.
type FixtureConfig struct {
	// Environment variables the fixture depends on as seen by the dependent test (its Env
	// and EnvMatrix). The fixture runs once per distinct combination of their values.
	Vary []string
}

// FixtureExports is what a fixture makes available to the tests that subscribe to it.
type FixtureExports struct {
	// KEY=VALUE pairs from $FIXTURE_ENV, in the order the fixture wrote them.
	Env []string

	// Directories from $FIXTURE_PATH, prepended to PATH.
	Path []string

	// Literal replacements added with add_repl.
	Repls []ScriptRepl
}

// ScriptRepl is a literal replacement a script appends to $ACC_REPLS (see bin/add_repl.py).
type ScriptRepl struct {
	Literal string
	New     string
	Order   int
}

// ParseScriptRepls parses the replacements lines appended to $ACC_REPLS by scripts.
func ParseScriptRepls(lines []string) ([]ScriptRepl, error) {
	var result []ScriptRepl
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		// Scripts only add literal replacements; regular expressions come from the harness.
		var entry ScriptRepl
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			return nil, fmt.Errorf("parsing %#v: %w", line, err)
		}
		if entry.Literal == "" || entry.New == "" {
			return nil, fmt.Errorf("incomplete entry %#v", line)
		}
		result = append(result, entry)
	}
	return result, nil
}

// AddFixtureRepls adds the replacements for the exports of fixtures to repls.
// An exported variable whose value is an absolute path is replaced with [NAME], like the
// paths the harness sets itself. These go first, so that a fixture's path wins over the
// [TESTROOT] and [BUILD_DIR] prefixes, and over any literal a fixture adds with add_repl
// (a version that is also a directory name of a downloaded CLI). The literals follow at
// the default order, rather than at add_repl's order, which would put them before the
// paths.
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

// Fixtures runs the fixtures under a directory on demand, each one at most once per
// distinct value of its Vary variables.
type Fixtures struct {
	srcDir   string
	buildDir string
	env      []string

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu        sync.Mutex
	configs   map[string]*FixtureConfig
	instances map[string]*FixtureInstance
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

// NewFixtures returns a runner for the fixtures in srcDir, whose artifacts go under buildDir.
// The fixtures run with env, not with the environment of the process at the time they
// start: by then the harness has pointed HOME at a sandbox, which has no Go or uv cache,
// and the in-process CLI changes the process environment while it runs a command.
func NewFixtures(ctx context.Context, srcDir, buildDir string, env []string) *Fixtures {
	ctx, cancel := context.WithCancel(ctx)
	return &Fixtures{
		srcDir:    srcDir,
		buildDir:  buildDir,
		env:       env,
		ctx:       ctx,
		cancel:    cancel,
		configs:   map[string]*FixtureConfig{},
		instances: map[string]*FixtureInstance{},
	}
}

// Close kills the fixtures still running, which no test waits for any more (a test timed
// out), and waits for them to exit. It returns a summary line per fixture run.
func (f *Fixtures) Close() []string {
	f.cancel()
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

// config returns the config of the fixture name, or an error if there is no such fixture.
// It must be called with f.mu held.
func (f *Fixtures) config(name string) (*FixtureConfig, error) {
	if cfg, ok := f.configs[name]; ok {
		return cfg, nil
	}
	dir := filepath.Join(f.srcDir, name)
	if _, err := os.Stat(filepath.Join(dir, FixtureScript)); err != nil {
		return nil, fmt.Errorf("unknown fixture %q: %w", name, err)
	}
	cfg := &FixtureConfig{}
	meta, err := toml.DecodeFile(filepath.Join(dir, FixtureConfigFile), cfg)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("fixture %q: %w", name, err)
	}
	// A misspelled Vary would make every variant share the artifact of the first one.
	if keys := meta.Undecoded(); len(keys) > 0 {
		return nil, fmt.Errorf("fixture %q: unknown keys in %s: %v", name, FixtureConfigFile, keys)
	}
	f.configs[name] = cfg
	return cfg, nil
}

// Start starts the fixture name for a test whose environment is testEnv (KEY=VALUE pairs
// from its Env and EnvMatrix), unless that instance was already started.
func (f *Fixtures) Start(name string, testEnv []string) (*FixtureInstance, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	cfg, err := f.config(name)
	if err != nil {
		return nil, err
	}

	key := name
	var varyEnv []string
	for _, v := range cfg.Vary {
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
	f.wg.Go(func() {
		defer close(inst.done)
		start := time.Now()
		inst.exports, inst.output, inst.err = runFixture(f.ctx, filepath.Join(f.srcDir, name), cacheDir, append(slices.Clone(f.env), varyEnv...))
		inst.elapsed = time.Since(start)
	})
	return inst, nil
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

func runFixture(ctx context.Context, srcDir, cacheDir string, env []string) (FixtureExports, string, error) {
	var exports FixtureExports
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		return exports, "", err
	}
	tmpDir, err := os.MkdirTemp("", "fixture")
	if err != nil {
		return exports, "", err
	}
	defer os.RemoveAll(tmpDir)

	envFile := filepath.Join(tmpDir, "env")
	pathFile := filepath.Join(tmpDir, "path")
	replsFile := filepath.Join(tmpDir, "repls")
	for _, p := range []string{envFile, pathFile, replsFile} {
		if err := os.WriteFile(p, nil, 0o644); err != nil {
			return exports, "", err
		}
	}

	ctx, cancel := context.WithTimeout(ctx, fixtureTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "bash", "-euo", "pipefail", FixtureScript)
	cmd.Dir = srcDir
	// The context kills only bash: a process it started that keeps the output pipe open
	// (a go build, a download) would otherwise hold up Wait for as long as it runs.
	cmd.WaitDelay = time.Minute
	// Forward slashes: scripts build paths from these, and Git Bash on Windows mangles a
	// backslash path inside double quotes.
	cmd.Env = append(env,
		"FIXTURE_CACHE_DIR="+filepath.ToSlash(cacheDir),
		"FIXTURE_ENV="+filepath.ToSlash(envFile),
		"FIXTURE_PATH="+filepath.ToSlash(pathFile),
		"ACC_REPLS="+filepath.ToSlash(replsFile),
	)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			err = fmt.Errorf("%w: %w", err, ctx.Err())
		}
		return exports, out.String(), err
	}

	for _, line := range readLines(envFile) {
		key, value, ok := strings.Cut(line, "=")
		if !ok || key == "" {
			return exports, out.String(), fmt.Errorf("invalid line in $FIXTURE_ENV, want KEY=VALUE: %q", line)
		}
		exports.Env = append(exports.Env, key+"="+nativePath(value))
	}
	for _, dir := range readLines(pathFile) {
		exports.Path = append(exports.Path, nativePath(dir))
	}
	exports.Repls, err = ParseScriptRepls(readLines(replsFile))
	return exports, out.String(), err
}

// nativePath returns an absolute path with the separators of the OS, and anything else
// as is. Scripts build paths from $FIXTURE_CACHE_DIR, which has forward slashes, but on
// Windows a test may pass a path to cmd.exe (Python's os.system), which reads "C:/x" as
// "C:" and a switch.
func nativePath(value string) string {
	if filepath.IsAbs(value) {
		return filepath.FromSlash(value)
	}
	return value
}

func readLines(path string) []string {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var lines []string
	for line := range strings.SplitSeq(string(data), "\n") {
		line = strings.TrimRight(line, "\r")
		if line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

func tailLines(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) <= n {
		return strings.Join(lines, "\n")
	}
	return fmt.Sprintf("[%d lines skipped]\n%s", len(lines)-n, strings.Join(lines[len(lines)-n:], "\n"))
}
