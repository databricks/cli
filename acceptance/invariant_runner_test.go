// The per-run setup of TestInvariant (env, Python venvs, test servers, data files) and variantRun,
// which runs one variant's CLI calls in-process or, with -clipath, as a binary.

package acceptance_test

import (
	"bytes"
	"context"
	"encoding/base32"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/databricks/cli/acceptance/bundle/invariant"
	"github.com/databricks/cli/acceptance/fixtures/oldcli"

	"github.com/databricks/cli/acceptance/internal"
	"github.com/databricks/cli/cmd"
	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/auth"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/httptransport"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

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

	// cliPath is the CLI binary to run, "" to run the CLI in-process (see invariantCLIPath).
	cliPath string
	// wheelPath is the databricks-bundles wheel the pydabs configs and the bitmap check use,
	// "" for the package in python/ (-wheelpath).
	wheelPath string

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
		if err := r.createVenv(sharedVenvDir, baseEnv); err != nil {
			return "", err
		}
		return sharedVenvDir, nil
	})

	r.getBitmapWorker = sync.OnceValues(func() (*bitmapPythonWorker, error) {
		// A wheel is a zip archive, which Python imports from PYTHONPATH as it does a directory.
		pythonPath := pythonSrcDir
		if r.wheelPath != "" {
			pythonPath = r.wheelPath
		}
		w, err := startBitmapPythonWorker(pythonPath, baseEnv)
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

// createVenv creates a venv at venvDir with databricks-bundles: the -wheelpath wheel, or the
// package in python/.
func (r *invariantRunner) createVenv(venvDir string, env map[string]string) error {
	if r.wheelPath != "" {
		return createWheelVenv(venvDir, r.wheelPath, env)
	}
	return createEditableVenv(venvDir, filepath.Join(r.cwd, "..", "python"), env)
}

// createWheelVenv creates a venv at venvDir with the databricks-bundles wheel at wheelPath.
func createWheelVenv(venvDir, wheelPath string, baseEnv map[string]string) error {
	envSlice := mapToEnvSlice(baseEnv)
	for _, args := range [][]string{
		{"venv", "--quiet", venvDir},
		{"pip", "install", "--quiet", "--python", venvDir, wheelPath},
	} {
		cmd := exec.Command("uv", args...)
		cmd.Env = envSlice
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("uv %s failed: %w\n%s", strings.Join(args, " "), err, out)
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
		// A CLI binary, the one under test or v0.293.0, reaches the server over the network.
		if suiteName == "continue_293" || r.cliPath != "" {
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
	if server != nil && r.cliPath == "" {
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
	// The stub replaces the processes the in-process CLI starts; a CLI binary starts its own.
	if strings.Contains(inputConfig, "pydabs") && r.cliPath == "" {
		vr.installPydabsStub()
	}

	run := invariant.Lookup(suiteName)
	if run == nil {
		t.Fatalf("unknown invariant suite %q", suiteName)
	}
	assert.NoError(t, invariant.RunSuite(vr, run))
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

func (vr *variantRun) T() *testing.T            { return vr.t }
func (vr *variantRun) Context() context.Context { return vr.ctx }
func (vr *variantRun) TmpDir() string           { return vr.tmpDir }
func (vr *variantRun) UniqueName() string       { return vr.uniqueName }
func (vr *variantRun) CurrentUser() string      { return vr.currentUser }
func (vr *variantRun) InputConfig() string      { return vr.inputConfig }
func (vr *variantRun) ReadPlan() bool           { return vr.readPlan }
func (vr *variantRun) Environ() []string        { return mapToEnvSlice(vr.variantEnv) }

func (vr *variantRun) CLI293() (string, error) { return vr.runner.getCLI293() }

func (vr *variantRun) FixturePath(suffix string) string {
	return filepath.Join(invariantRootDir, "fixtures", vr.inputConfig+suffix)
}

func (vr *variantRun) DecodeBitmapWithPython(encoded string) (string, string, error) {
	worker, err := vr.runner.getBitmapWorker()
	if err != nil {
		return "", "", err
	}
	return worker.decode(encoded)
}

func (vr *variantRun) setEnv(key, value string) {
	vr.variantEnv[key] = value
	vr.ctx = env.Set(vr.ctx, key, value)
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

// runCLI executes a CLI command in-process, or the -clipath binary in the bundle dir,
// returning stdout, stderr, and error.
func (vr *variantRun) runCLI(stdin io.Reader, args ...string) (string, string, error) {
	if vr.runner.cliPath != "" {
		return vr.execCLI(stdin, args...)
	}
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
	clearCobraFlagCompletions()
	return stdout.String(), stderr.String(), err
}

// execCLI runs the CLI binary with the variant's environment. The in-process CLI reads the
// same environment from vr.ctx, which setEnv keeps in step with vr.variantEnv.
func (vr *variantRun) execCLI(stdin io.Reader, args ...string) (string, string, error) {
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(vr.ctx, vr.runner.cliPath, args...)
	cmd.Dir = vr.tmpDir
	cmd.Env = mapToEnvSlice(vr.variantEnv)
	cmd.Stdin = stdin
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return stdout.String(), stderr.String(), err
}

func (vr *variantRun) MustCLI(args ...string) string {
	vr.t.Helper()
	stdout, stderr, err := vr.runCLI(nil, args...)
	invariant.AssertNoPanicOrInternalError(vr.t, stdout+stderr, err)
	require.NoErrorf(vr.t, err, "databricks %s failed:\nstdout:\n%s\nstderr:\n%s", strings.Join(args, " "), stdout, stderr)
	return stdout
}

func (vr *variantRun) MustCLIWithStdin(stdin string, args ...string) string {
	vr.t.Helper()
	stdout, stderr, err := vr.runCLI(strings.NewReader(stdin), args...)
	invariant.AssertNoPanicOrInternalError(vr.t, stdout+stderr, err)
	require.NoErrorf(vr.t, err, "databricks %s failed:\nstdout:\n%s\nstderr:\n%s", strings.Join(args, " "), stdout, stderr)
	return stdout
}

// RenderConfig copies all of data/, runs any per-config init hook, and
// renders databricks.yml.
func (vr *variantRun) RenderConfig() {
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

// Cleanup destroys the bundle if the suite deployed it. The config's cleanup hook runs either
// way: it undoes the init hook, which RenderConfig ran for every suite.
func (vr *variantRun) Cleanup(deployed bool) {
	if deployed {
		stdout, stderr, err := vr.runCLI(nil, "bundle", "destroy", "--auto-approve")
		invariant.AssertNoPanicOrInternalError(vr.t, stdout+stderr, err)
		assert.NoErrorf(vr.t, err, "bundle destroy cleanup failed for %s:\nstdout:\n%s\nstderr:\n%s", vr.inputConfig, stdout, stderr)
	}
	vr.runConfigCleanupHook()
}

func (vr *variantRun) ExecCLI(binary string, env []string, args ...string) (string, error) {
	cmd := exec.CommandContext(vr.ctx, binary, args...)
	cmd.Dir = vr.tmpDir
	cmd.Env = append(vr.Environ(), env...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (vr *variantRun) runConfigInitHook() {
	vr.t.Helper()
	switch vr.inputConfig {
	// The feature's delta_table_source must already exist, and the harness provisions no tables
	// of its own.
	case "feature.yml.tmpl":
		schemaName := "feat_inv_" + vr.uniqueName
		vr.MustCLI("schemas", "create", schemaName, "main", "-o", "json")
		vr.runSQLStatements([]string{
			fmt.Sprintf("CREATE TABLE main.%s.source_table (id INT, value STRING, timestamp TIMESTAMP) USING DELTA", schemaName),
		}, "45s")
	// Creating a feature spec resolves its lookup table in Unity Catalog. This does what
	// feature_spec_fixtures in acceptance/bundle/script.prepare does for other tests: creates the
	// schema and runs bin/create_feature_spec_fixtures.py's statements.
	case "feature_spec.yml.tmpl":
		schemaName := "fspec_inv_" + vr.uniqueName
		vr.MustCLI("schemas", "create", schemaName, "main", "-o", "json")
		full := "main." + schemaName
		vr.runSQLStatements([]string{
			fmt.Sprintf("CREATE TABLE %s.user_features (user_id INT NOT NULL, age INT, country STRING, CONSTRAINT user_features_pk PRIMARY KEY (user_id))", full),
			fmt.Sprintf("CREATE TABLE %s.tenant_user_features (tenant_id INT NOT NULL, user_id INT NOT NULL, age INT, country STRING, CONSTRAINT tenant_user_features_pk PRIMARY KEY (tenant_id, user_id))", full),
			fmt.Sprintf("CREATE FUNCTION %s.score(x INT) RETURNS DOUBLE LANGUAGE PYTHON AS $$ return float(x) $$", full),
			fmt.Sprintf("CREATE FUNCTION %s.country_score(x INT, y STRING) RETURNS DOUBLE LANGUAGE PYTHON AS $$ return float(x) + len(y) $$", full),
		}, "50s")
	// Its feature's delta_table_source must already exist, as for feature.yml.tmpl.
	case "materialization_set.yml.tmpl":
		schemaName := "matset_inv_" + vr.uniqueName
		vr.MustCLI("schemas", "create", schemaName, "main", "-o", "json")
		vr.runSQLStatements([]string{
			fmt.Sprintf("CREATE TABLE main.%s.source_table (id INT, value STRING, timestamp TIMESTAMP) USING DELTA", schemaName),
		}, "45s")
	// A source table of its own per run, to stay under the limit of 20 synced tables per source.
	case "synced_database_table.yml.tmpl":
		schemaName := "test_synced_" + vr.uniqueName
		vr.MustCLI("schemas", "create", schemaName, "main", "-o", "json")
		vr.runSQLStatements([]string{
			fmt.Sprintf("CREATE TABLE main.%s.trips_source AS SELECT * FROM samples.nyctaxi.trips LIMIT 10", schemaName),
		}, "45s")
	// The configs load their resources with databricks-bundles from the .venv beside them
	// (python.venv_path). One venv shared by all variants saves creating one per variant; a
	// variant gets a venv of its own only where the symlink fails (Windows without the privilege).
	case "job_pydabs_10_tasks.yml.tmpl", "job_pydabs_1000_tasks.yml.tmpl":
		sharedVenv, err := vr.runner.getSharedVenv()
		require.NoError(vr.t, err)
		dstVenv := filepath.Join(vr.tmpDir, ".venv")
		if err := os.Symlink(sharedVenv, dstVenv); err != nil {
			require.NoError(vr.t, vr.runner.createVenv(dstVenv, vr.variantEnv))
		}
	case "secret.yml.tmpl":
		vr.setEnv("BUNDLE_VAR_secret_value", "secret-value")
	// Provisioning an index takes 15-30 minutes, which is why this config used to be left out of
	// cloud runs. No invariant needs a queryable index (they deploy, plan, delete and delete
	// again), so the wait is capped instead of the coverage dropped. It is per config rather
	// than Env in test.toml: this index is three orders of magnitude slower than the next slowest
	// config (cluster, ~100s), and capping every config would leave nothing exercising a real
	// wait after create against a real backend.
	case "vector_search_index.yml.tmpl":
		vr.setEnv("DATABRICKS_BUNDLE_RESOURCE_MAX_WAIT", "30")
	// run_as names a user by email and a service principal by application ID.
	case "zero_ops_agent.yml.tmpl":
		field := "service_principal_name"
		if strings.Contains(vr.variantEnv["CURRENT_USER_NAME"], "@") {
			field = "user_name"
		}
		vr.setEnv("ZERO_OPS_IDENTITY_FIELD", field)
	}
}

// runConfigCleanupHook undoes runConfigInitHook. It ignores errors, as the bash hooks did with
// "|| true": what the init hook created may not exist if it failed partway.
func (vr *variantRun) runConfigCleanupHook() {
	switch vr.inputConfig {
	case "feature.yml.tmpl":
		schemaName := "feat_inv_" + vr.uniqueName
		_, _, _ = vr.runCLI(nil, "tables", "delete", fmt.Sprintf("main.%s.source_table", schemaName))
		_, _, _ = vr.runCLI(nil, "schemas", "delete", "main."+schemaName)
	case "feature_spec.yml.tmpl":
		_, _, _ = vr.runCLI(nil, "schemas", "delete", "main.fspec_inv_"+vr.uniqueName, "--force")
	// The offline materialization leaves tables of its own behind, so the schema is dropped
	// with --force (CASCADE).
	case "materialization_set.yml.tmpl":
		schemaName := "matset_inv_" + vr.uniqueName
		_, _, _ = vr.runCLI(nil, "tables", "delete", fmt.Sprintf("main.%s.source_table", schemaName))
		_, _, _ = vr.runCLI(nil, "schemas", "delete", "main."+schemaName, "--force")
	case "synced_database_table.yml.tmpl":
		schemaName := "test_synced_" + vr.uniqueName
		_, _, _ = vr.runCLI(nil, "tables", "delete", fmt.Sprintf("main.%s.trips_source", schemaName))
		_, _, _ = vr.runCLI(nil, "schemas", "delete", "main."+schemaName)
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

		out := vr.MustCLI("api", "post", "/api/2.0/sql/statements/", "--json", string(payload))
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
			pollOut := vr.MustCLI("api", "get", "/api/2.0/sql/statements/"+resp.StatementID)
			require.NoError(vr.t, json.Unmarshal([]byte(pollOut), &resp))
		}
		require.Equal(vr.t, "SUCCEEDED", resp.Status.State, "SQL statement %q ended in %s", stmt, resp.Status.State)
	}
}
