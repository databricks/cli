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
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/databricks/cli/acceptance/bundle/invariant"
	"github.com/databricks/cli/acceptance/fixtures/oldcli"

	"github.com/databricks/cli/acceptance/internal"
	"github.com/databricks/cli/bundle/direct/dstate"
	"github.com/databricks/cli/cmd"
	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/auth"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/httptransport"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/cli/libs/testdiff"
	"github.com/databricks/cli/libs/testproxy"
	"github.com/databricks/cli/libs/testserver"
	sdkconfig "github.com/databricks/databricks-sdk-go/config"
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
	// proxiedSuites are the suites that run on cloud through a libs/testproxy proxy, whose request
	// faults stand in for the fake server's (see invariantCloudSuitesEnv).
	proxiedSuites map[string]bool

	// coverage collects the field ops of the variants' plans, nil without -invariantcoverage.
	coverage *invariant.Coverage

	// cliPath is the CLI binary to run, "" to run the CLI in-process (see invariantCLIPath).
	cliPath string
	// wheelPath is the databricks-bundles wheel the pydabs configs and the bitmap check use,
	// "" for the package in python/ (-wheelpath).
	wheelPath string

	// lookupSuite returns the suite of a name, invariant.Lookup unless a test runs suites of its own.
	lookupSuite func(name string) invariant.Suite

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

	subtestRules subtestRules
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
		lookupSuite: invariant.Lookup,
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

	// Start without the host variables TestAccept also leaves out.
	for _, k := range internal.HostEnvVars {
		delete(m, k)
	}
	// HOME is per variant, and these would point codex and copilot back to the host's.
	delete(m, "CODEX_HOME")
	delete(m, "COPILOT_HOME")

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
		m[retry.FakeClockVariable] = "1"
		m["DATABRICKS_CLI_DISABLE_TELEMETRY"] = "true"
		m["DATABRICKS_CACHE_ENABLED"] = "false"
		m["DATABRICKS_CACHE_DIR"] = os.DevNull
		m["GOGC"] = "800"
		for name, id := range internal.LocalResourceIDs {
			if m[name] == "" {
				m[name] = id
			}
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

// runVariant runs a variant, then, in fault mode and if it passed, faultCount fault runs of it
// (-1 for all), each a fresh variant with one request failed (see runFaultRuns).
func (r *invariantRunner) runVariant(
	t *testing.T,
	suiteName, dir string,
	cfg internal.TestConfig,
	envset, testEnv []string,
	faultCount int,
) {
	t.Helper()
	r.subtestRules.add(suiteName, cfg.EnvMatrixExclude)
	clean := r.runVariantOnce(t, suiteName, dir, cfg, envset, testEnv, nil)
	if !internal.FaultMode() || t.Failed() {
		return
	}
	runFaultRuns(t, cfg, clean, faultCount, false, func(t *testing.T, fault *testserver.RequestFault) *internal.FaultRun {
		return r.runVariantOnce(t, suiteName, dir, cfg, envset, testEnv, fault)
	})
}

func (r *invariantRunner) newUniqueName() string {
	id := uuid.New()
	return ciUniqueName(r.bundleNamePrefix, strings.ToLower(strings.Trim(base32.StdEncoding.EncodeToString(id[:]), "=")))
}

// variantTimeout returns a variant's timeout: the config's, scaled on CI, and on cloud at least
// cloudTimeout (invariantCloudTimeoutEnv) if set. That one isn't scaled: a run sets its go test
// -timeout with it. An unsampled by-hand run deploys once per step or cut, which takes longer than
// TimeoutCloud for configs such as apps.
func variantTimeout(cfg internal.TestConfig, goos string, isCloud, onCI bool, cloudTimeout string) (time.Duration, error) {
	timeout := cfg.Timeout
	if goos == "windows" {
		if isCloud {
			timeout = max(timeout, cfg.TimeoutWindows, cfg.TimeoutCloud)
		} else {
			timeout = max(timeout, cfg.TimeoutWindows)
		}
	} else if isCloud {
		timeout = max(timeout, cfg.TimeoutCloud)
	}
	if onCI {
		timeout = time.Duration(float64(timeout) * cfg.TimeoutCIMultiplier)
	}
	if isCloud && cloudTimeout != "" {
		d, err := time.ParseDuration(cloudTimeout)
		if err != nil {
			return 0, fmt.Errorf("%s=%q: %w", invariantCloudTimeoutEnv, cloudTimeout, err)
		}
		timeout = max(timeout, d)
	}
	return timeout, nil
}

func TestVariantTimeout(t *testing.T) {
	cfg := internal.TestConfig{Timeout: 10 * time.Minute, TimeoutCloud: 25 * time.Minute, TimeoutCIMultiplier: 2}
	for _, c := range []struct {
		name         string
		isCloud      bool
		onCI         bool
		cloudTimeout string
		want         time.Duration
	}{
		{"local", false, false, "3h", 10 * time.Minute},
		{"cloud", true, false, "", 25 * time.Minute},
		{"cloud on CI is scaled", true, true, "", 50 * time.Minute},
		{"the setting raises it", true, false, "3h", 3 * time.Hour},
		{"the setting is not scaled", true, true, "3h", 3 * time.Hour},
		{"the setting never shortens it", true, true, "1m", 50 * time.Minute},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := variantTimeout(cfg, "linux", c.isCloud, c.onCI, c.cloudTimeout)
			require.NoError(t, err)
			assert.Equal(t, c.want, got)
		})
	}
	_, err := variantTimeout(cfg, "linux", true, false, "3 hours")
	assert.ErrorContains(t, err, invariantCloudTimeoutEnv)
}

// runVariantOnce runs a variant once. In fault mode it returns the request faults of the run,
// with planned injected if not nil.
func (r *invariantRunner) runVariantOnce(
	t *testing.T,
	suiteName, dir string,
	cfg internal.TestConfig,
	envset, testEnv []string,
	planned *testserver.RequestFault,
) *internal.FaultRun {
	t.Helper()

	timeout, err := variantTimeout(cfg, runtime.GOOS, r.isCloud, IsRunningOnCI, os.Getenv(invariantCloudTimeoutEnv))
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), timeout)
	defer cancel()

	uniqueName := r.newUniqueName()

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
	var proxy *testproxy.ProxyServer
	var token string
	var user iam.User
	if r.isCloud {
		outputDir := t.TempDir()
		sdkCfg, cloudUser, _, _ := internal.PrepareServerAndClient(t, cfg, LogRequests, outputDir, testEnv, nil)
		user = cloudUser
		if r.proxiedSuites[suiteName] {
			// An empty config resolves the real workspace from the environment, as for a cloud test
			// that records requests. The proxy authenticates upstream, so the CLI's token is unused.
			proxy = internal.StartWorkspaceProxy(t, LogRequests)
			sdkCfg = &sdkconfig.Config{Host: proxy.URL, Token: "dapi-testproxy", ConfigFile: sdkCfg.ConfigFile}
			// The workspace's own credentials in the environment would be a second auth method.
			// Settings such as DATABRICKS_RATE_LIMIT stay.
			for _, attr := range sdkconfig.ConfigAttributes {
				if attr.Auth != "" || attr.Name == "host" || attr.Name == "profile" || attr.Name == "workspace_id" {
					for _, name := range attr.EnvVars {
						delete(variantEnv, name)
					}
				}
			}
		}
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

	var faultRun *internal.FaultRun
	var suppressLines []*regexp.Regexp
	if internal.FaultMode() {
		suppressLines = compileSuppressLines(t, cfg)
		faultRun = &internal.FaultRun{Planned: planned}
		faultRun.AttachShared(t, server, token)
		// The ids the testserver's counters assign are generalized by RequestKey; these differ per
		// run too and would make each run's requests new ones.
		repls := testdiff.ReplacementsContext{}
		repls.Set(uniqueName, "[UNIQUE_NAME]")
		testdiff.PrepareReplacementsUUID(t, &repls)
		faultRun.Arm(repls.Replace)
	}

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
	// The in-process CLI keeps the WAL in memory, one store per variant so a WAL a command leaves
	// behind reaches the next one. A CLI binary, the one under test or v0.293.0, writes the file.
	if r.cliPath == "" && suiteName != "continue_293" {
		ctx = dstate.WithWALStore(ctx, dstate.NewMemoryWALStore())
	}

	inputConfig := variantEnv["INPUT_CONFIG"]
	require.NotEmpty(t, inputConfig, "INPUT_CONFIG must be set in %s", dir)

	vr := &variantRun{
		t:             t,
		runner:        r,
		ctx:           ctx,
		tmpDir:        tmpDir,
		uniqueName:    uniqueName,
		currentUser:   user.UserName,
		inputConfig:   inputConfig,
		readPlan:      variantEnv["READPLAN"] != "",
		server:        server,
		proxy:         proxy,
		host:          variantEnv["DATABRICKS_HOST"],
		token:         token,
		variantEnv:    variantEnv,
		faultRun:      faultRun,
		suppressLines: suppressLines,
		suiteName:     suiteName,
		envset:        envset,
		exclude:       cfg.EnvMatrixExclude,
		faultTokens:   map[string]bool{},
	}
	// The stub replaces the processes the in-process CLI starts; a CLI binary starts its own.
	if strings.Contains(inputConfig, "pydabs") && r.cliPath == "" {
		vr.installPydabsStub()
	}

	run := r.lookupSuite(suiteName)
	if run == nil {
		t.Fatalf("unknown invariant suite %q", suiteName)
	}
	assert.NoError(t, invariant.RunSuite(vr, run))
	return faultRun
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
	// proxy is the proxy in front of the workspace on cloud, for the suites in proxiedSuites.
	proxy      *testproxy.ProxyServer
	host       string
	token      string
	variantEnv map[string]string
	// faultRun is the run's request faults in fault mode, nil otherwise.
	faultRun *internal.FaultRun
	// inHook is set while a config hook runs (see runCLI).
	inHook bool
	// suppressLines are the SuppressLines patterns in fault mode (see checkOutput), nil otherwise.
	suppressLines []*regexp.Regexp
	suiteName     string
	// envset is the variant's EnvMatrix combination and exclude the suite's EnvMatrixExclude.
	envset  []string
	exclude map[string][]string
	// faultTokens are the tokens RequestFaults registered faults for, to remove them on cleanup.
	faultTokens map[string]bool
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

// WithT returns a copy of the variant that fails t, for a subtest, with an environment of its own.
func (vr *variantRun) WithT(t *testing.T) invariant.Variant {
	c := *vr
	c.t = t
	c.variantEnv = maps.Clone(vr.variantEnv)
	c.faultTokens = map[string]bool{}
	return &c
}

func (vr *variantRun) WithoutDeadline() invariant.Variant {
	c := vr.WithT(vr.t).(*variantRun)
	c.ctx = context.WithoutCancel(c.ctx)
	return c
}

func (vr *variantRun) ExcludedBy(pairs ...string) string {
	envSet := append(slices.Clone(vr.envset), pairs...)
	if vr.runner.isCloud {
		envSet = append(envSet, "CONFIG_Cloud=true")
	}
	rule := internal.ExclusionRule(envSet, vr.exclude)
	if rule != "" {
		vr.runner.subtestRules.matched(vr.suiteName, rule)
	}
	return rule
}

func (vr *variantRun) SetEnv(key, value string) {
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
	// In fault mode an extra plan could take the fault meant for the command.
	if vr.runner.coverage == nil || vr.inHook || vr.faultRun != nil {
		return vr.runCLIOnce(stdin, args...)
	}
	// Plan each deploy that doesn't apply a saved plan, whose plan was recorded when it was written.
	// Not over a WAL: the plan recovers it, so the deploy under test would not see the crash.
	if len(args) >= 2 && args[0] == "bundle" && args[1] == "deploy" && !slices.Contains(args, "--plan") && !vr.walExists() {
		_, _, _ = vr.runCLI(nil, "bundle", "plan", "-o", "json")
	}
	stdout, stderr, err := vr.runCLIOnce(stdin, args...)
	if err == nil && slices.Equal(args, []string{"bundle", "plan", "-o", "json"}) {
		source := vr.suiteName + ":" + strings.TrimSuffix(vr.inputConfig, ".yml.tmpl")
		assert.NoError(vr.t, vr.runner.coverage.AddPlan(source, stdout))
	}
	return stdout, stderr, err
}

// walExists reports whether the bundle's deployment state has a WAL, in the WAL store on the
// variant's context or in its state file for a CLI binary.
func (vr *variantRun) walExists() bool {
	// The CLI keys the in-memory WAL by a slash path (StateFilenameDirect).
	return dstate.WALExists(vr.ctx, filepath.ToSlash(filepath.Join(vr.tmpDir, ".databricks", "bundle", "default", "resources.json")))
}

func (vr *variantRun) runCLIOnce(stdin io.Reader, args ...string) (string, string, error) {
	ctx := vr.ctx
	if vr.inHook && vr.faultRun != nil {
		// In fault mode a config hook's commands run in-process, also with -clipath, with requests
		// the testserver never fails: they set up the workspace and are not the CLI under test.
		ctx = httptransport.WithTransport(ctx, noFaultTransport{next: vr.server.RoundTripper()})
	} else if vr.runner.cliPath != "" {
		return vr.execCLI(stdin, args...)
	}
	var stdout, stderr syncBuffer
	cli := cmd.New(ctx)
	if stdin != nil {
		cli.SetIn(stdin)
	} else {
		cli.SetIn(strings.NewReader(""))
	}
	cli.SetOut(&stdout)
	cli.SetErr(&stderr)
	err := cli.Execute(ctx, args)
	clearCobraFlagCompletions()
	return stdout.String(), stderr.String(), err
}

// execCLI runs the CLI binary with the variant's environment. The in-process CLI reads the
// same environment from vr.ctx, which SetEnv keeps in step with vr.variantEnv.
func (vr *variantRun) execCLI(stdin io.Reader, args ...string) (string, string, error) {
	var stdout, stderr bytes.Buffer
	cmd := vr.CLICommand(args...)
	cmd.Stdin = stdin
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return stdout.String(), stderr.String(), err
}

func (vr *variantRun) CLICommand(args ...string) *exec.Cmd {
	if vr.runner.cliPath == "" {
		return nil
	}
	cmd := exec.CommandContext(vr.ctx, vr.runner.cliPath, args...)
	cmd.Dir = vr.tmpDir
	cmd.Env = mapToEnvSlice(vr.variantEnv)
	return cmd
}

// checkOutput fails the test if a command panicked or reported an internal error. In fault mode
// it first drops the lines SuppressLines drops from TestAccept's outputs: a retry warning quotes
// the injected error, such as "Injected fault: internal error.".
func (vr *variantRun) checkOutput(output string, err error) {
	vr.t.Helper()
	output, _ = replaceAndSuppress(testdiff.ReplacementsContext{}, output, vr.suppressLines)
	invariant.AssertNoPanicOrInternalError(vr.t, output, err)
}

func (vr *variantRun) MustCLI(args ...string) string {
	vr.t.Helper()
	stdout, stderr, err := vr.runCLI(nil, args...)
	vr.checkOutput(stdout+stderr, err)
	require.NoErrorf(vr.t, err, "databricks %s failed:\nstdout:\n%s\nstderr:\n%s", strings.Join(args, " "), stdout, stderr)
	return stdout
}

func (vr *variantRun) MustCLIWithStdin(stdin string, args ...string) string {
	vr.t.Helper()
	stdout, stderr, err := vr.runCLI(strings.NewReader(stdin), args...)
	vr.checkOutput(stdout+stderr, err)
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
	vr.SetEnv("DATABRICKS_BUNDLE_ROOT", vr.tmpDir)
}

// Cleanup destroys the bundle if the suite deployed it. The config's cleanup hook runs either
// way: it undoes the init hook, which RenderConfig ran for every suite.
func (vr *variantRun) Cleanup(deployed bool) {
	if deployed {
		stdout, stderr, err := vr.runCLI(nil, "bundle", "destroy", "--auto-approve")
		vr.checkOutput(stdout+stderr, err)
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
	if hook := invariant.LookupConfigHooks(vr.inputConfig).Init; hook != nil {
		vr.runHook(hook)
	}
}

func (vr *variantRun) runHook(hook func(v invariant.Variant)) {
	vr.inHook = true
	defer func() { vr.inHook = false }()
	hook(vr)
}

// noFaultTransport marks every request with testserver.NoFaultHeader.
type noFaultTransport struct {
	next http.RoundTripper
}

func (t noFaultTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.Header.Set(testserver.NoFaultHeader, "1")
	return t.next.RoundTrip(req)
}

// runConfigCleanupHook undoes runConfigInitHook. Cleanup hooks ignore errors, as the bash hooks
// did with "|| true": what the init hook created may not exist if it failed partway.
func (vr *variantRun) runConfigCleanupHook() {
	if hook := invariant.LookupConfigHooks(vr.inputConfig).Cleanup; hook != nil {
		vr.runHook(hook)
	}
}

func (vr *variantRun) RunCLI(args ...string) (string, string, error) {
	return vr.runCLI(nil, args...)
}

func (vr *variantRun) SharedVenv() (string, error) { return vr.runner.getSharedVenv() }

func (vr *variantRun) CreateVenv(dir string) error {
	return vr.runner.createVenv(dir, vr.variantEnv)
}

func (vr *variantRun) RunSQLStatements(statements []string, waitTimeout string) {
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

// RequestFaults returns the request faults of the variant's workspace, or of its proxy on cloud.
func (vr *variantRun) RequestFaults() *testserver.RequestFaults {
	if vr.proxy != nil {
		return vr.proxy.RequestFaults()
	}
	if vr.server == nil {
		return nil
	}
	token := vr.token
	server := vr.server
	faults := server.RequestFaults(token)
	if !vr.faultTokens[token] {
		vr.faultTokens[token] = true
		// The server outlives the variant and the faults keep every request key.
		vr.t.Cleanup(func() { server.RemoveRequestFaults(token) })
	}
	return faults
}

func (vr *variantRun) Cloud() bool { return vr.runner.isCloud }

func (vr *variantRun) FakeWorkspace() *testserver.FakeWorkspace {
	if vr.runner.isCloud || vr.server == nil {
		return nil
	}
	return vr.server.Workspace(vr.token)
}

func (vr *variantRun) WorkspaceSnapshot() []byte {
	vr.t.Helper()
	if vr.runner.isCloud {
		return nil
	}
	snapshot, err := vr.server.WorkspaceSnapshot(vr.token)
	require.NoError(vr.t, err)
	return snapshot
}

func (vr *variantRun) UseNewWorkspace() {
	vr.t.Helper()
	if vr.runner.isCloud {
		// The workspace is shared, so new names keep the bundle's resources apart.
		vr.uniqueName = vr.runner.newUniqueName()
		vr.SetEnv("UNIQUE_NAME", vr.uniqueName)
		return
	}
	vr.token = testserver.UserNameTokenPrefix + strings.ReplaceAll(uuid.New().String(), "-", "")
	vr.SetEnv("DATABRICKS_TOKEN", vr.token)
}

func (vr *variantRun) InProcess() bool {
	return vr.runner.cliPath == ""
}

func (vr *variantRun) RecordNewWorkspace() *testserver.FakeWorkspace {
	vr.t.Helper()
	server := vr.newPrivateServer()
	token := testserver.UserNameTokenPrefix + strings.ReplaceAll(uuid.New().String(), "-", "")
	// Replaying nothing creates the workspace, recorded, on the empty server.
	ws, err := server.Replay(vr.ctx, testserver.Recording{Token: token, Seed: time.Now().UnixNano()}, 0)
	require.NoError(vr.t, err)
	vr.useServer(server, token)
	return ws
}

func (vr *variantRun) UseReplayedWorkspace(rec testserver.Recording, k int) {
	vr.t.Helper()
	server := vr.newPrivateServer()
	_, err := server.Replay(vr.ctx, rec, k)
	require.NoError(vr.t, err)
	vr.useServer(server, rec.Token)
}

func (vr *variantRun) Checkout(name string) invariant.Variant {
	vr.t.Helper()
	require.Empty(vr.t, vr.runner.cliPath, "a checkout is only supported for the in-process CLI")
	dir := filepath.Join(filepath.Dir(vr.tmpDir), name)
	require.NoError(vr.t, os.MkdirAll(dir, 0o755))
	err := filepath.WalkDir(vr.tmpDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(vr.tmpDir, path)
		if err != nil || rel == "." {
			return err
		}
		if d.IsDir() && rel == ".databricks" {
			return filepath.SkipDir
		}
		dst := filepath.Join(dir, rel)
		if d.IsDir() {
			return os.MkdirAll(dst, 0o755)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(dst, data, info.Mode().Perm())
	})
	require.NoError(vr.t, err)
	c := vr.WithT(vr.t).(*variantRun)
	c.tmpDir = dir
	c.SetEnv("TEST_TMP_DIR", dir)
	c.SetEnv("DATABRICKS_BUNDLE_ROOT", dir)
	return c
}

func (vr *variantRun) WithTransport(wrap func(http.RoundTripper) http.RoundTripper) invariant.Variant {
	require.Empty(vr.t, vr.runner.cliPath, "a transport wrapper is only supported for the in-process CLI")
	c := vr.WithT(vr.t).(*variantRun)
	c.ctx = httptransport.WithTransport(c.ctx, wrap(httptransport.FromContext(c.ctx)))
	return c
}

func (vr *variantRun) SetWALStore(store dstate.WALStore) {
	require.Empty(vr.t, vr.runner.cliPath, "the WAL store is only used by the in-process CLI")
	vr.ctx = dstate.WithWALStore(vr.ctx, store)
}

// newPrivateServer returns an in-memory fake server set up like the shared one, so a replay on it
// answers as the recording server did.
func (vr *variantRun) newPrivateServer() *testserver.Server {
	vr.t.Helper()
	require.NotNil(vr.t, vr.server, "a private server needs the fake server")
	require.Empty(vr.t, vr.runner.cliPath, "a private in-memory server is only reachable by the in-process CLI")
	return internal.NewDefaultInMemoryServer(vr.t, vr.runner.rootCfg.Server, LogRequests)
}

func (vr *variantRun) useServer(server *testserver.Server, token string) {
	vr.server = server
	vr.ctx = httptransport.WithTransport(vr.ctx, server.RoundTripper())
	vr.token = token
	vr.SetEnv("DATABRICKS_TOKEN", token)
}

// TestRunCLIPlansBeforeDeploy checks that runCLI plans before a deploy that applies no saved plan,
// but not over a WAL, which that plan would recover before the deploy under test.
func TestRunCLIPlansBeforeDeploy(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake CLI is a shell script")
	}
	for _, tc := range []struct {
		name      string
		wal       bool
		wantCalls string
	}{
		{name: "no WAL", wantCalls: "bundle plan -o json\nbundle deploy --auto-approve\n"},
		{name: "WAL", wal: true, wantCalls: "bundle deploy --auto-approve\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tmpDir := t.TempDir()
			// A CLI binary that records its arguments in tmpDir and prints an empty plan.
			cli := filepath.Join(t.TempDir(), "databricks")
			script := "#!/bin/sh\necho \"$*\" >> calls.txt\necho '{\"plan\":{}}'\n"
			require.NoError(t, os.WriteFile(cli, []byte(script), 0o755))

			store := dstate.NewMemoryWALStore()
			if tc.wal {
				require.NoError(t, store.WriteFile(filepath.ToSlash(filepath.Join(tmpDir, ".databricks", "bundle", "default", "resources.json.wal")), []byte("x")))
			}
			vr := &variantRun{
				t:           t,
				runner:      &invariantRunner{cliPath: cli, coverage: invariant.NewCoverage()},
				ctx:         dstate.WithWALStore(t.Context(), store),
				tmpDir:      tmpDir,
				inputConfig: "test.yml.tmpl",
				suiteName:   "test",
			}
			_, _, err := vr.runCLI(nil, "bundle", "deploy", "--auto-approve")
			require.NoError(t, err)
			calls, err := os.ReadFile(filepath.Join(tmpDir, "calls.txt"))
			require.NoError(t, err)
			assert.Equal(t, tc.wantCalls, string(calls))
		})
	}
}
