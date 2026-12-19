package acceptance_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"math"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"uuid"

	"github.com/databricks/cli/libs/testdiff"

	"github.com/databricks/cli/internal/testutil"

	"github.com/databricks/cli/acceptance/fixtures/oldcli"

	"github.com/databricks/cli/acceptance/internal"
	"github.com/databricks/cli/acceptance/internal/selection"
	"github.com/databricks/cli/cmd"
	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/auth"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/httptransport"
	"github.com/databricks/cli/libs/process"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const invariantRootDir = "bundle/invariant"

// discoverInvariantDirs returns the invariant test directories relative to acceptance/,
// matching the discovery order of TestAccept.
func discoverInvariantDirs(t *testing.T) []string {
	t.Helper()
	rels, err := selection.FindTestDirs(invariantRootDir)
	require.NoError(t, err)
	dirs := make([]string, len(rels))
	for i, r := range rels {
		dirs[i] = invariantRootDir + "/" + r
	}
	require.NotEmpty(t, dirs, "no invariant test directories found under %s", invariantRootDir)
	return dirs
}

// expandInvariantVariants returns the exact list of "<dir>/<variant>" names that
// TestAccept/bundle/invariant runs for the given cloud setting.
func expandInvariantVariants(t *testing.T, onCloud, liteboxConfigured bool) []string {
	t.Helper()
	var extraVars []string
	if onCloud {
		extraVars = append(extraVars, "CONFIG_Cloud=true")
	}
	var variants []string
	for _, dir := range discoverInvariantDirs(t) {
		cfg, cfgPath := internal.LoadConfig(t, dir)
		if onCloud {
			cloudEnvBase := getCloudEnvBase(os.Getenv("CLOUD_ENV"))
			if enabled, ok := cfg.CloudEnvs[cloudEnvBase]; ok && !enabled {
				continue
			}
			if !isTruePtr(cfg.Cloud) {
				continue
			}
		} else {
			if enabled, ok := cfg.GOOS[runtime.GOOS]; ok && !enabled {
				continue
			}
			if liteboxConfigured && cfg.Litebox != nil && !*cfg.Litebox {
				continue
			}
		}
		_ = cfgPath
		expanded := internal.ExpandEnvMatrix(cfg.EnvMatrix, cfg.EnvMatrixExclude, extraVars)
		for _, envset := range expanded {
			if len(envset) == 0 {
				variants = append(variants, dir)
			} else {
				variants = append(variants, dir+"/"+strings.Join(envset, "/"))
			}
		}
	}
	return variants
}

// runsSubtestsOnly reports whether -run names subtests of TestInvariant, such as
// TestInvariant/no_drift, so that shared setup is started only when a variant needs it.
func runsSubtestsOnly() bool {
	f := flag.Lookup("test.run")
	return f != nil && strings.Contains(f.Value.String(), "/")
}

// invariantBashStepsHash pins the bash suite's steps that TestInvariant ports to Go. See
// TestInvariantBashStepsPorted.
const invariantBashStepsHash = "cc9467cefaa95b3d1bd3db7f4a4ddfae2f74d97c627ca1247736efd6d570289c"

// TestInvariantBashStepsPorted fails when a bash step of the invariant suite changes (a suite's
// script, script.prepare, a config's hook script or a helper in bin/ that this file ports), so
// the change is ported to this file too:
// both suites run until the bash one is retired, and TestInvariant would keep passing on the
// old steps.
func TestInvariantBashStepsPorted(t *testing.T) {
	var paths []string
	for _, pattern := range []string{"*/script", "script.prepare", "configs/*.sh"} {
		matches, err := filepath.Glob(filepath.Join(invariantRootDir, pattern))
		require.NoError(t, err)
		paths = append(paths, matches...)
	}
	// The helpers ported here: verifyNoDriftJSON, verifyUpdateJSON, replayTFState, envsubstString
	// and the feature_spec init hook.
	for _, name := range []string{"verify_no_drift.py", "verify_update.py", "replay_tfstate.py", "envsubst.py", "create_feature_spec_fixtures.py"} {
		path := filepath.Join("bin", name)
		require.FileExists(t, path)
		paths = append(paths, path)
	}
	// Sort slash paths: Windows' \ sorts after characters that / sorts before.
	for i, path := range paths {
		paths[i] = filepath.ToSlash(path)
	}
	slices.Sort(paths)
	h := sha256.New()
	for _, path := range paths {
		data, err := os.ReadFile(path)
		require.NoError(t, err)
		// Line endings differ between checkouts, not between steps.
		data = bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
		fmt.Fprintf(h, "%s\x00%d\x00", path, len(data))
		h.Write(data)
	}
	got := hex.EncodeToString(h.Sum(nil))
	assert.Equalf(t, invariantBashStepsHash, got, "The invariant suite's bash steps changed. Port the change to acceptance/invariant_go_test.go, then set invariantBashStepsHash to %q.", got)
}

// TestInvariantVariantsMatchOldSuite checks that the Go suite finds the same invariant dirs as
// TestAccept/bundle/invariant and that their matrices expand to variants, with the cloud ones a
// subset of the local ones. It doesn't compare counts with TestAccept: both expand the matrices
// with internal.ExpandEnvMatrix, and the variant names both suites run were compared by hand.
func TestInvariantVariantsMatchOldSuite(t *testing.T) {
	dirs := discoverInvariantDirs(t)
	wantDirs := []string{
		"bundle/invariant/auto-migrate",
		"bundle/invariant/continue_293",
		"bundle/invariant/delete_idempotent",
		"bundle/invariant/destroy_idempotent",
		"bundle/invariant/migrate",
		"bundle/invariant/no_drift",
		"bundle/invariant/validate_bitmap",
	}
	assert.Equal(t, wantDirs, dirs)

	localVariants := expandInvariantVariants(t, false, false)
	cloudVariants := expandInvariantVariants(t, true, false)
	assert.NotEmpty(t, localVariants)
	assert.NotEmpty(t, cloudVariants)
	// Sanity-check that each suite contributes variants and local is a superset of cloud.
	for _, v := range cloudVariants {
		assert.Contains(t, localVariants, v)
	}
	t.Logf("Invariant variants: %d local, %d cloud", len(localVariants), len(cloudVariants))
}

// TestInvariant runs the acceptance/bundle/invariant suite in memory with the CLI
// executed in-process and the fake workspace served via an in-memory http.RoundTripper
// (or against the real workspace when CLOUD_ENV is set).
func TestInvariant(t *testing.T) {
	if OnlyOutTestToml {
		t.Skip("Skipping test execution (only regenerating out.test.toml)")
	}

	// Select as TestAccept does: under changed-test selection only the changed dirs (and of a dir
	// that changed in some variants, those); under a subset, a random fraction plus the changed.
	invariantDirs := discoverInvariantDirs(t)
	subset := newSubsetSelector(t, testdiff.OverwriteMode, Forcerun)
	changedLimit, err := selection.ParseLimit(os.Getenv(selection.EnvVar))
	require.NoError(t, err)
	selectChanged := changedLimit > 0
	var changed map[string][]string
	if selectChanged || subset.enabled {
		dirSet := make(map[string]bool, len(invariantDirs))
		for _, dir := range invariantDirs {
			dirSet[dir] = true
		}
		result, err := selection.FromGit(".", dirSet, internal.RegisteredFixtures(), math.MaxInt)
		require.NoError(t, err)
		changed = result.Tests()
		subset.changed = changed
	}
	if selectChanged && len(changed) == 0 {
		t.Skip("No invariant test changed (" + selection.EnvVar + ")")
	}

	prevGC := debug.SetGCPercent(1600)
	t.Cleanup(func() { debug.SetGCPercent(prevGC) })

	cwd, err := os.Getwd()
	require.NoError(t, err)

	cloudEnv := os.Getenv("CLOUD_ENV")
	isCloud := cloudEnv != ""
	liteboxConfigured := false
	if !isCloud {
		liteboxConfigured = internal.DMSLiteboxConfigured(t)
	}

	envFilters := getEnvFilters(t)
	buildDir := getBuildDir(t, cwd, runtime.GOOS, runtime.GOARCH)
	dataFiles := loadInvariantDataFiles(t)
	rootCfg, _ := internal.LoadConfig(t, invariantRootDir)

	var inMemServer *testserver.Server
	if !isCloud {
		inMemServer = internal.NewDefaultInMemoryServer(t, rootCfg.Server, LogRequests)
	}

	runner := newInvariantRunner(t, cwd, buildDir, cloudEnv, dataFiles, rootCfg, inMemServer)
	if isCloud {
		runner.bundleNamePrefix = newBundleNamePrefix()
	}

	var extraVars []string
	if isCloud {
		extraVars = append(extraVars, "CONFIG_Cloud=true")
	}

	// Pre-warm shared Python wheel/venv/workers and v0.293.0 CLI in parallel with
	// early Go tests when running the full suite.
	var prewarmWG sync.WaitGroup
	if !runsSubtestsOnly() {
		prewarmWG.Go(func() { _, _ = runner.getPydabsPool() })
		prewarmWG.Go(func() { _, _ = runner.getBitmapWorker() })
		prewarmWG.Go(func() { _, _ = runner.getCLI293() })
		t.Cleanup(prewarmWG.Wait)
	}

	// Flatten all variants into one priority-ordered worker pool so heavy variants
	// (1000-task seed, continue_293/pydabs, remaining 1000-task) always run at the
	// start in deterministic order regardless of Go's runqueue layout.
	type queuedVariant struct {
		suiteName string
		dir       string
		cfg       internal.TestConfig
		envset    []string
		testEnv   []string
		name      string
		weight    int
	}

	var queue []queuedVariant
	seenSeed1000, seenSeed10, seenSeed293 := false, false, false
	for _, dir := range invariantDirs {
		filters, dirChanged := changed[dir]
		if selectChanged && !dirChanged {
			continue
		}
		suiteName := strings.TrimPrefix(dir, invariantRootDir+"/")
		cfg, cfgPath := internal.LoadConfig(t, dir)
		if skipReason := getSkipReason(&cfg, cfgPath, false, liteboxConfigured); skipReason != "" {
			t.Run(suiteName, func(t *testing.T) {
				t.Skip(skipReason)
			})
			continue
		}

		expanded := internal.ExpandEnvMatrix(cfg.EnvMatrix, cfg.EnvMatrixExclude, extraVars)
		if len(expanded) == 1 && len(expanded[0]) == 0 {
			testEnv := buildTestEnv(cfg.Env, nil)
			queue = append(queue, queuedVariant{
				suiteName: suiteName,
				dir:       dir,
				cfg:       cfg,
				testEnv:   testEnv,
				name:      suiteName,
			})
			continue
		}

		for _, envset := range expanded {
			testEnv := buildTestEnv(cfg.Env, envset)
			if selectChanged && filters != nil && !selection.MatchesFilters(envset, filters) {
				continue
			}
			if subset.skipReason(dir, envset) != "" {
				continue
			}
			w := invariantVariantWeight(suiteName, envset)
			switch {
			case !seenSeed1000 && suiteName == "no_drift" && w == 3:
				seenSeed1000 = true
				w = 5
			case !seenSeed10 && suiteName == "no_drift" && w == 2:
				seenSeed10 = true
				w = 5
			case !seenSeed293 && suiteName == "continue_293" && w == 2:
				seenSeed293 = true
				w = 5
			case suiteName == "continue_293" && w < 4:
				w = 4
			}
			queue = append(queue, queuedVariant{
				suiteName: suiteName,
				dir:       dir,
				cfg:       cfg,
				envset:    envset,
				testEnv:   testEnv,
				name:      suiteName + "/" + strings.Join(envset, "/"),
				weight:    w,
			})
		}
	}

	slices.SortStableFunc(queue, func(a, b queuedVariant) int {
		return b.weight - a.weight
	})

	workers := runtime.GOMAXPROCS(0)
	if f := flag.Lookup("test.parallel"); f != nil {
		if g, ok := f.Value.(flag.Getter); ok {
			if n, ok := g.Get().(int); ok && n > 0 {
				workers = n
			}
		}
	}
	workers = min(workers, max(len(queue), 1))

	var nextIdx atomic.Int64
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for {
				i := int(nextIdx.Add(1) - 1)
				if i >= len(queue) {
					return
				}
				item := queue[i]
				t.Run(item.name, func(t *testing.T) {
					if len(envFilters) > 0 {
						checkEnvFilters(t, item.testEnv, envFilters)
					}
					runner.runVariant(t, item.suiteName, item.dir, item.cfg, item.envset, item.testEnv)
				})
			}
		})
	}
	wg.Wait()
}

func invariantVariantWeight(suiteName string, envset []string) int {
	for _, kv := range envset {
		if strings.HasPrefix(kv, "INPUT_CONFIG=") {
			switch {
			case strings.Contains(kv, "1000_tasks"):
				return 3
			case strings.Contains(kv, "job_run.yml"):
				return 4
			case strings.Contains(kv, "pydabs"):
				return 2
			}
		}
	}
	if suiteName == "continue_293" {
		return 4
	}
	return 0
}

type invariantDataFile struct {
	relPath string
	mode    fs.FileMode
	data    []byte
}

func loadInvariantDataFiles(t *testing.T) []invariantDataFile {
	t.Helper()
	dataRoot := filepath.Join(invariantRootDir, "data")
	var files []invariantDataFile
	err := filepath.WalkDir(dataRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(dataRoot, path)
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		files = append(files, invariantDataFile{
			relPath: rel,
			mode:    info.Mode(),
			data:    data,
		})
		return nil
	})
	require.NoError(t, err)
	return files
}

type invariantRunner struct {
	t                *testing.T
	cwd              string
	buildDir         string
	cloudEnv         string
	isCloud          bool
	bundleNamePrefix string
	baseEnv          map[string]string
	dataFiles        []invariantDataFile
	rootCfg          internal.TestConfig
	inMemServer      *testserver.Server

	// Lazy resources so filtered runs (e.g. -run TestInvariant/no_drift) avoid unused setup.
	getLoopbackServer func() *testserver.Server
	getCLI293         func() (string, error)
	getSharedVenv     func() (string, error)
	getBitmapWorker   func() (*bitmapPythonWorker, error)
	getPydabsPool     func() (*pydabsWorkerPool, error)

	configCacheMu sync.Mutex
	configCache   map[string]string

	pyCacheMu sync.Mutex
	pyCache   map[string]*pydabsCacheSlot
}

func newInvariantRunner(
	t *testing.T,
	cwd, buildDir, cloudEnv string,
	dataFiles []invariantDataFile,
	rootCfg internal.TestConfig,
	inMemServer *testserver.Server,
) *invariantRunner {
	t.Helper()

	baseEnv := buildSanitizedBaseEnv(t, cwd, cloudEnv)
	r := &invariantRunner{
		t:           t,
		cwd:         cwd,
		buildDir:    buildDir,
		cloudEnv:    cloudEnv,
		isCloud:     cloudEnv != "",
		baseEnv:     baseEnv,
		dataFiles:   dataFiles,
		rootCfg:     rootCfg,
		inMemServer: inMemServer,
		configCache: map[string]string{},
		pyCache:     map[string]*pydabsCacheSlot{},
	}

	r.getLoopbackServer = sync.OnceValue(func() *testserver.Server {
		s := internal.NewDefaultLoopbackServer(t, rootCfg.Server, LogRequests)
		s.CompactJSON = true
		return s
	})
	r.getCLI293 = sync.OnceValues(func() (string, error) {
		// The cli_293 fixture's cache, so both suites share one download.
		p, err := oldcli.Download(t.Context(), "0.293.0", filepath.Join(buildDir, "fixtures", "cli_293", "0.293.0"))
		if err != nil {
			return "", err
		}
		if out, verr := exec.Command(p, "--version").CombinedOutput(); verr != nil {
			return "", fmt.Errorf("%s --version: %w\n%s", p, verr, out)
		}
		return p, nil
	})

	var cleanupWG sync.WaitGroup
	t.Cleanup(cleanupWG.Wait)

	sharedVenvDir := filepath.Join(t.TempDir(), "pydabs-venv")
	pythonSrcDir := filepath.Join(cwd, "..", "python")
	r.getSharedVenv = sync.OnceValues(func() (string, error) {
		if err := createEditableVenv(sharedVenvDir, pythonSrcDir, baseEnv); err != nil {
			return "", err
		}
		return sharedVenvDir, nil
	})

	r.getBitmapWorker = sync.OnceValues(func() (*bitmapPythonWorker, error) {
		w, err := startBitmapPythonWorker(pythonSrcDir, baseEnv)
		if err != nil {
			return nil, err
		}
		t.Cleanup(func() { cleanupWG.Go(w.close) })
		return w, nil
	})

	r.getPydabsPool = sync.OnceValues(func() (*pydabsWorkerPool, error) {
		venvDir, err := r.getSharedVenv()
		if err != nil {
			return nil, err
		}
		pyExe := filepath.Join(venvDir, "bin", "python")
		if runtime.GOOS == "windows" {
			pyExe = filepath.Join(venvDir, "Scripts", "python.exe")
		}
		pool, err := startPydabsWorkerPool(pyExe, baseEnv, min(runtime.GOMAXPROCS(0), 2))
		if err != nil {
			return nil, err
		}
		t.Cleanup(func() { cleanupWG.Go(pool.close) })
		return pool, nil
	})

	return r
}

func buildSanitizedBaseEnv(t *testing.T, cwd, cloudEnv string) map[string]string {
	t.Helper()
	m := make(map[string]string)
	for _, kv := range os.Environ() {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		// Windows names it Path; the map is case-sensitive and the code below reads PATH.
		if runtime.GOOS == "windows" && strings.EqualFold(k, "PATH") {
			k = "PATH"
		}
		m[k] = v
	}

	// Strip AI-agent, color, and host interference variables (mirrors acceptance_test.go).
	for _, k := range []string{
		"AGENT", "AI_AGENT", "AIDEVKIT_HOME", "AMP_CURRENT_THREAD_ID",
		"ANTIGRAVITY_AGENT", "AUGMENT_AGENT", "CLAUDECODE", "CLINE_ACTIVE",
		"CODEX_CI", "COPILOT_CLI", "CURSOR_AGENT", "GEMINI_CLI",
		"GOOSE_TERMINAL", "KIRO", "OMNIGENT", "OPENCLAW_SHELL",
		"OPENCODE", "PI_CODING_AGENT", "VSCODE_AGENT", "WINDSURF_AGENT",
		"CLAUDE_CODE_CHILD_SESSION", "DATABRICKS_AITOOLS_AUTO_INSTALL",
		"UV_PROJECT_ENVIRONMENT", "DATABRICKS_SKILLS_INVOKED",
		"DATABRICKS_CLI_DISABLE_AGENT_FEATURES", "DATABRICKS_NOT_AN_AGENT",
		"CLICOLOR", "CLICOLOR_FORCE", "FORCE_COLOR",
		"CODEX_HOME", "COPILOT_HOME",
	} {
		delete(m, k)
	}

	if cloudEnv == "" {
		// Prevent host credentials or engine overrides from leaking into local runs.
		for k := range m {
			if strings.HasPrefix(k, "DATABRICKS_") || strings.HasPrefix(k, "BUNDLE_VAR_") {
				delete(m, k)
			}
		}
	}

	vendoredPyPackages, err := filepath.Abs("../libs/vendored_py_packages")
	require.NoError(t, err)

	m["LC_ALL"] = "C"
	m["PYTHONDONTWRITEBYTECODE"] = "1"
	m["PYTHONUNBUFFERED"] = "1"
	m["PYTHONUTF8"] = "1"
	m["DATABRICKS_AUTH_STORAGE"] = "plaintext"
	m["DATABRICKS_CLI_DISABLE_UPDATE_CHECK"] = "true"
	m["COMMAND_TIMER_DISABLE"] = "1"
	m["GIT_CONFIG_GLOBAL"] = os.DevNull
	m["GIT_CONFIG_SYSTEM"] = os.DevNull
	m["DEFAULT_SPARK_VERSION"] = "13.3.x-snapshot-scala2.12"
	m["NODE_TYPE_ID"] = getNodeTypeID(cloudEnv)
	m["UV_PYTHON"] = "3.10"
	m["VENDORED_PY_PACKAGES"] = vendoredPyPackages
	m["UV_FIND_LINKS"] = vendoredPyPackages
	m["UV_OFFLINE"] = "true"
	var uvCacheDir, uvPythonInstallDir, pythonBinDir string
	var envWG sync.WaitGroup
	envWG.Go(func() { uvCacheDir = getUVDefaultCacheDir(t) })
	envWG.Go(func() { uvPythonInstallDir = getUVPythonInstallDir(t) })
	envWG.Go(func() { pythonBinDir = findPythonBinDir(t) })
	envWG.Wait()
	m["UV_CACHE_DIR"] = uvCacheDir
	m["UV_PYTHON_INSTALL_DIR"] = uvPythonInstallDir
	m["TESTROOT"] = cwd
	m["CLOUD_ENV"] = cloudEnv
	m["CLOUD_ENV_BASE"] = getCloudEnvBase(cloudEnv)

	if m["DATABRICKS_RATE_LIMIT"] == "" {
		if cloudEnv != "" {
			m["DATABRICKS_RATE_LIMIT"] = "100"
		} else {
			m["DATABRICKS_RATE_LIMIT"] = "1000000000"
		}
	}
	if cloudEnv == "" {
		m[retry.IntervalMsVariable] = "1"
		m["DATABRICKS_CLI_DISABLE_TELEMETRY"] = "true"
		m["DATABRICKS_CACHE_ENABLED"] = "false"
		m["DATABRICKS_CACHE_DIR"] = os.DevNull
		m["GOGC"] = "800"
		if m["TEST_DEFAULT_WAREHOUSE_ID"] == "" {
			m["TEST_DEFAULT_WAREHOUSE_ID"] = testserver.TestDefaultWarehouseId
		}
		if m["TEST_DEFAULT_CLUSTER_ID"] == "" {
			m["TEST_DEFAULT_CLUSTER_ID"] = testserver.TestDefaultClusterId
		}
		if m["TEST_INSTANCE_POOL_ID"] == "" {
			m["TEST_INSTANCE_POOL_ID"] = testserver.TestDefaultInstancePoolId
		}
		if m["TEST_SANDBOX_ID"] == "" {
			m["TEST_SANDBOX_ID"] = testserver.TestDefaultSandboxId
		}
	}

	// Ensure python3 on PATH is >= 3.11 without mutating the test process's PATH.
	if pythonBinDir != "" {
		m["PATH"] = pythonBinDir + string(os.PathListSeparator) + m["PATH"]
	}

	return m
}

func findPythonBinDir(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		return ""
	}
	out, err := exec.Command("uv", "python", "find", ">=3.11").Output()
	if err != nil {
		return ""
	}
	pyPath := strings.TrimSpace(string(out))
	if pyPath == "" {
		return ""
	}
	binDir := t.TempDir()
	for _, link := range []string{"python3", "python"} {
		if err := os.Symlink(pyPath, filepath.Join(binDir, link)); err != nil {
			t.Fatalf("symlink %s -> %s: %v", link, pyPath, err)
		}
	}
	return binDir
}

func createEditableVenv(venvDir, pythonSrcDir string, baseEnv map[string]string) error {
	envSlice := mapToEnvSlice(baseEnv)
	venvCmd := exec.Command("uv", "venv", "--quiet", venvDir)
	venvCmd.Env = envSlice
	if out, err := venvCmd.CombinedOutput(); err != nil {
		return fmt.Errorf("uv venv failed: %w\n%s", err, out)
	}
	absSrc, err := filepath.Abs(pythonSrcDir)
	if err != nil {
		return err
	}
	var matches []string
	if runtime.GOOS == "windows" {
		matches = []string{filepath.Join(venvDir, "Lib", "site-packages")}
	} else {
		matches, _ = filepath.Glob(filepath.Join(venvDir, "lib", "python*", "site-packages"))
	}
	if len(matches) == 0 {
		return fmt.Errorf("site-packages directory not found under %s", venvDir)
	}
	for _, sp := range matches {
		if err := os.WriteFile(filepath.Join(sp, "databricks_bundles.pth"), []byte(absSrc+"\n"), 0o644); err != nil {
			return err
		}
	}
	return nil
}

func (r *invariantRunner) readConfigTemplate(t *testing.T, name string) string {
	t.Helper()
	r.configCacheMu.Lock()
	if s, ok := r.configCache[name]; ok {
		r.configCacheMu.Unlock()
		return s
	}
	r.configCacheMu.Unlock()

	raw, err := os.ReadFile(filepath.Join(invariantRootDir, "configs", name))
	require.NoError(t, err)
	s := string(raw)

	r.configCacheMu.Lock()
	r.configCache[name] = s
	r.configCacheMu.Unlock()
	return s
}

func (r *invariantRunner) runVariant(
	t *testing.T,
	suiteName, dir string,
	cfg internal.TestConfig,
	envset, testEnv []string,
) {
	t.Helper()
	_ = envset

	timeout := cfg.Timeout
	if runtime.GOOS == "windows" {
		if r.isCloud {
			timeout = max(timeout, cfg.TimeoutWindows, cfg.TimeoutCloud)
		} else {
			timeout = max(timeout, cfg.TimeoutWindows)
		}
	} else if r.isCloud {
		timeout = max(timeout, cfg.TimeoutCloud)
	}
	if IsRunningOnCI {
		timeout = time.Duration(float64(timeout) * cfg.TimeoutCIMultiplier)
	}
	ctx, cancel := context.WithTimeout(t.Context(), timeout)
	defer cancel()

	id := uuid.New()
	uniqueName := strings.ToLower(strings.Trim(base32.StdEncoding.EncodeToString(id[:]), "="))
	uniqueName = ciUniqueName(r.bundleNamePrefix, uniqueName)

	tmpRoot := t.TempDir()
	tmpDir := filepath.Join(tmpRoot, "bundle")
	homeDir := filepath.Join(tmpRoot, "home")
	require.NoError(t, os.MkdirAll(tmpDir, 0o755))
	require.NoError(t, os.MkdirAll(homeDir, 0o755))

	variantEnv := maps.Clone(r.baseEnv)
	variantEnv["UNIQUE_NAME"] = uniqueName
	variantEnv["TEST_TMP_DIR"] = tmpDir
	variantEnv["HOME"] = homeDir
	variantEnv["USERPROFILE"] = homeDir
	if r.isCloud {
		cacheDir := filepath.Join(tmpRoot, "cache")
		require.NoError(t, os.MkdirAll(cacheDir, 0o755))
		variantEnv["DATABRICKS_CACHE_DIR"] = cacheDir
	}

	var server *testserver.Server
	var token string
	var user iam.User
	if r.isCloud {
		outputDir := t.TempDir()
		sdkCfg, cloudUser, _, _ := internal.PrepareServerAndClient(t, cfg, LogRequests, outputDir, testEnv)
		user = cloudUser
		maps.Copy(variantEnv, auth.Env(sdkCfg))
		if sdkCfg.ConfigFile != "" {
			variantEnv["DATABRICKS_CONFIG_FILE"] = sdkCfg.ConfigFile
		} else {
			variantEnv["DATABRICKS_CONFIG_FILE"] = filepath.Join(homeDir, ".databrickscfg")
		}
	} else {
		if suiteName == "continue_293" {
			server = r.getLoopbackServer()
		} else {
			server = r.inMemServer
		}
		tokenSuffix := strings.ReplaceAll(uuid.New().String(), "-", "")
		token = testserver.UserNameTokenPrefix + tokenSuffix
		user = testserver.TestUser
		variantEnv["DATABRICKS_HOST"] = server.URL
		variantEnv["DATABRICKS_TOKEN"] = token
		variantEnv["DATABRICKS_CONFIG_FILE"] = filepath.Join(homeDir, ".databrickscfg")
	}
	variantEnv["CURRENT_USER_NAME"] = user.UserName

	// Apply Config.Env + EnvMatrix (with $VAR expansion in alphabetical key order).
	for _, kv := range testEnv {
		key, value, _ := strings.Cut(kv, "=")
		if strings.Contains(value, "$") {
			value, _ = internal.SubstituteEnv(value, mapToEnvSlice(variantEnv))
		}
		variantEnv[key] = value
	}

	ctx = env.WithEnv(ctx, variantEnv)
	ctx = root.WithoutGlobalLogger(ctx)
	if server != nil {
		ctx = httptransport.WithTransport(ctx, server.RoundTripper())
	}

	inputConfig := variantEnv["INPUT_CONFIG"]
	require.NotEmpty(t, inputConfig, "INPUT_CONFIG must be set in %s", dir)

	vr := &variantRun{
		t:           t,
		runner:      r,
		ctx:         ctx,
		tmpDir:      tmpDir,
		uniqueName:  uniqueName,
		currentUser: user.UserName,
		inputConfig: inputConfig,
		readPlan:    variantEnv["READPLAN"] != "",
		server:      server,
		host:        variantEnv["DATABRICKS_HOST"],
		token:       token,
		variantEnv:  variantEnv,
	}
	if strings.Contains(inputConfig, "pydabs") {
		vr.installPydabsStub()
	}

	switch suiteName {
	case "no_drift":
		vr.runNoDrift()
	case "migrate":
		vr.runMigrate(false)
	case "auto-migrate":
		vr.runMigrate(true)
	case "continue_293":
		vr.runContinue293()
	case "delete_idempotent":
		vr.runDeleteIdempotent()
	case "destroy_idempotent":
		vr.runDestroyIdempotent()
	case "validate_bitmap":
		vr.runValidateBitmap()
	default:
		t.Fatalf("unknown invariant suite %q", suiteName)
	}
}

type variantRun struct {
	t           *testing.T
	runner      *invariantRunner
	ctx         context.Context
	tmpDir      string
	uniqueName  string
	currentUser string
	inputConfig string
	readPlan    bool
	server      *testserver.Server
	host        string
	token       string
	variantEnv  map[string]string
}

func (vr *variantRun) setEnv(key, value string) {
	vr.variantEnv[key] = value
	vr.ctx = env.Set(vr.ctx, key, value)
}

func (vr *variantRun) unsetEnv(key string) {
	delete(vr.variantEnv, key)
	vr.ctx = env.Unset(vr.ctx, key)
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	n, err := s.buf.Write(p)
	s.mu.Unlock()
	return n, err
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	str := s.buf.String()
	s.mu.Unlock()
	return str
}

// runCLI executes a CLI command in-process, returning stdout, stderr, and error.
func (vr *variantRun) runCLI(stdin io.Reader, args ...string) (string, string, error) {
	var stdout, stderr syncBuffer
	cli := cmd.New(vr.ctx)
	if stdin != nil {
		cli.SetIn(stdin)
	} else {
		cli.SetIn(strings.NewReader(""))
	}
	cli.SetOut(&stdout)
	cli.SetErr(&stderr)
	err := cli.Execute(vr.ctx, args)
	return stdout.String(), stderr.String(), err
}

func (vr *variantRun) mustCLI(args ...string) string {
	vr.t.Helper()
	stdout, stderr, err := vr.runCLI(nil, args...)
	assertNoPanicOrInternalError(vr.t, stdout+stderr, err)
	require.NoErrorf(vr.t, err, "databricks %s failed:\nstdout:\n%s\nstderr:\n%s", strings.Join(args, " "), stdout, stderr)
	return stdout
}

func (vr *variantRun) mustCLIWithStdin(stdin string, args ...string) string {
	vr.t.Helper()
	stdout, stderr, err := vr.runCLI(strings.NewReader(stdin), args...)
	assertNoPanicOrInternalError(vr.t, stdout+stderr, err)
	require.NoErrorf(vr.t, err, "databricks %s failed:\nstdout:\n%s\nstderr:\n%s", strings.Join(args, " "), stdout, stderr)
	return stdout
}

// renderConfig copies all of data/, as script.prepare does, runs any per-config init hook, and
// renders databricks.yml.
func (vr *variantRun) renderConfig() {
	vr.t.Helper()
	tmpl := vr.runner.readConfigTemplate(vr.t, vr.inputConfig)
	for _, f := range vr.runner.dataFiles {
		dst := filepath.Join(vr.tmpDir, f.relPath)
		require.NoError(vr.t, os.MkdirAll(filepath.Dir(dst), 0o755))
		// A copy, not a link: a write in the bundle dir must not reach the repo's data files.
		require.NoError(vr.t, os.WriteFile(dst, f.data, f.mode))
	}

	vr.runConfigInitHook()

	rendered := envsubstString(tmpl, func(name string) string {
		return env.Get(vr.ctx, name)
	})
	require.NoError(vr.t, os.WriteFile(filepath.Join(vr.tmpDir, "databricks.yml"), []byte(rendered), 0o600))
	// Set DATABRICKS_BUNDLE_ROOT after databricks.yml exists so init-hook CLI calls
	// (e.g. schemas create, api post) do not fail TryLoad on an empty bundle dir.
	vr.setEnv("DATABRICKS_BUNDLE_ROOT", vr.tmpDir)
}

// setupWithCleanup renders the config and registers invariant_cleanup to run via defer.
func (vr *variantRun) setupWithCleanup() func() {
	vr.t.Helper()
	vr.renderConfig()
	return func() {
		vr.cleanup()
	}
}

func (vr *variantRun) cleanup() {
	stdout, stderr, err := vr.runCLI(nil, "bundle", "destroy", "--auto-approve")
	assertNoPanicOrInternalError(vr.t, stdout+stderr, err)
	assert.NoErrorf(vr.t, err, "bundle destroy cleanup failed for %s:\nstdout:\n%s\nstderr:\n%s", vr.inputConfig, stdout, stderr)
	vr.runConfigCleanupHook()
}

func (vr *variantRun) runConfigInitHook() {
	vr.t.Helper()
	switch vr.inputConfig {
	case "feature.yml.tmpl":
		schemaName := "feat_inv_" + vr.uniqueName
		vr.mustCLI("schemas", "create", schemaName, "main", "-o", "json")
		vr.runSQLStatements([]string{
			fmt.Sprintf("CREATE TABLE main.%s.source_table (id INT, value STRING, timestamp TIMESTAMP) USING DELTA", schemaName),
		}, "45s")
	// Ports feature_spec_fixtures in acceptance/bundle/script.prepare (which also creates the
	// schema) and bin/create_feature_spec_fixtures.py with its bin/util.py run_statements. Only the
	// second is in TestInvariantBashStepsPorted's hash, so a change to the others needs a port here.
	case "feature_spec.yml.tmpl":
		schemaName := "fspec_inv_" + vr.uniqueName
		vr.mustCLI("schemas", "create", schemaName, "main", "-o", "json")
		full := "main." + schemaName
		vr.runSQLStatements([]string{
			fmt.Sprintf("CREATE TABLE %s.user_features (user_id INT NOT NULL, age INT, country STRING, CONSTRAINT user_features_pk PRIMARY KEY (user_id))", full),
			fmt.Sprintf("CREATE TABLE %s.tenant_user_features (tenant_id INT NOT NULL, user_id INT NOT NULL, age INT, country STRING, CONSTRAINT tenant_user_features_pk PRIMARY KEY (tenant_id, user_id))", full),
			fmt.Sprintf("CREATE FUNCTION %s.score(x INT) RETURNS DOUBLE LANGUAGE PYTHON AS $$ return float(x) $$", full),
			fmt.Sprintf("CREATE FUNCTION %s.country_score(x INT, y STRING) RETURNS DOUBLE LANGUAGE PYTHON AS $$ return float(x) + len(y) $$", full),
		}, "50s")
	case "materialization_set.yml.tmpl":
		schemaName := "matset_inv_" + vr.uniqueName
		vr.mustCLI("schemas", "create", schemaName, "main", "-o", "json")
		vr.runSQLStatements([]string{
			fmt.Sprintf("CREATE TABLE main.%s.source_table (id INT, value STRING, timestamp TIMESTAMP) USING DELTA", schemaName),
		}, "45s")
	case "synced_database_table.yml.tmpl":
		schemaName := "test_synced_" + vr.uniqueName
		vr.mustCLI("schemas", "create", schemaName, "main", "-o", "json")
		vr.runSQLStatements([]string{
			fmt.Sprintf("CREATE TABLE main.%s.trips_source AS SELECT * FROM samples.nyctaxi.trips LIMIT 10", schemaName),
		}, "45s")
	case "job_pydabs_10_tasks.yml.tmpl", "job_pydabs_1000_tasks.yml.tmpl":
		sharedVenv, err := vr.runner.getSharedVenv()
		require.NoError(vr.t, err)
		dstVenv := filepath.Join(vr.tmpDir, ".venv")
		if err := os.Symlink(sharedVenv, dstVenv); err != nil {
			require.NoError(vr.t, createEditableVenv(dstVenv, filepath.Join(vr.runner.cwd, "..", "python"), vr.variantEnv))
		}
	case "secret.yml.tmpl":
		vr.setEnv("BUNDLE_VAR_secret_value", "secret-value")
	case "vector_search_index.yml.tmpl":
		vr.setEnv("DATABRICKS_BUNDLE_RESOURCE_MAX_WAIT", "30")
	default:
		vr.requireNoHookScript("-init.sh")
	}
}

// requireNoHookScript fails for a config that has a bash hook script with no Go port above:
// script.prepare runs configs/<config><suffix> by name, so the suites would deploy differently.
func (vr *variantRun) requireNoHookScript(suffix string) {
	script := filepath.Join(invariantRootDir, "configs", vr.inputConfig+suffix)
	if _, err := os.Stat(script); err == nil {
		vr.t.Fatalf("%s has no Go port in invariant_go_test.go", script)
	}
}

func (vr *variantRun) runConfigCleanupHook() {
	switch vr.inputConfig {
	case "feature.yml.tmpl":
		schemaName := "feat_inv_" + vr.uniqueName
		_, _, _ = vr.runCLI(nil, "tables", "delete", fmt.Sprintf("main.%s.source_table", schemaName))
		_, _, _ = vr.runCLI(nil, "schemas", "delete", "main."+schemaName)
	case "feature_spec.yml.tmpl":
		_, _, _ = vr.runCLI(nil, "schemas", "delete", "main.fspec_inv_"+vr.uniqueName, "--force")
	case "materialization_set.yml.tmpl":
		schemaName := "matset_inv_" + vr.uniqueName
		_, _, _ = vr.runCLI(nil, "tables", "delete", fmt.Sprintf("main.%s.source_table", schemaName))
		_, _, _ = vr.runCLI(nil, "schemas", "delete", "main."+schemaName, "--force")
	case "synced_database_table.yml.tmpl":
		schemaName := "test_synced_" + vr.uniqueName
		_, _, _ = vr.runCLI(nil, "tables", "delete", fmt.Sprintf("main.%s.trips_source", schemaName))
		_, _, _ = vr.runCLI(nil, "schemas", "delete", "main."+schemaName)
	default:
		vr.requireNoHookScript("-cleanup.sh")
	}
}

func (vr *variantRun) runSQLStatements(statements []string, waitTimeout string) {
	vr.t.Helper()
	warehouseID := env.Get(vr.ctx, "TEST_DEFAULT_WAREHOUSE_ID")
	require.NotEmpty(vr.t, warehouseID, "TEST_DEFAULT_WAREHOUSE_ID must be set")

	for _, stmt := range statements {
		payload, err := json.Marshal(map[string]string{
			"warehouse_id": warehouseID,
			"statement":    stmt,
			"wait_timeout": waitTimeout,
		})
		require.NoError(vr.t, err)

		out := vr.mustCLI("api", "post", "/api/2.0/sql/statements/", "--json", string(payload))
		var resp struct {
			StatementID string `json:"statement_id"`
			Status      struct {
				State string `json:"state"`
			} `json:"status"`
		}
		require.NoError(vr.t, json.Unmarshal([]byte(out), &resp))

		deadline := time.Now().Add(10 * time.Minute)
		for (resp.Status.State == "PENDING" || resp.Status.State == "RUNNING") && time.Now().Before(deadline) {
			time.Sleep(5 * time.Second)
			pollOut := vr.mustCLI("api", "get", "/api/2.0/sql/statements/"+resp.StatementID)
			require.NoError(vr.t, json.Unmarshal([]byte(pollOut), &resp))
		}
		require.Equal(vr.t, "SUCCEEDED", resp.Status.State, "SQL statement %q ended in %s", stmt, resp.Status.State)
	}
}

func (vr *variantRun) verifyNoDrift() {
	vr.t.Helper()
	planJSON := vr.mustCLI("bundle", "plan", "-o", "json")
	verifyNoDriftJSON(vr.t, planJSON)
}

func (vr *variantRun) verifyUpdate() {
	vr.t.Helper()
	planJSON := vr.mustCLI("bundle", "plan", "-o", "json")
	verifyUpdateJSON(vr.t, planJSON)
}

func (vr *variantRun) writePlanFile(filename string) string {
	vr.t.Helper()
	planJSON := vr.mustCLI("bundle", "plan", "-o", "json")
	p := filepath.Join(vr.tmpDir, filename)
	require.NoError(vr.t, os.WriteFile(p, []byte(planJSON), 0o600))
	return p
}

func (vr *variantRun) runNoDrift() {
	defer vr.setupWithCleanup()()

	deployArgs := []string{"bundle", "deploy"}
	if vr.readPlan {
		planPath := vr.writePlanFile("plan.json")
		deployArgs = append(deployArgs, "--plan", planPath)
	}
	vr.mustCLI(deployArgs...)
	vr.verifyNoDrift()

	configPath := filepath.Join(vr.tmpDir, "databricks.yml")
	rawConfig, err := os.ReadFile(configPath)
	require.NoError(vr.t, err)
	if !vr.readPlan && strings.Contains(string(rawConfig), "# CAN_REMOVE") {
		stripped := stripCanRemoveLines(string(rawConfig))
		require.NoError(vr.t, os.WriteFile(configPath, []byte(stripped), 0o600))
		vr.verifyUpdate()
		vr.mustCLI("bundle", "deploy")
		vr.verifyNoDrift()
	}
}

func (vr *variantRun) runMigrate(autoMigrate bool) {
	vr.unsetEnv("DATABRICKS_BUNDLE_ENGINE")
	defer vr.setupWithCleanup()()

	reqFixture := filepath.Join(invariantRootDir, "fixtures", vr.inputConfig+".requests.json")
	stateFixture := filepath.Join(invariantRootDir, "fixtures", vr.inputConfig+".tfstate")
	vr.replayTFState(reqFixture, stateFixture)

	if autoMigrate {
		vr.mustCLI("bundle", "deploy")
	} else {
		args := []string{"bundle", "deployment", "migrate"}
		if vr.inputConfig == "job_with_depends_on.yml.tmpl" {
			args = append(args, "--noplancheck")
		}
		vr.mustCLI(args...)
	}

	vr.verifyNoDrift()
}

func (vr *variantRun) runContinue293() {
	cli293, err := vr.runner.getCLI293()
	require.NoError(vr.t, err)

	defer vr.setupWithCleanup()()

	// Seed deploy with v0.293.0 CLI binary.
	envSlice := append(mapToEnvSlice(vr.variantEnv), "GOMAXPROCS=2")
	seedCmd := exec.CommandContext(vr.ctx, cli293, "bundle", "deploy")
	seedCmd.Dir = vr.tmpDir
	seedCmd.Env = envSlice
	seedOut, err := seedCmd.CombinedOutput()
	assertNoPanicOrInternalError(vr.t, string(seedOut), err)
	require.NoErrorf(vr.t, err, "cli 0.293.0 bundle deploy failed:\n%s", seedOut)

	// Deploy with current in-process CLI on top of v0.293.0 state.
	vr.mustCLI("bundle", "deploy")
	vr.verifyNoDrift()

	planText := vr.mustCLI("bundle", "plan")
	assert.Contains(vr.t, planText, "Plan: 0 to add, 0 to change, 0 to delete")
}

func (vr *variantRun) runDeleteIdempotent() {
	defer vr.setupWithCleanup()()

	bundleName := "test-bundle-" + vr.uniqueName
	statePath := "/Workspace/Users/" + vr.currentUser + "/.bundle/" + bundleName + "/default/state"

	deployArgs := []string{"bundle", "deploy"}
	if vr.readPlan {
		deployArgs = append(deployArgs, "--plan", vr.writePlanFile("plan_initial.json"))
	}
	vr.mustCLI(deployArgs...)

	dotDatabricks := filepath.Join(vr.tmpDir, ".databricks")
	backupDir := filepath.Join(vr.tmpDir, ".databricks.backup")
	testutil.CopyDirectory(vr.t, dotDatabricks, backupDir)

	emptyConfig := fmt.Sprintf("bundle:\n  name: %s\n\nresources: {}\n", bundleName)
	require.NoError(vr.t, os.WriteFile(filepath.Join(vr.tmpDir, "databricks.yml"), []byte(emptyConfig), 0o600))

	deleteArgs := []string{"bundle", "deploy", "--auto-approve"}
	if vr.readPlan {
		deleteArgs = append(deleteArgs, "--plan", vr.writePlanFile("plan_delete.json"))
	}
	vr.mustCLI(deleteArgs...)

	require.NoError(vr.t, os.RemoveAll(dotDatabricks))
	require.NoError(vr.t, os.Rename(backupDir, dotDatabricks))

	vr.mustCLI("workspace", "delete", "--recursive", statePath)

	delete2Args := []string{"bundle", "deploy", "--auto-approve"}
	if vr.readPlan {
		delete2Args = append(delete2Args, "--plan", vr.writePlanFile("plan_delete2.json"))
	}
	vr.mustCLI(delete2Args...)
}

func (vr *variantRun) runDestroyIdempotent() {
	defer vr.setupWithCleanup()()

	bundleName := "test-bundle-" + vr.uniqueName
	rootPath := "/Workspace/Users/" + vr.currentUser + "/.bundle/" + bundleName + "/default"

	deployArgs := []string{"bundle", "deploy"}
	if vr.readPlan {
		deployArgs = append(deployArgs, "--plan", vr.writePlanFile("plan_initial.json"))
	}
	vr.mustCLI(deployArgs...)

	dotDatabricks := filepath.Join(vr.tmpDir, ".databricks")
	backupDir := filepath.Join(vr.tmpDir, ".databricks.backup")
	testutil.CopyDirectory(vr.t, dotDatabricks, backupDir)

	vr.mustCLI("bundle", "destroy", "--auto-approve")

	require.NoError(vr.t, os.RemoveAll(dotDatabricks))
	require.NoError(vr.t, os.Rename(backupDir, dotDatabricks))

	vr.mustCLI("workspace", "mkdirs", rootPath)
	vr.mustCLI("bundle", "destroy", "--auto-approve")
}

func (vr *variantRun) runValidateBitmap() {
	vr.renderConfig()

	vr.mustCLI("bundle", "validate")
	vr.mustCLI("bundle", "validate", "-o", "json")

	bitmapText := vr.mustCLI("bundle", "bitmap", "bitmap", "-o", "text")
	assert.Contains(vr.t, bitmapText, "P   bundle.name")

	bitmapJSON := vr.mustCLI("bundle", "bitmap", "bitmap", "-o", "json")
	bitmapEncoded := vr.mustCLI("bundle", "bitmap", "bitmap")

	decodedText := vr.mustCLIWithStdin(bitmapEncoded, "bundle", "bitmap", "decode")
	decodedJSON := vr.mustCLIWithStdin(bitmapEncoded, "bundle", "bitmap", "decode", "-o", "json")

	assert.Equal(vr.t, bitmapText, decodedText)
	assert.Equal(vr.t, bitmapJSON, decodedJSON)

	worker, err := vr.runner.getBitmapWorker()
	require.NoError(vr.t, err)
	pyText, pyJSON, err := worker.decode(bitmapEncoded)
	require.NoError(vr.t, err)
	assert.Equal(vr.t, bitmapText, pyText)
	assert.Equal(vr.t, bitmapJSON, pyJSON)
}

func assertNoPanicOrInternalError(t *testing.T, output string, err error) {
	t.Helper()
	assert.NotContains(t, output, "panic:")
	assert.NotContains(t, output, "internal error")
	if err != nil {
		assert.NotContains(t, err.Error(), "panic:")
		assert.NotContains(t, err.Error(), "internal error")
	}
}

func stripCanRemoveLines(s string) string {
	var out strings.Builder
	for line := range strings.SplitAfterSeq(s, "\n") {
		if strings.Contains(line, "# CAN_REMOVE") {
			continue
		}
		out.WriteString(line)
	}
	return out.String()
}

type planFile struct {
	Plan map[string]struct {
		Action    string `json:"action"`
		ChangesID bool   `json:"changes_id"`
	} `json:"plan"`
}

// decodePlan decodes raw and requires its plan, as the bash verifiers' data["plan"] does.
func decodePlan(t *testing.T, raw string) planFile {
	t.Helper()
	var p planFile
	require.NoErrorf(t, json.Unmarshal([]byte(raw), &p), "invalid plan JSON:\n%s", raw)
	require.NotNilf(t, p.Plan, "plan JSON has no plan:\n%s", raw)
	return p
}

func verifyNoDriftJSON(t *testing.T, raw string) {
	t.Helper()
	p := decodePlan(t, raw)
	var changes []string
	for key, entry := range p.Plan {
		if entry.Action != "skip" {
			changes = append(changes, fmt.Sprintf("Unexpected action=%q for %s", entry.Action, key))
		}
	}
	slices.Sort(changes)
	require.Emptyf(t, changes, "drift detected:\n%s\nplan:\n%s", strings.Join(changes, "\n"), raw)
}

func verifyUpdateJSON(t *testing.T, raw string) {
	t.Helper()
	p := decodePlan(t, raw)
	updates := 0
	var unexpected []string
	for key, entry := range p.Plan {
		switch {
		case entry.ChangesID:
			unexpected = append(unexpected, "Unexpected ID change for "+key)
		case entry.Action == "update":
			updates++
		case entry.Action == "skip":
		default:
			unexpected = append(unexpected, fmt.Sprintf("Unexpected action=%q for %s", entry.Action, key))
		}
	}
	if updates == 0 {
		unexpected = append(unexpected, "Expected at least one update action, found none")
	}
	slices.Sort(unexpected)
	require.Emptyf(t, unexpected, "update check failed:\n%s\nplan:\n%s", strings.Join(unexpected, "\n"), raw)
}

// envsubstString mirrors acceptance/bin/envsubst.py: expands $VAR and ${VAR}
// while leaving $$VAR and $${VAR} untouched.
func envsubstString(text string, lookup func(string) string) string {
	var out strings.Builder
	out.Grow(len(text))
	for i := 0; i < len(text); {
		if text[i] != '$' || (i > 0 && text[i-1] == '$') {
			out.WriteByte(text[i])
			i++
			continue
		}
		if i+1 < len(text) && text[i+1] == '{' {
			end := strings.IndexByte(text[i+2:], '}')
			if end > 0 && isEnvIdentifier(text[i+2:i+2+end]) {
				name := text[i+2 : i+2+end]
				out.WriteString(lookup(name))
				i = i + 2 + end + 1
				continue
			}
		} else if i+1 < len(text) && isEnvIdentStart(text[i+1]) {
			j := i + 2
			for j < len(text) && isEnvIdentCont(text[j]) {
				j++
			}
			out.WriteString(lookup(text[i+1 : j]))
			i = j
			continue
		}
		out.WriteByte(text[i])
		i++
	}
	return out.String()
}

func isEnvIdentStart(b byte) bool {
	return (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z') || b == '_'
}

func isEnvIdentCont(b byte) bool {
	return isEnvIdentStart(b) || (b >= '0' && b <= '9')
}

func isEnvIdentifier(s string) bool {
	if s == "" || !isEnvIdentStart(s[0]) {
		return false
	}
	for i := 1; i < len(s); i++ {
		if !isEnvIdentCont(s[i]) {
			return false
		}
	}
	return true
}

func mapToEnvSlice(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k, v := range m {
		out = append(out, k+"="+v)
	}
	slices.Sort(out)
	return out
}

// --- replay_tfstate.py port ---

var (
	replayIDFields    = []string{"job_id", "pipeline_id", "dashboard_id", "experiment_id", "cluster_id", "full_name", "id", "name"}
	replayNameFields  = []string{"name", "display_name", "full_name", "cluster_name"}
	replayBackendUUID = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}`) })
)

type recordedTFRequest struct {
	Method string         `json:"method"`
	Path   string         `json:"path"`
	Q      map[string]any `json:"q"`
	Body   any            `json:"body"`
}

func decodeJSONUseNumber(raw string, dst any) error {
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	return dec.Decode(dst)
}

func isBackendValue(v any) bool {
	if v == nil {
		return false
	}
	s := fmt.Sprint(v)
	if replayBackendUUID().MatchString(s) || strings.HasPrefix(s, "s3://") {
		return true
	}
	if len(s) < 15 {
		return false
	}
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// idMapping maps old ids to new ones in insertion order, as replay_tfstate.py's dict does: an id
// may contain another (a UUID inside an s3:// path), so the order of replacement matters.
type idMapping struct {
	keys []string
	ids  map[string]string
}

func (m *idMapping) set(old, newID string) {
	if m.ids == nil {
		m.ids = map[string]string{}
	}
	if _, ok := m.ids[old]; !ok {
		m.keys = append(m.keys, old)
	}
	m.ids[old] = newID
}

func applyIDMap(text string, idMap *idMapping) string {
	for _, old := range idMap.keys {
		text = strings.ReplaceAll(text, old, idMap.ids[old])
	}
	return text
}

func (vr *variantRun) replayAPI(client *http.Client, method, path string, body any) map[string]any {
	vr.t.Helper()
	var bodyReader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		require.NoError(vr.t, err)
		bodyReader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(vr.ctx, strings.ToUpper(method), strings.TrimRight(vr.host, "/")+path, bodyReader)
	require.NoError(vr.t, err)
	req.Header.Set("Authorization", "Bearer "+vr.token)
	req.Header.Set("User-Agent", "replay_tfstate")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := client.Do(req)
	require.NoError(vr.t, err)
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(resp.Body)
	require.NoError(vr.t, err)
	require.Lessf(vr.t, resp.StatusCode, 400, "replay_tfstate: %s %s failed: HTTP %d\n%s", method, path, resp.StatusCode, string(respBytes))

	if strings.TrimSpace(string(respBytes)) == "" {
		return map[string]any{}
	}
	var parsed map[string]any
	require.NoError(vr.t, decodeJSONUseNumber(string(respBytes), &parsed))
	return parsed
}

func (vr *variantRun) replayTFState(requestsFile, tfstateFile string) {
	vr.t.Helper()
	reqRawBytes, err := os.ReadFile(requestsFile)
	require.NoError(vr.t, err)
	stateRawBytes, err := os.ReadFile(tfstateFile)
	require.NoError(vr.t, err)

	reqRaw := string(reqRawBytes)
	stateRaw := string(stateRawBytes)

	if vr.uniqueName != "" {
		reqRaw = strings.ReplaceAll(reqRaw, "[UNIQUE_NAME]", vr.uniqueName)
		stateRaw = strings.ReplaceAll(stateRaw, "[UNIQUE_NAME]", vr.uniqueName)
	}
	host := strings.TrimRight(vr.host, "/")
	if host != "" {
		reqRaw = strings.ReplaceAll(reqRaw, "[DATABRICKS_URL]", host)
	}

	var requests []recordedTFRequest
	require.NoError(vr.t, decodeJSONUseNumber(reqRaw, &requests))

	var tfstate struct {
		Resources []struct {
			Mode      string `json:"mode"`
			Instances []struct {
				Attributes map[string]any `json:"attributes"`
			} `json:"instances"`
		} `json:"resources"`
	}
	require.NoError(vr.t, decodeJSONUseNumber(stateRaw, &tfstate))

	nameToAttrs := make(map[string]map[string]any)
	for _, res := range tfstate.Resources {
		if res.Mode != "managed" || len(res.Instances) == 0 {
			continue
		}
		attrs := res.Instances[0].Attributes
		if _, ok := attrs["id"]; !ok {
			continue
		}
		for _, nf := range replayNameFields {
			if v, ok := attrs[nf]; ok && v != nil && fmt.Sprint(v) != "" {
				nameToAttrs[fmt.Sprint(v)] = attrs
			}
		}
	}

	client := &http.Client{Transport: vr.server.RoundTripper()}
	idMap := &idMapping{}

	for _, req := range requests {
		path := applyIDMap(req.Path, idMap)
		if len(req.Q) > 0 {
			vals := url.Values{}
			for k, rawVal := range req.Q {
				if list, ok := rawVal.([]any); ok {
					for _, item := range list {
						vals.Add(k, applyIDMap(fmt.Sprint(item), idMap))
					}
				} else {
					vals.Add(k, applyIDMap(fmt.Sprint(rawVal), idMap))
				}
			}
			path += "?" + vals.Encode()
		}

		body := req.Body
		if body != nil {
			b, err := json.Marshal(body)
			require.NoError(vr.t, err)
			mapped := applyIDMap(string(b), idMap)
			require.NoError(vr.t, decodeJSONUseNumber(mapped, &body))
		}

		resp := vr.replayAPI(client, req.Method, path, body)

		var createName string
		if bodyMap, ok := body.(map[string]any); ok {
			for _, nf := range replayNameFields {
				if v, ok := bodyMap[nf]; ok && v != nil && fmt.Sprint(v) != "" {
					createName = fmt.Sprint(v)
					break
				}
			}
		}

		if req.Method == http.MethodPost && createName != "" {
			if attrs, ok := nameToAttrs[createName]; ok {
				if fmt.Sprint(attrs["id"]) != createName {
					var newID string
					var found bool
					for _, f := range replayIDFields {
						if v, ok := resp[f]; ok && v != nil {
							newID = fmt.Sprint(v)
							found = true
							break
						}
					}
					require.Truef(vr.t, found, "replay_tfstate: no id in response to %s: %v", req.Path, resp)
					idMap.set(fmt.Sprint(attrs["id"]), newID)
				} else {
					minted := resp["id"]
					if minted == nil && strings.HasSuffix(req.Path, "/mlflow/registered-models/create") {
						g := vr.replayAPI(client, http.MethodGet, "/api/2.0/mlflow/databricks/registered-models/get?name="+url.QueryEscape(createName), nil)
						if rm, ok := g["registered_model_databricks"].(map[string]any); ok {
							minted = rm["id"]
						}
					}
					if isBackendValue(minted) {
						for k, v := range attrs {
							if k != "id" && isBackendValue(v) {
								idMap.set(fmt.Sprint(v), fmt.Sprint(minted))
							}
						}
					}
				}
				for k, v := range resp {
					if old, ok := attrs[k]; ok && old != nil && fmt.Sprint(old) != fmt.Sprint(v) && isBackendValue(old) {
						idMap.set(fmt.Sprint(old), fmt.Sprint(v))
					}
				}
			}
		}
	}

	outDir := filepath.Join(vr.tmpDir, ".databricks", "bundle", "default", "terraform")
	require.NoError(vr.t, os.MkdirAll(outDir, 0o755))
	localPath := filepath.Join(outDir, "terraform.tfstate")
	writtenState := applyIDMap(stateRaw, idMap)
	require.NoError(vr.t, os.WriteFile(localPath, []byte(writtenState), 0o600))

	valOut := vr.mustCLI("bundle", "validate", "--output", "json")
	var valResp struct {
		Workspace struct {
			StatePath string `json:"state_path"`
		} `json:"workspace"`
	}
	require.NoError(vr.t, json.Unmarshal([]byte(valOut), &valResp))
	stateDir := valResp.Workspace.StatePath
	require.NotEmpty(vr.t, stateDir)

	vr.replayAPI(client, http.MethodPost, "/api/2.0/workspace/mkdirs", map[string]any{"path": stateDir})
	encoded := base64.StdEncoding.EncodeToString([]byte(writtenState))
	vr.replayAPI(client, http.MethodPost, "/api/2.0/workspace/import", map[string]any{
		"path":      stateDir + "/terraform.tfstate",
		"format":    "AUTO",
		"content":   encoded,
		"overwrite": true,
	})
}

// --- Persistent Python worker for validate_bitmap ---

const bitmapWorkerScript = `
import json
import sys
from databricks.bundles._bitmap import decode, decode_json

for line in sys.stdin:
    line = line.strip()
    if not line:
        continue
    try:
        req = json.loads(line)
        encoded = req["encoded"]
        text = "".join(l + "\n" for l in decode(encoded))
        js = json.dumps(decode_json(encoded), indent=2) + "\n"
        resp = {"text": text, "json": js}
    except Exception as e:
        resp = {"error": str(e)}
    sys.stdout.write(json.dumps(resp) + "\n")
    sys.stdout.flush()
`

type bitmapPythonWorker struct {
	mu     sync.Mutex
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout *bufio.Reader
	stderr bytes.Buffer
}

func startBitmapPythonWorker(wheelPath string, baseEnv map[string]string) (*bitmapPythonWorker, error) {
	envMap := maps.Clone(baseEnv)
	if existing := envMap["PYTHONPATH"]; existing != "" {
		envMap["PYTHONPATH"] = wheelPath + string(os.PathListSeparator) + existing
	} else {
		envMap["PYTHONPATH"] = wheelPath
	}

	// exec.Command searches the test process's PATH; the variant's PATH picks the Python the old suite runs.
	// Windows installs usually provide only python.exe.
	python, err := lookPathIn("python3", envMap["PATH"])
	if err != nil {
		python, err = lookPathIn("python", envMap["PATH"])
	}
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(python, "-u", "-c", bitmapWorkerScript)
	cmd.Env = mapToEnvSlice(envMap)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	w := &bitmapPythonWorker{
		cmd:    cmd,
		stdin:  stdin,
		stdout: bufio.NewReader(stdoutPipe),
	}
	cmd.Stderr = &w.stderr
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start bitmap python worker: %w", err)
	}
	return w, nil
}

// lookPathIn finds an executable the way a shell with PATH set to path would.
func lookPathIn(name, path string) (string, error) {
	for _, dir := range filepath.SplitList(path) {
		candidate := filepath.Join(dir, name)
		if runtime.GOOS == "windows" {
			candidate += ".exe"
		}
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("%s not found in PATH %q", name, path)
}

func (w *bitmapPythonWorker) decode(encoded string) (string, string, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	reqBytes, err := json.Marshal(map[string]string{"encoded": encoded})
	if err != nil {
		return "", "", err
	}
	reqBytes = append(reqBytes, '\n')
	if _, err := w.stdin.Write(reqBytes); err != nil {
		return "", "", fmt.Errorf("write to bitmap worker: %w (stderr: %s)", err, w.stderr.String())
	}
	line, err := w.stdout.ReadBytes('\n')
	if err != nil {
		return "", "", fmt.Errorf("read from bitmap worker: %w (stderr: %s)", err, w.stderr.String())
	}
	var resp struct {
		Text  string `json:"text"`
		JSON  string `json:"json"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal(line, &resp); err != nil {
		return "", "", err
	}
	if resp.Error != "" {
		return "", "", errors.New(resp.Error)
	}
	return resp.Text, resp.JSON, nil
}

func (w *bitmapPythonWorker) close() {
	w.mu.Lock()
	defer w.mu.Unlock()
	_ = w.stdin.Close()
	_ = w.cmd.Wait()
}

// --- Warm Python worker pool & cross-variant cache for pydabs configs ---

type pydabsCacheEntry struct {
	output       string
	diagnostics  string
	locations    string
	hasLocations bool
	stdout       string
	stderr       string
	exitCode     int
}

type pydabsCacheSlot struct {
	get func() (pydabsCacheEntry, error)
}

func (vr *variantRun) canonicalizeForCache(s string) string {
	s = strings.ReplaceAll(s, vr.uniqueName, "__INV_UNIQUE__")
	// Python reports the resolved cwd (on macOS /var is /private/var). The resolved path holds
	// the plain one, so it goes first.
	if real, err := filepath.EvalSymlinks(vr.tmpDir); err == nil && real != vr.tmpDir {
		s = strings.ReplaceAll(s, filepath.ToSlash(real), "__INV_TMPDIR__")
		s = strings.ReplaceAll(s, real, "__INV_TMPDIR__")
	}
	s = strings.ReplaceAll(s, filepath.ToSlash(vr.tmpDir), "__INV_TMPDIR__")
	if vr.tmpDir != filepath.ToSlash(vr.tmpDir) {
		s = strings.ReplaceAll(s, vr.tmpDir, "__INV_TMPDIR__")
	}
	return s
}

func (vr *variantRun) restoreFromCache(s string) string {
	if strings.Contains(s, "__INV_UNIQUE__") {
		s = strings.ReplaceAll(s, "__INV_UNIQUE__", vr.uniqueName)
	}
	if strings.Contains(s, "__INV_TMPDIR__") {
		s = strings.ReplaceAll(s, "__INV_TMPDIR__", filepath.ToSlash(vr.tmpDir))
	}
	return s
}

func (vr *variantRun) installPydabsStub() {
	ctx, stub := process.WithStub(vr.ctx)
	vr.ctx = ctx
	stub.WithCallback(func(cmd *exec.Cmd) error {
		if len(cmd.Args) < 3 || cmd.Args[1] != "-m" || cmd.Args[2] != "databricks.bundles.build" {
			return cmd.Run()
		}

		var phase, inputPath, outputPath, diagPath, locPath string
		for i := 3; i+1 < len(cmd.Args); i += 2 {
			switch cmd.Args[i] {
			case "--phase":
				phase = cmd.Args[i+1]
			case "--input":
				inputPath = cmd.Args[i+1]
			case "--output":
				outputPath = cmd.Args[i+1]
			case "--diagnostics":
				diagPath = cmd.Args[i+1]
			case "--locations":
				locPath = cmd.Args[i+1]
			}
		}
		if phase == "" || inputPath == "" || outputPath == "" || diagPath == "" {
			return cmd.Run()
		}

		inputBytes, err := os.ReadFile(inputPath)
		if err != nil {
			return err
		}
		canonInput := vr.canonicalizeForCache(string(inputBytes))
		sum := sha256.Sum256([]byte(vr.inputConfig + "|" + phase + "|" + canonInput))
		cacheKey := hex.EncodeToString(sum[:])

		vr.runner.pyCacheMu.Lock()
		slot := vr.runner.pyCache[cacheKey]
		if slot == nil {
			envSlice := cmd.Env
			cmdArgs := slices.Clone(cmd.Args[3:])
			cmdDir := cmd.Dir
			slot = &pydabsCacheSlot{
				get: sync.OnceValues(func() (pydabsCacheEntry, error) {
					pool, perr := vr.runner.getPydabsPool()
					if perr != nil {
						return pydabsCacheEntry{}, perr
					}

					envMap := make(map[string]string, len(envSlice))
					for _, kv := range envSlice {
						k, v, ok := strings.Cut(kv, "=")
						if ok {
							envMap[k] = v
						}
					}

					argv := append([]string{"databricks.bundles.build"}, cmdArgs...)
					stdout, stderr, exitCode, rerr := pool.run(argv, cmdDir, envMap)
					if rerr != nil {
						return pydabsCacheEntry{}, rerr
					}

					outBytes, oerr := os.ReadFile(outputPath)
					diagBytes, derr := os.ReadFile(diagPath)
					if oerr != nil || derr != nil {
						return pydabsCacheEntry{}, errors.Join(oerr, derr)
					}
					var locStr string
					var hasLoc bool
					if locPath != "" {
						if lb, lerr := os.ReadFile(locPath); lerr == nil {
							locStr = vr.canonicalizeForCache(string(lb))
							hasLoc = true
						}
					}

					return pydabsCacheEntry{
						output:       vr.canonicalizeForCache(string(outBytes)),
						diagnostics:  vr.canonicalizeForCache(string(diagBytes)),
						locations:    locStr,
						hasLocations: hasLoc,
						stdout:       vr.canonicalizeForCache(stdout),
						stderr:       vr.canonicalizeForCache(stderr),
						exitCode:     exitCode,
					}, nil
				}),
			}
			vr.runner.pyCache[cacheKey] = slot
		}
		vr.runner.pyCacheMu.Unlock()

		entry, err := slot.get()
		if err != nil {
			return err
		}
		if err := os.WriteFile(outputPath, []byte(vr.restoreFromCache(entry.output)), 0o600); err != nil {
			return err
		}
		if err := os.WriteFile(diagPath, []byte(vr.restoreFromCache(entry.diagnostics)), 0o600); err != nil {
			return err
		}
		if locPath != "" && entry.hasLocations {
			if err := os.WriteFile(locPath, []byte(vr.restoreFromCache(entry.locations)), 0o600); err != nil {
				return err
			}
		}
		if cmd.Stdout != nil && entry.stdout != "" {
			_, _ = io.WriteString(cmd.Stdout, vr.restoreFromCache(entry.stdout))
		}
		if cmd.Stderr != nil && entry.stderr != "" {
			_, _ = io.WriteString(cmd.Stderr, vr.restoreFromCache(entry.stderr))
		}
		if entry.exitCode != 0 {
			return fmt.Errorf("exit status %d", entry.exitCode)
		}
		return nil
	})
}

const pydabsWorkerScript = `
import io
import json
import logging
import os
import sys
import traceback

import databricks.bundles.build as build

_BASE_MODULES = set(sys.modules.keys())
_REAL_STDOUT = sys.stdout
_REAL_STDERR = sys.stderr

for line in sys.stdin:
    line = line.strip()
    if not line:
        continue
    req = json.loads(line)
    out_buf = io.StringIO()
    err_buf = io.StringIO()
    rc = 0
    err_msg = ""
    old_cwd = os.getcwd()
    old_env = os.environ.copy()
    old_path = list(sys.path)
    try:
        os.chdir(req["dir"])
        sys.path.insert(0, req["dir"])
        os.environ.clear()
        os.environ.update(req["env"])
        sys.stdout = out_buf
        sys.stderr = err_buf
        logging.root.handlers.clear()
        rc = build.main(req["argv"])
    except SystemExit as e:
        rc = e.code if isinstance(e.code, int) else 1
    except Exception:
        rc = 1
        err_msg = traceback.format_exc()
    finally:
        sys.stdout = _REAL_STDOUT
        sys.stderr = _REAL_STDERR
        sys.path[:] = old_path
        os.environ.clear()
        os.environ.update(old_env)
        os.chdir(old_cwd)
        for mod in list(sys.modules.keys()):
            if mod not in _BASE_MODULES:
                del sys.modules[mod]

    resp = {
        "rc": rc,
        "stdout": out_buf.getvalue(),
        "stderr": err_buf.getvalue(),
        "error": err_msg,
    }
    _REAL_STDOUT.write(json.dumps(resp) + "\n")
    _REAL_STDOUT.flush()
`

type pydabsWorker struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout *bufio.Reader
	stderr bytes.Buffer
}

type pydabsWorkerPool struct {
	ch      chan *pydabsWorker
	workers []*pydabsWorker
}

func startPydabsWorkerPool(pyExe string, baseEnv map[string]string, size int) (*pydabsWorkerPool, error) {
	ch := make(chan *pydabsWorker, size)
	workers := make([]*pydabsWorker, size)
	envSlice := mapToEnvSlice(baseEnv)
	var wg sync.WaitGroup
	errs := make([]error, size)
	for i := range size {
		wg.Go(func() {
			cmd := exec.Command(pyExe, "-u", "-c", pydabsWorkerScript)
			cmd.Env = envSlice
			stdin, err := cmd.StdinPipe()
			if err != nil {
				errs[i] = err
				return
			}
			stdoutPipe, err := cmd.StdoutPipe()
			if err != nil {
				errs[i] = err
				return
			}
			w := &pydabsWorker{
				cmd:    cmd,
				stdin:  stdin,
				stdout: bufio.NewReader(stdoutPipe),
			}
			cmd.Stderr = &w.stderr
			if err := cmd.Start(); err != nil {
				errs[i] = fmt.Errorf("start pydabs python worker: %w", err)
				return
			}
			workers[i] = w
		})
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			for _, w := range workers {
				if w != nil {
					_ = w.stdin.Close()
					_ = w.cmd.Wait()
				}
			}
			return nil, err
		}
	}
	for _, w := range workers {
		ch <- w
	}
	return &pydabsWorkerPool{ch: ch, workers: workers}, nil
}

func (p *pydabsWorkerPool) run(argv []string, dir string, envMap map[string]string) (string, string, int, error) {
	w := <-p.ch
	defer func() { p.ch <- w }()

	reqBytes, err := json.Marshal(map[string]any{
		"argv": argv,
		"dir":  dir,
		"env":  envMap,
	})
	if err != nil {
		return "", "", 1, err
	}
	reqBytes = append(reqBytes, '\n')
	if _, err := w.stdin.Write(reqBytes); err != nil {
		return "", "", 1, fmt.Errorf("write to pydabs worker: %w (stderr: %s)", err, w.stderr.String())
	}
	line, err := w.stdout.ReadBytes('\n')
	if err != nil {
		return "", "", 1, fmt.Errorf("read from pydabs worker: %w (stderr: %s)", err, w.stderr.String())
	}
	var resp struct {
		RC     int    `json:"rc"`
		Stdout string `json:"stdout"`
		Stderr string `json:"stderr"`
		Error  string `json:"error"`
	}
	if err := json.Unmarshal(line, &resp); err != nil {
		return "", "", 1, err
	}
	if resp.Error != "" {
		return resp.Stdout, resp.Stderr + "\n" + resp.Error, resp.RC, nil
	}
	return resp.Stdout, resp.Stderr, resp.RC, nil
}

func (p *pydabsWorkerPool) close() {
	for _, w := range p.workers {
		_ = w.stdin.Close()
	}
	var wg sync.WaitGroup
	for _, w := range p.workers {
		wg.Go(func() { _ = w.cmd.Wait() })
	}
	wg.Wait()
}
