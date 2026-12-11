package acceptance_test

import (
	"archive/zip"
	"bufio"
	"context"
	"encoding/base32"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"math/rand/v2"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
	"uuid"

	"github.com/databricks/cli/acceptance/internal"
	"github.com/databricks/cli/acceptance/internal/selection"
	"github.com/databricks/cli/internal/build"
	"github.com/databricks/cli/internal/testutil"
	"github.com/databricks/cli/libs/auth"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/cli/libs/testdiff"
	"github.com/databricks/cli/libs/testserver"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"
	"golang.org/x/sync/errgroup"
)

var (
	KeepTmp          bool
	Replay           bool
	NoRepl           bool
	VerboseTest      bool = os.Getenv("VERBOSE_TEST") != ""
	Tail             bool
	Forcerun         bool
	LogRequests      bool
	LogConfig        bool
	UseVersion       string
	CLIPath          string
	WorkspaceTmpDir  bool
	WorkspaceTmpRoot string
	OnlyOutTestToml  bool
	Subset           bool
	DebugSandbox     bool
)

// In order to debug CLI running under acceptance test, search for TestInprocessMode and update
// the test name there, e.g. "bundle/variables/empty".
// Then install your breakpoints and click "debug test" near TestInprocessMode in VSCODE.
//
// If enabled, instead of compiling and running CLI externally, we'll start in-process server that accepts and runs
// CLI commands. The $CLI in test scripts is a helper that just forwards command-line arguments to this server (see bin/callserver.py).
// Also disables parallelism in tests.
var InprocessMode bool

// lines with this prefix are not recorded in output.txt but logged instead
const TestLogPrefix = "TESTLOG: "

// In benchmark mode we disable parallel run of all tests that contain work "benchmark" in their path
var benchmarkMode = os.Getenv("BENCHMARK_PARAMS") != ""

func init() {
	flag.BoolVar(&InprocessMode, "inprocess", false, "Run CLI in the same process as test (for debugging)")
	flag.BoolVar(&KeepTmp, "keeptmp", false, "Do not delete TMP directory after run")
	flag.BoolVar(&Replay, "replay", false, "Write an animated replay of each ptytest run under acceptance/build/ptytest")
	flag.BoolVar(&NoRepl, "norepl", false, "Do not apply any replacements (for debugging)")
	flag.BoolVar(&Tail, "tail", false, "Log output of script in real time. Use with -v to see the logs: -tail -v")
	flag.BoolVar(&Forcerun, "forcerun", false, "Force running the specified tests, ignore all reasons to skip")
	flag.BoolVar(&LogRequests, "logrequests", false, "Log request and responses from testserver")
	flag.BoolVar(&LogConfig, "logconfig", false, "Log merged for each test case")
	flag.StringVar(&UseVersion, "useversion", "", "Download previously released version of CLI and use it to run the tests")
	flag.StringVar(&CLIPath, "clipath", "", "Use the CLI binary at this path instead of building from source (e.g. a CLI built from main for regression comparison)")

	// DABs in the workspace runs on the workspace file system. This flags does the same for acceptance tests
	// to simulate an identical environment.
	flag.BoolVar(&WorkspaceTmpDir, "workspace-tmp-dir", false, "Run tests on the workspace file system (For DBR testing).")
	flag.StringVar(&WorkspaceTmpRoot, "workspace-tmp-root", "", "Workspace file system directory for -workspace-tmp-dir test directories; the caller deletes it.")
	flag.BoolVar(&OnlyOutTestToml, "only-out-test-toml", false, "Only regenerate out.test.toml files without running tests")
	flag.BoolVar(&Subset, "subset", false, "Select a subset of EnvMatrix variants that cover all output files. Auto-enabled on -update (unless -run specifies a variant with '=').")
	// The fault flags default to environment variables, so CI can set them for `task test`.
	flag.StringVar(&internal.FaultCountFlag, "faultcount", os.Getenv("TESTS_FAULT_COUNT"), "After each test passes, rerun it this many times (or \"all\") with one request failed each time (see acceptance/internal/request_fault.go). Default: $TESTS_FAULT_COUNT")
	flag.StringVar(&internal.FaultCountChangedFlag, "faultcountchanged", os.Getenv("TESTS_FAULT_COUNT_CHANGED"), "Like -faultcount, for the tests this branch changes. Default: $TESTS_FAULT_COUNT_CHANGED")
	flag.StringVar(&internal.FaultSeedFlag, "faultseed", os.Getenv("TESTS_FAULT_SEED"), "Seed that picks the failed requests (default: $TESTS_FAULT_SEED, else the current git commit)")
	flag.StringVar(&internal.FaultFlag, "fault", "", "Rerun each test once with this request failed, as \"METHOD /path #occurrence kind\" (each fault run prints it)")
	flag.BoolVar(&DebugSandbox, "debugsandbox", false, "Use a per-test blocking proxy instead of a shared one; shows exactly which test caused unexpected internet access (slower)")
}

const (
	EntryPointScript = selection.EntryPointScript
	CleanupScript    = "script.cleanup"
	PrepareScript    = "script.prepare"
	MaxFileSize      = 1_000_000
	// Filename for materialized config (used as golden file)
	MaterializedConfigFile = "out.test.toml"

	// ENVFILTER allows filtering subtests matching certain env var.
	// e.g. ENVFILTER=SERVERLESS=yes will run all tests that run SERVERLESS to "yes"
	// The tests the don't set SERVERLESS variable or set to empty string will also be run.
	EnvFilterVar = "ENVFILTER"

	// Env var with the path to the file holding all replacements applied to the output.
	// It is kept outside of the test directory, otherwise "bundle deploy" uploads it.
	//
	// Every line is one replacement encoded as a JSON object: "Old" is a regular expression
	// (written by the harness), "Literal" is a value to replace verbatim (appended by
	// add_repl.py). The harness writes its own replacements first, then the scripts add theirs:
	//
	//   $ job_id=100200300
	//   $ add_repl "$job_id" MY_JOB   # replaces 100200300 with [MY_JOB] in the output
	//
	// The file is read back here (see loadScriptReplacements) and by the python helpers
	// (see bin/repls.py).
	ReplsEnvVar = "ACC_REPLS"
)

var IsRunningOnCI = os.Getenv("GITHUB_WORKFLOW") != ""

// MaxLogLines caps how many lines of each LOG.* file the harness echoes into the test
// log. Some invariant tests write very large LOG.planjson files that otherwise drown out
// the rest of the logs and overflow log viewers. Override with DATABRICKS_CLI_TEST_MAX_LOG;
// a value <= 0 disables the limit.
var MaxLogLines = func() int {
	if v := os.Getenv("DATABRICKS_CLI_TEST_MAX_LOG"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			panic("invalid DATABRICKS_CLI_TEST_MAX_LOG=" + v + ": " + err.Error())
		}
		return n
	}
	if IsRunningOnCI {
		return 100
	}
	return 1000
}()

var exeSuffix = func() string {
	if runtime.GOOS == "windows" {
		return ".exe"
	}
	return ""
}()

var Scripts = map[string]bool{
	EntryPointScript: true,
	CleanupScript:    true,
	PrepareScript:    true,
}

func TestAccept(t *testing.T) {
	if RegrMain || RegrRelease {
		runRegression(t)
		return
	}
	testAccept(t, InprocessMode, nil, false)
}

func TestInprocessMode(t *testing.T) {
	if InprocessMode && !Forcerun {
		t.Skip("Already tested by TestAccept")
	}
	if os.Getenv("CLOUD_ENV") != "" {
		t.Skip("No need to run this as a cloud test.")
	}
	if os.Getenv(selection.EnvVar) != "" {
		// The two selftests below only run if this branch changed them, so the
		// assertions on the returned count do not hold under test selection.
		t.Skip("Disabled via " + selection.EnvVar)
	}

	// Keep this to a single cheap test: it only needs to catch in-process mode
	// rotting, and every testAccept call redoes the whole setup. This used to run
	// selftest/server too, which meant a second setup after StartDefaultServer had
	// pointed HOME at an empty temp dir, so building yamlfmt there re-downloaded the
	// entire module cache: 44s on Linux CI, 140s on Windows. Tool builds are skipped
	// for the same reason - selftest/basic uses neither the wheel nor yamlfmt.
	require.Equal(t, 1, testAccept(t, true, []string{"selftest/basic"}, true))
}

// Configure replacements for environment variables we read from test environments.
func setReplsForTestEnvVars(t *testing.T, repls *testdiff.ReplacementsContext) {
	envVars := []string{
		"TEST_DEFAULT_WAREHOUSE_ID",
		"TEST_DEFAULT_CLUSTER_ID",
		"TEST_INSTANCE_POOL_ID",
		"TEST_SANDBOX_ID",
	}
	for _, envVar := range envVars {
		if value := os.Getenv(envVar); value != "" {
			repls.Set(value, "["+envVar+"]")
		}
	}
}

// hasRunFilter returns true if the -run flag contains '=', indicating a specific
// EnvMatrix variant was requested (e.g. DMS=true).
func hasRunFilter() bool {
	f := flag.Lookup("test.run")
	return f != nil && strings.Contains(f.Value.String(), "=")
}

// requirePrerequisites verifies external tool prerequisites before doing any
// work, so a stale toolchain fails fast with an actionable message instead of
// producing confusing diffs deep into the run.
//
// It reports whether all checks passed; a failure surfaces as
// TestAccept/prerequisites rather than a bare TestAccept.
//
// On DBR the serverless image only provides what the test archive ships, so
// every tool required here must also be bundled in internal/testarchive. When
// adding a new RequireX prerequisite, add a matching downloader there too, or
// DBR runs will fail this check before any test runs.
func requirePrerequisites(t *testing.T) bool {
	return t.Run("prerequisites", func(t *testing.T) {
		// A stray .git above the temp dir makes the CLI believe all temporary
		// directories are git repositories; catch it here rather than chasing diffs.
		internal.RequireTempDirNotInGitRepo(t)
		// Scripts use jq 1.7 features (the pick/1 builtin and the `.foo.[]` iteration syntax).
		internal.RequireJQ(t, "1.7")
		// uv builds the databricks-bundles wheel and provides the test interpreter
		// via `uv python find`, which landed in the 0.3 line.
		internal.RequireUV(t, "0.4")
		// ruff 0.9.1 is pinned across the repo (python/pyproject.toml, Taskfile.yml);
		// the check-formatting test's golden output assumes its formatter behavior.
		internal.RequireRuff(t, "0.9.1")
		// Acceptance scripts import the stdlib tomllib module, added in Python 3.11.
		internal.RequirePython(t, "3.11")
	})
}

// selectedTests, when non-empty, limits the run to those test directories.
// skipToolBuilds skips building the tools that the selected tests do not use
// (the databricks-bundles wheel, yamlfmt, ptytest) and the agent CLI stand-ins. Tests
// under acceptance/cmd/aitools then stop at script.prepare, so it must stay
// false for a full run.
func testAccept(t *testing.T, inprocessMode bool, selectedTests []string, skipToolBuilds bool) int {
	if testdiff.OverwriteMode && !hasRunFilter() {
		Subset = true
	}

	require.NoError(t, internal.ParseFaultFlags())
	if internal.FaultMode() {
		// Outputs under injected faults must not become goldens, and a real workspace cannot be
		// made to fail a chosen request.
		require.False(t, testdiff.OverwriteMode, "fault mode cannot be combined with -update")
		require.Empty(t, os.Getenv("CLOUD_ENV"), "fault mode only works against the local testserver")
		t.Logf("Fault mode: %s", internal.FaultModeSummary())
	}

	repls := testdiff.ReplacementsContext{}
	cwd, err := os.Getwd()
	require.NoError(t, err)

	// Consistent behavior of locale-dependent tools, such as 'sort'
	t.Setenv("LC_ALL", "C")

	// Unset AI-agent detection env vars so the SDK's user-agent does not
	// pick up the host's agent. Setting these to "" via test.toml is not
	// enough: the SDK (since v0.132.0) treats empty values as a truthy
	// signal because os.LookupEnv reports them as present.
	// Keep this list in sync with listKnownAgents() in
	// github.com/databricks/databricks-sdk-go/useragent/agent.go and
	// listKnownMetaHarnesses() in useragent/meta_harness.go,
	// plus the AGENT and AI_AGENT generic fallbacks and the CLI's own
	// AIDEVKIT_HOME detection override.
	for _, v := range []string{
		"AGENT",
		"AI_AGENT",
		"AIDEVKIT_HOME",
		"AMP_CURRENT_THREAD_ID",
		"ANTIGRAVITY_AGENT",
		"AUGMENT_AGENT",
		"CLAUDECODE",
		"CLINE_ACTIVE",
		"CODEX_CI",
		"COPILOT_CLI",
		"CURSOR_AGENT",
		"GEMINI_CLI",
		"GOOSE_TERMINAL",
		"KIRO",
		"OMNIGENT",
		"OPENCLAW_SHELL",
		"OPENCODE",
		"PI_CODING_AGENT",
		"VSCODE_AGENT",
		"WINDSURF_AGENT",
	} {
		os.Unsetenv(v) //nolint:usetesting // t.Setenv cannot unset
	}

	// Claude Code sets this in the commands it runs; it enables the native
	// <claude-code-hint> line, so a host Claude Code session must not leak it.
	os.Unsetenv("CLAUDE_CODE_CHILD_SESSION") //nolint:usetesting // t.Setenv cannot unset

	// A host opt-out of the automatic installation of Databricks AI tools also
	// silences the install hint for coding agents, which many tests print.
	os.Unsetenv("DATABRICKS_AITOOLS_AUTO_INSTALL") //nolint:usetesting // t.Setenv cannot unset

	// environments setup-local follows uv's UV_PROJECT_ENVIRONMENT, so a value
	// from the host shell would move the venv the localenv tests expect.
	os.Unsetenv("UV_PROJECT_ENVIRONMENT") //nolint:usetesting // t.Setenv cannot unset

	// Agent skills set DATABRICKS_SKILLS_INVOKED (experimental skill tracking),
	// so a host value would add skill/ pairs to recorded user agents.
	os.Unsetenv("DATABRICKS_SKILLS_INVOKED") //nolint:usetesting // t.Setenv cannot unset

	// A host DATABRICKS_CLI_DISABLE_AGENT_FEATURES would hide the expected hints.
	os.Unsetenv("DATABRICKS_CLI_DISABLE_AGENT_FEATURES") //nolint:usetesting // t.Setenv cannot unset

	// DATABRICKS_NOT_AN_AGENT hides the calling agent from the CLI. A host value would drop the nudges
	// that the goldens expect, so the acceptance run starts without it.
	os.Unsetenv("DATABRICKS_NOT_AN_AGENT") //nolint:usetesting // t.Setenv cannot unset

	// DBR notebooks force color output, which the goldens assume is off.
	for _, v := range []string{"CLICOLOR", "CLICOLOR_FORCE", "FORCE_COLOR"} {
		os.Unsetenv(v) //nolint:usetesting // t.Setenv cannot unset
	}

	if WorkspaceTmpDir != (WorkspaceTmpRoot != "") {
		t.Fatal("-workspace-tmp-dir and -workspace-tmp-root must be set together")
	}

	if !requirePrerequisites(t) {
		// Don't run the suite against a stale toolchain; the failed subtest
		// has already marked the parent test as failed.
		return 0
	}
	// Run after the version check passed; must use the top-level t so the PATH
	// change survives for the rest of the run.
	internal.ConfigurePython(t, "3.11")

	buildDir := getBuildDir(t, cwd, runtime.GOOS, runtime.GOARCH)

	// Download old CLI versions and build the agent CLI stand-ins in parallel, overlapping with the builds below.
	var cli293Path, cli18Path, cli1161Path string
	var setup errgroup.Group
	if !inprocessMode {
		setup.Go(func() (err error) {
			cli293Path, err = downloadCLI(buildDir, "0.293.0")
			return err
		})
		setup.Go(func() (err error) {
			cli18Path, err = downloadCLI(buildDir, "1.8.0")
			return err
		})
		// CLI version that predates the hashed_fields feature. Used by acceptance/bundle/hashing
		setup.Go(func() (err error) {
			cli1161Path, err = downloadCLI(buildDir, "1.16.1")
			return err
		})
	}
	// The stand-ins for the agent CLIs go first on PATH in every test under acceptance/cmd/aitools (see script.prepare there).
	var fakeAgentDir string
	if !skipToolBuilds {
		setup.Go(func() (err error) {
			fakeAgentDir, err = buildFakeAgentCLIs(buildDir)
			return err
		})
		// ptytest drives the programs of the terminal tests (see acceptance/README.md).
		setup.Go(func() error {
			return buildPtytest(buildDir)
		})
	}

	vendoredPyPackages, err := filepath.Abs("../libs/vendored_py_packages")
	require.NoError(t, err)
	t.Setenv("VENDORED_PY_PACKAGES", vendoredPyPackages)
	repls.SetPath(vendoredPyPackages, "[VENDORED_PY_PACKAGES]")

	// Make all uv invocations use vendored packages instead of PyPI
	t.Setenv("UV_FIND_LINKS", vendoredPyPackages)
	t.Setenv("UV_OFFLINE", "true")

	wheelPath := ""
	if !skipToolBuilds {
		wheelPath = buildDatabricksBundlesWheel(t, buildDir)
	}
	if wheelPath != "" {
		t.Setenv("DATABRICKS_BUNDLES_WHEEL", wheelPath)
		repls.SetPath(wheelPath, "[DATABRICKS_BUNDLES_WHEEL]")
	}

	coverDir := os.Getenv("CLI_GOCOVERDIR")

	if coverDir != "" {
		require.NoError(t, os.MkdirAll(coverDir, os.ModePerm))
		coverDir, err = filepath.Abs(coverDir)
		require.NoError(t, err)
		t.Logf("Writing coverage to %s", coverDir)
	}

	// Build the CLI with the FIPS toolchain so a plain `go test` produces the
	// same FIPS binary as `task` (which sets GOFIPS140 in its env) and the
	// release pipeline; without it acceptance/fips fails outside `task`. The
	// build below inherits os.Environ(), so setting it here is enough.
	t.Setenv("GOFIPS140", readGOFIPS140(t, cwd))

	execPath := ""
	cliVersion := ""

	if inprocessMode {
		cmdServer := internal.StartCmdServer(t)
		t.Setenv("CMD_SERVER_URL", cmdServer.URL)
		execPath = filepath.Join(cwd, "bin", "callserver.py")
		// In-process mode runs the CLI code directly; the test binary's own build
		// info is the correct version.
		cliVersion = build.GetInfo().Version
	} else {
		if CLIPath != "" {
			// Use a prebuilt binary (e.g. a CLI built from main) instead of building
			// from the current source, so the test infra and tests stay on this branch.
			execPath = CLIPath
		} else if UseVersion != "" {
			version := UseVersion
			if version == "latest" {
				version = resolveLatestVersion(t, buildDir)
			}
			// Wait for the old CLI downloads so the same version isn't downloaded concurrently.
			require.NoError(t, setup.Wait())
			execPath = DownloadCLI(t, buildDir, version)
			// For a downloaded release the version string is already known.
			cliVersion = version
		} else {
			execPath = BuildCLI(t, buildDir, coverDir, runtime.GOOS, runtime.GOARCH)
		}
		if cliVersion == "" {
			// Run the binary to get its version: the test binary itself is compiled
			// by "go test" in a tmpdir where VCS stamps are unavailable, so
			// build.GetInfo().Version returns bare "0.0.0-dev" rather than
			// "0.0.0-dev+<commit>". The built CLI binary includes VCS stamps.
			cliVersion = getBinaryVersion(t, execPath)
		}
	}

	// Skip building yamlfmt when running on workspace filesystem (DBR).
	// This fails today on DBR. Can be looked into and fixed as a follow-up
	// as and when needed.
	if !WorkspaceTmpDir && !skipToolBuilds {
		BuildYamlfmt(t)
	}

	t.Setenv("CLI", execPath)
	repls.SetPath(execPath, "[CLI]")

	// Built here rather than run with "go run" from a test: tests run with a sandboxed
	// HOME, which has no module cache, so building inside one fails to resolve imports.
	selectionPath := buildSelectionCmd(t, buildDir)
	t.Setenv("SELECTION", selectionPath)
	repls.SetPath(selectionPath, "[SELECTION]")

	require.NoError(t, setup.Wait())
	if !skipToolBuilds {
		t.Setenv("FAKE_AGENT_DIR", fakeAgentDir)
	}

	if !inprocessMode {
		t.Setenv("CLI_293", cli293Path)
		repls.SetPath(cli293Path, "[CLI_293]")

		t.Setenv("CLI_1_8", cli18Path)
		repls.SetPath(cli18Path, "[CLI_1_8]")

		t.Setenv("CLI_1_16_1", cli1161Path)
		repls.SetPath(cli1161Path, "[CLI_1_16_1]")
	}

	paths := []string{
		// Make helper scripts available
		filepath.Join(cwd, "bin"),

		// Make ptytest available. The directory is absent when the tools were not built, which PATH ignores.
		filepath.Join(buildDir, "ptytest"),

		// Make <ROOT>/tools/ available (e.g. yamlfmt)
		filepath.Join(cwd, "..", "tools"),

		os.Getenv("PATH"),
	}
	t.Setenv("PATH", strings.Join(paths, string(os.PathListSeparator)))

	// Make use of uv cache; since we set HomeEnvVar to temporary directory, it is not picked up automatically
	uvCache := getUVDefaultCacheDir(t)
	t.Setenv("UV_CACHE_DIR", uvCache)

	// UV_CACHE_DIR only applies to packages but not Python installations.
	// UV_PYTHON_INSTALL_DIR points to the actual managed Python directory so
	// uv finds pre-installed versions without falling back to system PATH search.
	uvInstall := getUVPythonInstallDir(t)
	t.Setenv("UV_PYTHON_INSTALL_DIR", uvInstall)

	cloudEnv := os.Getenv("CLOUD_ENV")

	liteboxConfigured := false
	if cloudEnv == "" {
		internal.StartDefaultServer(t, LogRequests)
		liteboxConfigured = internal.DMSLiteboxConfigured(t)
		if os.Getenv("TEST_DEFAULT_WAREHOUSE_ID") == "" {
			t.Setenv("TEST_DEFAULT_WAREHOUSE_ID", testserver.TestDefaultWarehouseId)
		}
		if os.Getenv("TEST_DEFAULT_CLUSTER_ID") == "" {
			t.Setenv("TEST_DEFAULT_CLUSTER_ID", testserver.TestDefaultClusterId)
		}
		if os.Getenv("TEST_INSTANCE_POOL_ID") == "" {
			t.Setenv("TEST_INSTANCE_POOL_ID", testserver.TestDefaultInstancePoolId)
		}
		if os.Getenv("TEST_SANDBOX_ID") == "" {
			t.Setenv("TEST_SANDBOX_ID", testserver.TestDefaultSandboxId)
		}
	}

	const sharedProxyHint = "; re-run with -debugsandbox to see which test caused this"
	sandboxProxyURL := ""
	if cloudEnv == "" && !DebugSandbox {
		sandboxProxyURL = internal.StartRejectingProxy(t, sharedProxyHint)
	}

	setReplsForTestEnvVars(t, &repls)

	if cloudEnv != "" && UseVersion == "" {
		// Create linux release artifacts, to be used by the cloud-only ssh tunnel tests
		releasesDir := CreateReleaseArtifacts(t, cwd, coverDir, "linux")
		t.Setenv("CLI_RELEASES_DIR", releasesDir)
	}

	// do it last so that full paths match first:
	repls.SetPath(buildDir, "[BUILD_DIR]")

	repls.Set(cliVersion, "[CLI_VERSION]")
	// Also replace the base version without build metadata (e.g. "0.0.0-dev" when
	// cliVersion is "0.0.0-dev+abc123"), so fixture data that stores a bare version
	// string is also normalized.
	if base, _, found := strings.Cut(cliVersion, "+"); found {
		repls.Set(base, "[CLI_VERSION]")
	}
	// A dev build may embed a +<git-sha> that the base-version replacement above leaves
	// behind (e.g. "[CLI_VERSION]+abc123def456"), which would otherwise bake into a
	// regenerated golden. Strip any such trailing suffix so goldens stay sha-independent.
	repls.Repls = append(repls.Repls, testdiff.Replacement{Old: regexp.MustCompile(`\[CLI_VERSION\]\+[0-9a-f]{7,40}`), New: "[CLI_VERSION]"})
	testdiff.PrepareReplacementSdkVersion(t, &repls)
	testdiff.PrepareReplacementTfProviderVersion(t, &repls)
	testdiff.PrepareReplacementsGoVersion(t, &repls)

	t.Setenv("TESTROOT", cwd)
	repls.SetPath(cwd, "[TESTROOT]")

	repls.Repls = append(repls.Repls, testdiff.Replacement{Old: regexp.MustCompile("dbapi[0-9a-f]+"), New: "[DATABRICKS_TOKEN]"})

	// On DBR the SDK appends runtime/<version> to the user agent.
	if v := os.Getenv("DATABRICKS_RUNTIME_VERSION"); v != "" {
		repls.Repls = append(repls.Repls, testdiff.Replacement{Old: regexp.MustCompile(" runtime/" + regexp.QuoteMeta(v)), New: ""})
	}

	t.Setenv("DEFAULT_SPARK_VERSION", "13.3.x-snapshot-scala2.12")

	nodeTypeID := getNodeTypeID(cloudEnv)
	t.Setenv("NODE_TYPE_ID", nodeTypeID)
	repls.Set(nodeTypeID, "[NODE_TYPE_ID]")

	// On cloud, tag every $UNIQUE_NAME with a per-run prefix (see newBundleNamePrefix)
	// so this run's bundles can be attributed and swept by the post-run cleanup step
	// (TestCleanupLeakedBundles) after every matrix leg finishes. Off cloud names need
	// no attribution: each local test gets a throwaway in-memory fake workspace.
	if cloudEnv != "" {
		bundleNamePrefix = newBundleNamePrefix()
	}

	testDirs := getTests(t)
	require.NotEmpty(t, testDirs)

	testDirsSet := make(map[string]bool, len(testDirs))
	for _, d := range testDirs {
		testDirsSet[d] = true
	}

	subset := newSubsetSelector(t, testdiff.OverwriteMode, Forcerun)

	changedLimit, err := selection.ParseLimit(os.Getenv(selection.EnvVar))
	require.NoError(t, err)
	selectChanged := changedLimit > 0
	if !selectChanged && (subset.enabled || internal.SelectsChangedTests()) {
		changedLimit = subsetChangedLimit
	}

	// changedTests maps test dir to extra env filters for changed tests; nil filters
	// means all variants of that dir changed. Both selection.EnvVar and the subset
	// selector keep these tests, so detect them at most once here.
	var changedTests map[string][]string
	var namedTests selection.Named
	if changedLimit > 0 {
		// A failed selection (e.g. no origin/main in a shallow checkout) must fail the
		// run: treating it as "nothing changed" would silently skip new tests.
		result, err := selection.FromGit(".", testDirsSet, changedLimit)
		require.NoError(t, err)
		t.Log(result.Summary())
		changedTests = result.Tests()

		// The tests the last commit message names run on top of the changed ones, without
		// counting toward the limit. Fault mode alone selects no tests (it only gives the changed
		// ones more fault runs), so it doesn't read the commit message.
		if selectChanged || subset.enabled {
			namedCloud := ""
			if cloudEnv != "" {
				namedCloud = getCloudEnvBase(cloudEnv)
			}
			commit, err := selection.FromCommitMessage(".", testDirsSet, namedCloud)
			require.NoError(t, err)
			namedTests = commit.Named
			if len(namedTests) > 0 {
				t.Log(commit.Summary())
			}
			for _, warning := range commit.Warnings() {
				t.Log("WARNING: " + warning)
			}
		}
	}
	subset.changed = changedTests
	subset.named = namedTests

	// Drop the tests that were not selected instead of skipping them per dir: a skip
	// per dir buries the run in a thousand SKIP lines and hides the selection summary.
	// Their out.test.toml is left alone, which is what a partial run should do.
	if selectChanged {
		testDirs = slices.DeleteFunc(testDirs, func(dir string) bool {
			_, ok := changedTests[dir]
			return !ok && !namedTests.Has(dir)
		})
	}

	if len(selectedTests) > 0 {
		testDirs = slices.DeleteFunc(testDirs, func(n string) bool {
			return !slices.Contains(selectedTests, n)
		})
		require.Len(t, testDirs, len(selectedTests), "selectedTests=%#v did not match all tests\n%#v", selectedTests, testDirs)
	}

	skippedDirs := 0
	totalDirs := 0
	selectedDirs := 0

	envFilters := getEnvFilters(t)

	// Phases are only needed in update mode, where phase 0 tests regenerate
	// output files that phase 1 tests read via $TESTDIR. In normal runs,
	// those files are already committed and stable.
	usePhases := testdiff.OverwriteMode
	var phase0wg sync.WaitGroup
	phase1Gate := make(chan struct{})
	if !usePhases {
		close(phase1Gate)
	}

	for _, dir := range testDirs {
		totalDirs += 1

		t.Run(dir, func(t *testing.T) {
			selectedDirs += 1

			config, configPath := internal.LoadConfig(t, dir)
			err := validateTestPhase(config.Phase)
			if err != nil {
				t.Fatalf("Invalid config %s: %s", configPath, err)
			}

			// Generate materialized config for this test.
			// We do this before skipping the test, so the configs are generated for all tests.
			materializedConfig := internal.GenerateMaterializedConfig(&config)
			outPath := filepath.Join(dir, internal.MaterializedConfigFile)
			if existing, _ := os.ReadFile(outPath); string(existing) != materializedConfig {
				testutil.WriteFile(t, outPath, materializedConfig)
			}

			// If only regenerating out.test.toml, skip the actual test execution
			if OnlyOutTestToml {
				t.Skip("Skipping test execution (only regenerating out.test.toml)")
			}

			skipReason := getSkipReason(&config, configPath, namedTests.Exact(dir), liteboxConfigured)
			if skipReason == "" && inprocessMode && !Forcerun {
				skipReason = inprocessSkipReason(dir)
			}
			if skipReason != "" {
				skippedDirs += 1
				t.Skip(skipReason)
			}

			runParallel := !inprocessMode
			if benchmarkMode && strings.Contains(dir, "benchmark") {
				runParallel = false
			}

			// t.Run blocks until t.Parallel() is called, so Add must happen before t.Parallel().
			// This ensures all phase0 adds are visible before the wait goroutine starts.
			if usePhases && config.Phase == 0 {
				phase0wg.Add(1)
				t.Cleanup(phase0wg.Done)
			}

			if runParallel {
				t.Parallel()
			}

			if config.Phase != 0 {
				<-phase1Gate
			}

			// Build extra vars for exclusion matching (config state as env vars)
			var extraVars []string
			if cloudEnv != "" {
				extraVars = append(extraVars, "CONFIG_Cloud=true")
			}

			if _, ok := config.EnvMatrix["DATABRICKS_BUNDLE_ENGINE"]; ok {
				t.Fatalf("%s: EnvMatrix.DATABRICKS_BUNDLE_ENGINE is not needed, the direct engine is the only engine; remove it from test.toml", dir)
			}

			expanded := internal.ExpandEnvMatrix(config.EnvMatrix, config.EnvMatrixExclude, extraVars)
			if Subset {
				expanded = internal.SubsetExpanded(expanded, dir)
			}

			// If the matrix expands to a single empty envset, run the test directly
			// without creating a subtest (avoids the "#00" dummy subtest name).
			if len(expanded) == 1 && len(expanded[0]) == 0 {
				if reason := subset.skipReason(dir, nil); reason != "" {
					t.Skip(reason)
				}
				faultCount := internal.FaultCount(isChangedVariant(changedTests, dir, nil))
				runTest(t, dir, 0, coverDir, repls.Clone(), config, nil, envFilters, sandboxProxyURL, faultCount, runParallel)
			} else {
				matched := false
				for ind, envset := range expanded {
					// Under selection.EnvVar, an invariant dir re-enabled by a
					// specific config change runs only its matching variants.
					if selectChanged && !isSelectedVariant(changedTests, namedTests, dir, envset) {
						continue
					}
					matched = true
					envname := strings.Join(envset, "/")
					t.Run(envname, func(t *testing.T) {
						if runParallel {
							t.Parallel()
						}
						if reason := subset.skipReason(dir, envset); reason != "" {
							t.Skip(reason)
						}
						faultCount := internal.FaultCount(isChangedVariant(changedTests, dir, envset))
						runTest(t, dir, ind, coverDir, repls.Clone(), config, envset, envFilters, sandboxProxyURL, faultCount, runParallel)
					})
				}
				if selectChanged && !matched {
					t.Skip("No environment matrix variants match changed-test selection")
				}
			}
		})
	}

	if usePhases {
		go func() {
			phase0wg.Wait()
			close(phase1Gate)
		}()
	}

	t.Logf("Summary (dirs): %d/%d/%d run/selected/total, %d skipped", selectedDirs-skippedDirs, selectedDirs, totalDirs, skippedDirs)

	return selectedDirs - skippedDirs
}

func getEnvFilters(t *testing.T) []string {
	envFilterValue := os.Getenv(EnvFilterVar)
	if envFilterValue == "" {
		return nil
	}

	filters := strings.Split(envFilterValue, ",")
	outFilters := make([]string, 0, len(filters))

	for _, filter := range filters {
		items := strings.Split(filter, "=")
		if len(items) != 2 || len(items[0]) == 0 {
			t.Fatalf("Invalid filter %q in %s=%q", filter, EnvFilterVar, envFilterValue)
		}
		key := items[0]
		// Clear it just to be sure, since it's going to be part of os.Environ() and we're going to add different value based on settings.
		os.Unsetenv(key)
		outFilters = append(outFilters, key+"="+items[1])
	}

	return outFilters
}

func getTests(t *testing.T) []string {
	// Tests are discovered relative to the acceptance dir, which is the working directory.
	testDirs, err := selection.FindTestDirs(".")
	require.NoError(t, err)
	return testDirs
}

func validateTestPhase(phase int) error {
	if phase == 0 || phase == 1 {
		return nil
	}

	return fmt.Errorf("Phase must be 0 or 1, got %d", phase)
}

// isSelectedVariant reports whether the variant envset of dir is selected, either as a changed
// test or as one named in the last commit message.
func isSelectedVariant(changedTests map[string][]string, namedTests selection.Named, dir string, envset []string) bool {
	return isChangedVariant(changedTests, dir, envset) || namedTests.Matches(dir, envset)
}

// isChangedVariant reports whether the branch changes the variant, leaving out the tests the last
// commit message names: those are named for a cloud run, and get the fault runs (-faultcountchanged)
// of a changed test only if the branch changes them too.
func isChangedVariant(changedTests map[string][]string, dir string, envset []string) bool {
	filters, ok := changedTests[dir]
	return ok && selection.MatchesFilters(envset, filters)
}

// Return a reason to skip the test. Empty string means "don't skip". named is set for a test
// the last commit message names by its own name (not by a path above it), which runs on cloud
// even if it is CloudSlow.
func getSkipReason(config *internal.TestConfig, configPath string, named, liteboxConfigured bool) string {
	if Forcerun {
		return ""
	}

	cloudEnv := os.Getenv("CLOUD_ENV")
	isRunningOnCloud := cloudEnv != ""

	if WorkspaceTmpDir {
		if isRunningOnCloud && !isTruePtr(config.RunsOnDbr) {
			return "Disabled because RunsOnDbr is not true in " + configPath
		}
		if !isRunningOnCloud && config.RunsOnDbr != nil && !*config.RunsOnDbr {
			return "Disabled via RunsOnDbr = false in " + configPath
		}
	}

	isEnabled, isPresent := config.GOOS[runtime.GOOS]
	if isPresent && !isEnabled {
		return fmt.Sprintf("Disabled via GOOS.%s setting in %s", runtime.GOOS, configPath)
	}

	if liteboxConfigured && config.Litebox != nil && !*config.Litebox {
		return "Disabled via Litebox setting in " + configPath
	}

	if isRunningOnCloud {
		cloudEnvBase := getCloudEnvBase(cloudEnv)
		isEnabled, isPresent := config.CloudEnvs[cloudEnvBase]
		if isPresent && !isEnabled {
			return fmt.Sprintf("Disabled via CloudEnvs.%s setting in %s (CLOUD_ENV=%s)", cloudEnvBase, configPath, cloudEnv)
		}

		if !isTruePtr(config.Cloud) {
			return fmt.Sprintf("Disabled via Cloud setting in %s (CLOUD_ENV=%s)", configPath, cloudEnv)
		}

		// CloudSlow only narrows an already-enabled cloud run: skip it under -short.
		if isTruePtr(config.CloudSlow) && testing.Short() && !named {
			return fmt.Sprintf("Disabled via CloudSlow setting in %s (CLOUD_ENV=%s, Short=%v)", configPath, cloudEnv, testing.Short())
		}
	}

	return ""
}

// Cap at 11 digits: the prefix "ci<runID>x<suffix>" plus the 8-char random
// minimum must fit the 26-char unique name (26 - 8 - len("ci")-len("x") -
// bundleLegSuffixLen = 11), so a longer GITHUB_RUN_ID is treated as absent
// rather than building a prefix ciUniqueName would silently drop.
var ciRunID = regexp.MustCompile(`^[0-9]{1,11}$`)

// bundleLegSuffixLen is the length of the per-process random suffix that keeps
// each matrix leg's bundle names distinct within a run (useful when eyeballing
// leaked deployments). The run-wide cleanup matches on the "ci<runID>x" prefix
// alone, so it sweeps every leg regardless of the suffix.
const bundleLegSuffixLen = 4

// bundleNamePrefix is the sweepable prefix embedded into every $UNIQUE_NAME on
// cloud runs (see newBundleNamePrefix / ciUniqueName). Set once in testAccept,
// empty off cloud where names need no attribution.
var bundleNamePrefix string

// ciRunPrefix returns the run-wide "ci<runID>x" prefix that attributes every
// bundle a cloud run deploys to its GitHub run, so they can be swept by
// acceptance/cleanup and tools/sweep_test_resources.py. The run id (all digits)
// is delimited by "x" so the prefix stays collision-free between runs whose ids
// share a leading substring. Returns "" when GITHUB_RUN_ID is unset or not a
// valid numeric id (e.g. a local `deco env run`).
func ciRunPrefix() string {
	runID := os.Getenv("GITHUB_RUN_ID")
	if !ciRunID.MatchString(runID) {
		return ""
	}
	return "ci" + runID + "x"
}

// newBundleNamePrefix builds the "ci<runID>x<suffix>" prefix that ciUniqueName
// stamps into every $UNIQUE_NAME so deployed bundles can be attributed and swept.
// Returns "" on non-CI runs (no GITHUB_RUN_ID), where cleanup is not automatic.
func newBundleNamePrefix() string {
	prefix := ciRunPrefix()
	if prefix == "" {
		return ""
	}
	const alphabet = "0123456789abcdefghijklmnopqrstuvwxyz"
	suffix := make([]byte, bundleLegSuffixLen)
	for i := range suffix {
		suffix[i] = alphabet[rand.IntN(len(alphabet))]
	}
	return prefix + string(suffix)
}

// ciUniqueName prepends prefix to the random unique name, preserving its length
// (e.g. "app-$UNIQUE_NAME" is exactly the 30-char app name maximum) and its
// lowercase-alphanumeric shape so it stays valid everywhere $UNIQUE_NAME is used
// (app names, Python and Unity Catalog identifiers). Returns random unchanged
// when prefix is empty or too long to leave at least 8 random characters.
func ciUniqueName(prefix, random string) string {
	// newBundleNamePrefix keeps the prefix short enough to leave at least this
	// many random characters (empty prefix trivially fits); a longer one is a bug.
	const minRandom = 8
	cut := len(random) - len(prefix)
	if cut < minRandom {
		panic(fmt.Sprintf("bundle name prefix %q leaves only %d of %d random chars, need %d", prefix, cut, len(random), minRandom))
	}
	return prefix + random[:cut]
}

// runTest runs a test, then, in fault mode and if it passed, faultCount fault runs of it (-1 for
// all), each with one request failed.
func runTest(t *testing.T,
	dir string,
	variant int,
	coverDir string,
	repls testdiff.ReplacementsContext,
	config internal.TestConfig,
	customEnv []string,
	envFilters []string,
	sharedProxyURL string,
	faultCount int,
	runParallel bool,
) {
	faultRepls := repls.Clone()
	clean := runTestOnce(t, dir, variant, coverDir, repls, config, customEnv, envFilters, sharedProxyURL, nil)
	if !internal.FaultMode() || t.Failed() {
		return
	}
	faults, err := internal.DrawFaults(t, config, clean, faultCount)
	if errors.Is(err, internal.ErrNoFaults) {
		t.Log(err)
		return
	}
	require.NoError(t, err)
	for i, fault := range faults {
		t.Run(fmt.Sprintf("fault_%d", i+1), func(t *testing.T) {
			if runParallel {
				t.Parallel()
			}
			// With -fault, the only fault run is fault_1. Naming it leaves out the test dirs nested in
			// this one, which -run would select too, while the clean run still runs first.
			rerun := t.Name()[:strings.LastIndex(t.Name(), "/")] + "/fault_1"
			t.Logf("Failing %s #%d with %s. Rerun: go test ./acceptance -run %s -fault %s",
				fault.Request, fault.Occurrence, fault.Kind, shellQuote(exactRunPattern(rerun)), shellQuote(internal.FormatFault(fault)))
			// The fault runs' coverage goes to a throwaway directory: in the clean run's directory it
			// would count the error paths of faults, and without one a CLI built with -cover warns
			// "GOCOVERDIR not set" into the output.
			faultCoverDir := ""
			if coverDir != "" {
				faultCoverDir = t.TempDir()
			}
			run := runTestOnce(t, dir, variant, faultCoverDir, faultRepls.Clone(), config, customEnv, envFilters, sharedProxyURL, &fault)
			if !t.Failed() && run.Fired() == nil {
				// A rerun with -fault must reproduce the fault, or it passes without testing it.
				if internal.FaultFlag != "" {
					t.Error("The fault matched no request: -fault names no request of this test, or the test made other requests than in the run that printed it")
					return
				}
				t.Skip("The fault matched no request: the test made other requests than in its clean run")
			}
		})
	}
}

// shellQuote quotes s for a POSIX shell.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// exactRunPattern returns a -run pattern that selects only the test named name.
func exactRunPattern(name string) string {
	segments := strings.Split(name, "/")
	for i, segment := range segments {
		segments[i] = "^" + regexp.QuoteMeta(segment) + "$"
	}
	return strings.Join(segments, "/")
}

// runTestOnce runs a test once. In fault mode it returns the request faults of the run, with
// planned injected if not nil; otherwise it returns nil.
func runTestOnce(t *testing.T,
	dir string,
	variant int,
	coverDir string,
	repls testdiff.ReplacementsContext,
	config internal.TestConfig,
	customEnv []string,
	envFilters []string,
	sharedProxyURL string,
	planned *testserver.RequestFault,
) *internal.FaultRun {
	// Check env filters early, before creating any resources like directories on the file system.
	// Creating / deleting too many directories causes this error on the workspace FUSE mount:
	// unlinkat <workspace_path>: directory not empty. Thus avoiding unnecessary directory creation
	// is important.
	testEnv := buildTestEnv(config.Env, customEnv)
	checkEnvFilters(t, testEnv, envFilters)

	if LogConfig {
		configBytes, err := json.MarshalIndent(config, "", "  ")
		require.NoError(t, err)
		t.Log(string(configBytes))
	}

	tailOutput := Tail
	cloudEnv := os.Getenv("CLOUD_ENV")
	isRunningOnCloud := cloudEnv != ""

	if isRunningOnCloud && isTruePtr(config.CloudSlow) && testing.Verbose() {
		// Combination of CloudSlow and -v auto-enables -tail
		tailOutput = true
	}

	id := uuid.New()
	uniqueName := strings.ToLower(strings.Trim(base32.StdEncoding.EncodeToString(id[:]), "="))
	// Embed the run prefix, when present, so leaked resources can be attributed to this leg and swept.
	uniqueName = ciUniqueName(bundleNamePrefix, uniqueName)
	repls.Set(uniqueName, "[UNIQUE_NAME]")

	var tmpDir string
	var err error
	if KeepTmp {
		tempDirBase := filepath.Join(os.TempDir(), "acceptance")
		_ = os.Mkdir(tempDirBase, 0o755)
		tmpDir, err = os.MkdirTemp(tempDirBase, "") //nolint:usetesting // KeepTmp: dir must persist after test for debugging
		require.NoError(t, err)
		t.Logf("Created directory: %s", tmpDir)
	} else if WorkspaceTmpDir {
		// If the test is being run on DBR, auth is already configured
		// by the dbr_runner notebook by reading a token from the notebook context and
		// setting DATABRICKS_TOKEN and DATABRICKS_HOST environment variables.
		tmpDir = workspaceTmpDir(t)

		// Run DBR tests on the workspace file system to mimic usage from
		// DABs in the workspace.
		t.Logf("Running DBR tests on %s", tmpDir)
	} else {
		tmpDir = t.TempDir()
	}

	// Harness-owned files (the merged entry-point script, output.txt, out.requests.txt)
	// live outside the test dir so the bundle sync doesn't upload them as bundle sources.
	// Otherwise they land in the deploy and skew the synced "Files: N" set.
	// Register this repl before [TEST_TMP_DIR] so it wins: outputDir is a sibling of
	// tmpDir, so the [TEST_TMP_DIR]_PARENT repl would otherwise match it first.
	outputDir := t.TempDir()
	repls.SetPath(outputDir, "[OUTPUT_DIR]")

	repls.SetPathWithParents(tmpDir, "[TEST_TMP_DIR]")

	// The merged script lives in outputDir (see above), and is run from there (cmd.Dir
	// below). It cd's into the bundle dir first so relative paths inside the script
	// resolve there, while $0 stays "script" (no temp path leaks into error output).
	scriptContents := "cd \"$TEST_TMP_DIR\"\n" + readMergedScriptContents(t, dir)
	testutil.WriteFile(t, filepath.Join(outputDir, EntryPointScript), scriptContents)

	// Generate materialized config for this test
	inputs := make(map[string]bool, 2)
	outputs := make(map[string]bool, 2)
	err = CopyDir(dir, tmpDir, inputs, outputs)
	require.NoError(t, err)

	// out.test.toml is written to the source dir during test discovery, not compared.
	delete(outputs, internal.MaterializedConfigFile)

	timeout := config.Timeout

	if runtime.GOOS == "windows" {
		if isRunningOnCloud {
			timeout = max(timeout, config.TimeoutWindows, config.TimeoutCloud)
		} else {
			timeout = max(timeout, config.TimeoutWindows)
		}
	} else if isRunningOnCloud {
		timeout = max(timeout, config.TimeoutCloud)
	}

	if IsRunningOnCI {
		timeout = time.Duration(float64(timeout) * config.TimeoutCIMultiplier)
	}

	ctx, cancelFunc := context.WithTimeout(t.Context(), timeout)
	defer cancelFunc()
	args := []string{"bash", "-euo", "pipefail", EntryPointScript}
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)

	var faultRun *internal.FaultRun
	if internal.FaultMode() {
		faultRun = &internal.FaultRun{Planned: planned}
	}
	cfg, user, workspaceID, hosts := internal.PrepareServerAndClient(t, config, LogRequests, outputDir, testEnv, faultRun)
	testdiff.PrepareReplacementsUser(t, &repls, user)
	testdiff.PrepareReplacementsWorkspaceConfig(t, &repls, cfg)
	// The test server's other hosts, e.g. [STORAGE_URL] and [STORAGE_HOST].
	for _, name := range slices.Sorted(maps.Keys(hosts)) {
		hostURL := hosts[name]
		repls.Set(hostURL, "["+strings.ToUpper(name)+"_URL]")
		repls.Set(strings.TrimPrefix(hostURL, "http://"), "["+strings.ToUpper(name)+"_HOST]")
	}
	repls.Set(workspaceID, "[WORKSPACE_ID]")

	cmd.Env = auth.ProcessEnv(cfg)

	rateLimit := os.Getenv("DATABRICKS_RATE_LIMIT")
	if rateLimit == "" {
		if isRunningOnCloud {
			rateLimit = "100"
		} else {
			rateLimit = "1000000000"
		}
	}
	cmd.Env = append(cmd.Env, "DATABRICKS_RATE_LIMIT="+rateLimit)
	cmd.Env = append(cmd.Env, "UNIQUE_NAME="+uniqueName)
	cmd.Env = append(cmd.Env, "TEST_TMP_DIR="+tmpDir)
	// Forward slashes: scripts pass $OUT_REQUESTS straight to bash tools, and a
	// backslash Windows path would be mangled inside double quotes in Git Bash.
	cmd.Env = append(cmd.Env, "OUT_REQUESTS="+filepath.ToSlash(filepath.Join(outputDir, "out.requests.txt")))

	replsPath := filepath.Join(t.TempDir(), ReplsEnvVar)
	cmd.Env = append(cmd.Env, ReplsEnvVar+"="+replsPath)

	if Replay {
		cmd.Env = append(cmd.Env, "ACC_REPLAY_DIR="+replayDirOf(t, dir, variant))
	}

	// populate CLOUD_ENV_BASE
	envBase := getCloudEnvBase(cloudEnv)
	cmd.Env = append(cmd.Env, "CLOUD_ENV_BASE="+envBase)

	// Must be added PrepareReplacementsUser, otherwise conflicts with [USERNAME]
	testdiff.PrepareReplacementsUUID(t, &repls)

	// User replacements:
	repls.Repls = append(repls.Repls, config.Repls...)

	if faultRun != nil {
		faultRepls := repls.Clone()
		faultRun.Arm(faultRepls.Replace)
	}

	// Save replacements so that they can be read by the scripts (diff.py, sort_lines.py).
	// One JSON object per line, because scripts append their own replacements to this file.
	var replsLines strings.Builder
	for _, repl := range repls.Repls {
		line, err := json.Marshal(repl)
		require.NoError(t, err)
		replsLines.Write(line)
		replsLines.WriteByte('\n')
	}
	testutil.WriteFile(t, replsPath, replsLines.String())
	replsWritten := len(repls.Repls)

	if coverDir != "" {
		// Creating individual coverage directory for each test, because writing to the same one
		// results in sporadic failures like this one (only if tests are running in parallel):
		// +error: coverage meta-data emit failed: writing ... rename .../tmp.covmeta.b3f... .../covmeta.b3f2c...: no such file or directory
		// Note: should not use dir, because single dir can generate multiple tests via EnvMatrix
		coverDir = filepath.Join(coverDir, strings.ReplaceAll(dir, string(os.PathSeparator), "--"))
		if variant != 0 {
			coverDir += strconv.Itoa(variant)
		}
		err := os.MkdirAll(coverDir, os.ModePerm)
		require.NoError(t, err)
		// The directory name does not say which variant it is; tools/coverpack reads the test name from here.
		testutil.WriteFile(t, filepath.Join(coverDir, "name"), t.Name())
		cmd.Env = append(cmd.Env, "GOCOVERDIR="+coverDir)
	}

	// Set unique cache folder for this test to avoid race conditions between parallel tests
	// Use test temp directory to avoid polluting user's cache
	uniqueCacheDir := filepath.Join(t.TempDir(), ".cache")
	cmd.Env = append(cmd.Env, "DATABRICKS_CACHE_DIR="+uniqueCacheDir)

	// Disable the passive update notice explicitly. It is already suppressed
	// implicitly (dev builds, non-TTY stderr, CI), but tests that run released
	// binaries (e.g. -useversion) must never reach GitHub or print the notice
	// into compared output. Tests can override this via Env.* in test.toml.
	cmd.Env = append(cmd.Env, "DATABRICKS_CLI_DISABLE_UPDATE_CHECK=true")

	// Neutralize Databricks-internal development-environment interference so
	// acceptance tests behave the same as on CI (which has none of this). Two
	// sources both reach the blocking proxy on every git invocation:
	//
	//  1. A command-timing shim that wraps git (ahead of the real binary on
	//     PATH) and POSTs per-command metrics over the network.
	//     COMMAND_TIMER_DISABLE=1 makes it pass through without the beacon.
	//  2. A managed global git config installs a core.hooksPath whose hooks
	//     (secret scanning, etc.) also beacon metrics. Ignoring the global and
	//     system git config disables those hooks and keeps tests hermetic; tests
	//     configure the repos they create via git-repo-init locally.
	cmd.Env = append(cmd.Env, "COMMAND_TIMER_DISABLE=1")
	cmd.Env = append(cmd.Env, "GIT_CONFIG_GLOBAL="+os.DevNull)
	cmd.Env = append(cmd.Env, "GIT_CONFIG_SYSTEM="+os.DevNull)

	if !isRunningOnCloud {
		// The testserver answers at once, so the CLI's 15s pause between retries (libs/retry) only
		// slows tests down. On cloud the real pause gives a failing backend time to recover. A
		// test's Env, applied below, can still set its own.
		cmd.Env = append(cmd.Env, retry.IntervalMsVariable+"=100")
	}

	for _, kv := range testEnv {
		key, value, _ := strings.Cut(kv, "=")
		// Only add replacement by default if value is part of EnvMatrix with more than 1 option and length is 4 or more chars
		// (to avoid matching "yes" and "no" values from template input parameters)
		defaultRepl := hasKey(customEnv, key) && len(config.EnvMatrix[key]) > 1 && len(value) >= 4
		cmd.Env = addEnvVar(t, cmd.Env, &repls, key, value, config.EnvRepl, defaultRepl)
	}

	absDir, err := filepath.Abs(dir)
	require.NoError(t, err)
	// Use forward slashes so paths built from $TESTDIR (e.g. echoed in trace
	// output) are stable across OSes and don't need per-test slash replacements.
	cmd.Env = append(cmd.Env, "TESTDIR="+filepath.ToSlash(absDir))
	cmd.Env = append(cmd.Env, "CLOUD_ENV="+cloudEnv)
	cmd.Env = append(cmd.Env, "CURRENT_USER_NAME="+user.UserName)
	if !isRunningOnCloud {
		// Expose a guest token for the as-test-sp helper: the guest prefix plus
		// the primary identity's uuid suffix make it share the same fake
		// workspace. On cloud TEST_SP_TOKEN comes from the real environment.
		suffix := cfg.Token
		for _, prefix := range []string{testserver.UserNameTokenPrefix, testserver.ServicePrincipalTokenPrefix} {
			suffix = strings.TrimPrefix(suffix, prefix)
		}
		cmd.Env = append(cmd.Env, "TEST_SP_TOKEN="+testserver.GuestServicePrincipalTokenPrefix+suffix)

		proxyURL := sharedProxyURL
		if DebugSandbox {
			// Per-test proxy: errors are attributed to this subtest's t, making
			// it immediately clear which test caused the internet access.
			proxyURL = internal.StartRejectingProxy(t, "")
		}
		// Block both HTTP and HTTPS external traffic. NO_PROXY below exempts the
		// local test server (http://127.0.0.1:PORT, or http://[::1]:PORT on DBR)
		// so its traffic is not intercepted.
		cmd.Env = append(cmd.Env, "HTTP_PROXY="+proxyURL)
		cmd.Env = append(cmd.Env, "HTTPS_PROXY="+proxyURL)
		// Python's urllib does not automatically bypass the proxy for loopback
		// addresses the way Go does, so the test-server helper scripts
		// (kill_after.py, callserver.py, …) would route their requests through
		// the blocking proxy. NO_PROXY exempts them.
		// [::1] covers servers listening on testserver.LoopbackHostEnvVar=::1.
		cmd.Env = append(cmd.Env, "NO_PROXY=127.0.0.1,localhost,::1,[::1]")
	}
	// Run from outputDir so the entry-point script isn't a bundle source; the script
	// cd's into tmpDir (the bundle dir) as its first line.
	cmd.Dir = outputDir

	outputPath := filepath.Join(outputDir, "output.txt")
	out, err := os.Create(outputPath)
	require.NoError(t, err)
	defer out.Close()

	skipReason, err := runWithLog(t, cmd, out, tailOutput, timeout)

	if skipReason != "" {
		t.Skip("Skipping based on output: " + skipReason)
	}

	// Include exit code in output (if non-zero)
	formatOutput(out, err)
	require.NoError(t, out.Close())

	loadScriptReplacements(t, &repls, replsPath, replsWritten)

	printedRepls := false

	pathFilter := preparePathFilter(config, customEnv)
	sortLines := compileSortLines(t, config)
	suppressLines := compileSuppressLines(t, config)

	// output.txt lives in outputDir, not tmpDir, so the bundle sync never uploads it;
	// compare it from there. Every run produces it, so compare it explicitly rather
	// than relying on it turning up in the tmpDir scan below. out.requests.txt also
	// stays in outputDir and is never compared: tests assert on recorded requests
	// through print_requests.py, not by committing the raw recording.
	doComparison(t, repls, sortLines, suppressLines, dir, outputDir, "output.txt", &printedRepls)

	// Compare expected outputs
	for relPath := range outputs {
		if relPath == "output.txt" {
			// Handled above: it is produced in outputDir, not tmpDir.
			continue
		}
		if shouldSkip(pathFilter, relPath) {
			continue
		}

		doComparison(t, repls, sortLines, suppressLines, dir, tmpDir, relPath, &printedRepls)
	}

	// Make sure there are not unaccounted for new files
	files := ListDir(t, tmpDir)
	var unexpected []string
	for _, relPath := range files {
		if _, ok := inputs[relPath]; ok {
			continue
		}
		if _, ok := outputs[relPath]; ok {
			continue
		}
		if config.CompiledIgnoreObject.MatchesPath(relPath) && !strings.HasPrefix(relPath, "out") {
			continue
		}
		if strings.HasPrefix(filepath.Base(relPath), "LOG") {
			prefix := relPath + ": "
			messages := testutil.ReadFile(t, filepath.Join(tmpDir, relPath))
			messages = strings.TrimRight(messages, "\r\n \t")
			messages = truncateLines(messages, MaxLogLines)
			messages = prefix + strings.ReplaceAll(messages, "\n", "\n"+prefix)
			if strings.Contains(messages, "\n") {
				messages = "\n" + messages
			}
			t.Log(messages)
			continue
		}
		unexpected = append(unexpected, relPath)
		if strings.HasPrefix(relPath, "out") {
			// We have a new file starting with "out"
			// Show the contents & support overwrite mode for it:
			doComparison(t, repls, sortLines, suppressLines, dir, tmpDir, relPath, &printedRepls)
		}
	}

	if len(unexpected) > 0 {
		t.Error("Test produced unexpected files:\n" + strings.Join(unexpected, "\n"))
	}

	return faultRun
}

// truncateLines keeps at most maxLines lines of s, appending a note about how many were
// dropped. maxLines <= 0 disables truncation.
func truncateLines(s string, maxLines int) string {
	if maxLines <= 0 {
		return s
	}
	lines := strings.Split(s, "\n")
	if len(lines) <= maxLines {
		return s
	}
	dropped := len(lines) - maxLines
	kept := strings.Join(lines[:maxLines], "\n")
	return fmt.Sprintf("%s\n... (%d more lines truncated, raise DATABRICKS_CLI_TEST_MAX_LOG to see more)", kept, dropped)
}

// checkEnvFilters skips the test if any env filter doesn't match testEnv. Filters that
// share a key are alternatives, so INPUT_CONFIG=a together with INPUT_CONFIG=b runs both
// variants rather than neither (see selection.MatchesFilters).
func checkEnvFilters(t *testing.T, testEnv, envFilters []string) {
	if !selection.MatchesFilters(testEnv, envFilters) {
		t.Skipf("Skipping because test environment (%s) does not match filters (%s)",
			strings.Join(testEnv, " "), strings.Join(envFilters, " "))
	}
}

// envAliases are short EnvMatrix keys, expanded here into the variable the CLI reads. Every
// matrix key ends up in the variant's test name, so a long one makes every name that carries
// it hard to read. Tests may still name the variable itself; the alias is only shorter.
var envAliases = map[string]string{
	"DMS": "DATABRICKS_BUNDLE_DEPLOYMENT_HISTORY",
}

// buildTestEnv builds the test environment from config.Env and customEnv.
// customEnv (from EnvMatrix) takes precedence over config.Env.
func buildTestEnv(configEnv map[string]string, customEnv []string) []string {
	env := make([]string, 0, len(configEnv)+len(customEnv))

	// Add config.Env first (but skip keys that exist in customEnv)
	for _, key := range slices.Sorted(maps.Keys(configEnv)) {
		if hasKey(customEnv, key) {
			continue
		}
		env = append(env, key+"="+configEnv[key])
	}

	// Add customEnv second (takes precedence)
	env = append(env, customEnv...)

	// An alias sets the variable it stands for, unless the test set that itself.
	for _, kv := range customEnv {
		key, value, _ := strings.Cut(kv, "=")
		full, ok := envAliases[key]
		if !ok || hasKey(env, full) {
			continue
		}
		env = append(env, full+"="+value)
	}

	return env
}

func hasKey(env []string, key string) bool {
	for _, kv := range env {
		k, _, ok := strings.Cut(kv, "=")
		if ok && k == key {
			return true
		}
	}
	return false
}

func addEnvVar(t *testing.T, env []string, repls *testdiff.ReplacementsContext, key, value string, envRepl map[string]bool, defaultRepl bool) []string {
	newValue, newValueWithPlaceholders := internal.SubstituteEnv(value, env)
	if value != newValue {
		t.Logf("Substituted %s %#v -> %#v (%#v)", key, value, newValue, newValueWithPlaceholders)
	}

	shouldRepl, ok := envRepl[key]
	if !ok {
		shouldRepl = defaultRepl
	}

	if shouldRepl {
		repls.Set(newValue, "["+key+"]")
		// newValue won't match because parts of it were already replaced; we adding it anyway just in case but we need newValueWithPlaceholders:
		repls.Set(newValueWithPlaceholders, "["+key+"]")
	}

	return append(env, key+"="+newValue)
}

// compileSortLines compiles the enabled SortLines patterns from the test config.
// Patterns are returned in name order so the result does not depend on map iteration.
func compileSortLines(t *testing.T, config internal.TestConfig) []*regexp.Regexp {
	result := make([]*regexp.Regexp, 0, len(config.SortLines))
	for _, name := range slices.Sorted(maps.Keys(config.SortLines)) {
		if on, ok := config.SortLinesOn[name]; ok && !on {
			continue
		}
		re, err := regexp.Compile(config.SortLines[name])
		if err != nil {
			t.Fatalf("Invalid SortLines pattern %s = %#v: %s", name, config.SortLines[name], err)
		}
		result = append(result, re)
	}
	return result
}

// compileSuppressLines compiles the non-empty SuppressLines patterns from the test config.
// Patterns are returned in name order so the result does not depend on map iteration.
func compileSuppressLines(t *testing.T, config internal.TestConfig) []*regexp.Regexp {
	result := make([]*regexp.Regexp, 0, len(config.SuppressLines))
	for _, name := range slices.Sorted(maps.Keys(config.SuppressLines)) {
		pattern := config.SuppressLines[name]
		if pattern == "" {
			continue
		}
		re, err := regexp.Compile(pattern)
		if err != nil {
			t.Fatalf("Invalid SuppressLines pattern %s = %#v: %s", name, pattern, err)
		}
		result = append(result, re)
	}
	return result
}

// replaceAndSuppress applies repls to output and removes the lines that then match a suppressLines
// pattern, returning those lines as replaced. The kept lines are replaced again on their own, since
// distinct values are numbered by first appearance ([UUID][0], [UUID][1]): a suppressed retry
// warning that names a UUID would otherwise take a number and shift the numbers of the rest.
func replaceAndSuppress(repls testdiff.ReplacementsContext, output string, suppressLines []*regexp.Regexp) (string, []string) {
	replaced := repls.Replace(output)
	if !slices.ContainsFunc(suppressLines, func(re *regexp.Regexp) bool { return matchesAnyLine(re, replaced) }) {
		return replaced, nil
	}
	var kept, removed []string
	for line := range strings.SplitSeq(output, "\n") {
		// Replaced alone, a line has its distinct values unnumbered, which no pattern depends on.
		replacedLine := repls.Replace(line)
		if slices.ContainsFunc(suppressLines, func(re *regexp.Regexp) bool { return re.MatchString(replacedLine) }) {
			removed = append(removed, replacedLine)
		} else {
			kept = append(kept, line)
		}
	}
	return repls.Replace(strings.Join(kept, "\n")), removed
}

func matchesAnyLine(re *regexp.Regexp, s string) bool {
	for line := range strings.SplitSeq(s, "\n") {
		if re.MatchString(line) {
			return true
		}
	}
	return false
}

func doComparison(t *testing.T, repls testdiff.ReplacementsContext, sortLines, suppressLines []*regexp.Regexp, dirRef, dirNew, relPath string, printedRepls *bool) {
	pathRef := filepath.Join(dirRef, relPath)
	pathNew := filepath.Join(dirNew, relPath)
	bufRef, okRef := tryReading(t, pathRef)
	bufNew, okNew := tryReading(t, pathNew)
	if !okRef && !okNew {
		t.Errorf("Both files are missing or have errors: %s\npathRef: %s\npathNew: %s", relPath, pathRef, pathNew)
		return
	}

	valueRef := testdiff.NormalizeNewlines(bufRef)
	valueNew := testdiff.NormalizeNewlines(bufNew)

	// Apply replacements to the new value only.
	// The reference value is stored after applying replacements.
	if !NoRepl {
		var removed []string
		valueNew, removed = replaceAndSuppress(repls, valueNew, suppressLines)
		if len(removed) > 0 {
			t.Logf("Suppressed from %s:\n%s", relPath, strings.Join(removed, "\n"))
		}
	}

	// Move lines the test does not pin (e.g. retry warnings) from the compared output to the log.
	// Applied to the reference too, so a golden that still contains them compares the same way.
	for _, re := range suppressLines {
		var removed []string
		valueNew, removed = testdiff.RemoveLines(valueNew, re)
		valueRef, _ = testdiff.RemoveLines(valueRef, re)
		if len(removed) > 0 {
			t.Logf("Suppressed from %s:\n%s", relPath, strings.Join(removed, "\n"))
		}
	}

	// Canonicalize line runs whose order the command does not guarantee. Applied to
	// the reference too so a hand-edited golden compares the same way; sorting is
	// idempotent, so a stored reference is unaffected.
	for _, re := range sortLines {
		valueRef = testdiff.SortLineRuns(valueRef, re)
		valueNew = testdiff.SortLineRuns(valueNew, re)
	}

	// In update mode, regenerating the reference files is the goal: each branch below
	// writes or removes the reference and returns without failing the test. Genuine
	// problems still fail — read errors (via tryReading above), write errors (via
	// require/testutil), and the both-missing case above.

	// The test did not produce an expected output file.
	if okRef && !okNew {
		if testdiff.OverwriteMode {
			// The test no longer produces this output; drop the stale reference.
			t.Logf("Removing output file: %s", relPath)
			require.NoError(t, os.Remove(pathRef))
			return
		}
		t.Errorf("Missing output file: %s", relPath)
		return
	}

	// The test produced an unexpected output file.
	if !okRef && okNew {
		if testdiff.OverwriteMode {
			t.Logf("Writing output file: %s", relPath)
			testutil.WriteFile(t, pathRef, valueNew)
			return
		}
		t.Errorf("Unexpected output file: %s\npathRef: %s\npathNew: %s", relPath, pathRef, pathNew)
		if shouldShowDiff(pathNew, valueNew) {
			testdiff.AssertEqualTexts(t, pathRef, pathNew, valueRef, valueNew)
		}
		return
	}

	// In update mode, overwrite on any difference rather than calling
	// AssertEqualTexts, which would mark the test failed.
	if testdiff.OverwriteMode {
		if valueRef != valueNew {
			t.Logf("Overwriting existing output file: %s", relPath)
			testutil.WriteFile(t, pathRef, valueNew)
		}
		return
	}

	// Compare the reference and new values.
	equal := testdiff.AssertEqualTexts(t, pathRef, pathNew, valueRef, valueNew)

	if VerboseTest && !equal && printedRepls != nil && !*printedRepls {
		*printedRepls = true
		var items []string
		for _, item := range repls.Repls {
			items = append(items, fmt.Sprintf("REPL %s => %s", item.Old, item.New))
		}
		t.Log("Available replacements:\n" + strings.Join(items, "\n"))
	}
}

func shouldShowDiff(pathNew, valueNew string) bool {
	if strings.Contains(pathNew, "site-packages") {
		return false
	}
	if strings.Contains(pathNew, ".venv") {
		return false
	}
	if len(valueNew) > 10_000 {
		return false
	}
	// if file itself starts with "out" then it's likely to be intended to be recorded
	return strings.HasPrefix(filepath.Base(pathNew), "out")
}

// Returns combined script.prepare (root) + script.prepare (parent) + ... + script + ... + script.cleanup (parent) + ...
// Note, cleanups are not executed if main script fails; that's not a huge issue, since it runs it temp dir.
func readMergedScriptContents(t *testing.T, dir string) string {
	scriptContents := testutil.ReadFile(t, filepath.Join(dir, EntryPointScript))

	// Wrap script contents in a subshell such that changing the working
	// directory only affects the main script and not cleanup.
	scriptContents = "(\n" + scriptContents + ")\n"

	var prepares []string
	var cleanups []string

	for {
		x, ok := tryReading(t, filepath.Join(dir, CleanupScript))
		if ok {
			cleanups = append(cleanups, x)
		}

		x, ok = tryReading(t, filepath.Join(dir, PrepareScript))
		if ok {
			prepares = append(prepares, x)
		}

		if dir == "" || dir == "." {
			break
		}

		dir = filepath.Dir(dir)
		require.True(t, filepath.IsLocal(dir))
	}

	slices.Reverse(prepares)
	prepares = append(prepares, scriptContents)
	prepares = append(prepares, cleanups...)
	return strings.Join(prepares, "\n")
}

func getBuildDirRoot(cwd string) string {
	return filepath.Join(cwd, "build")
}

func getBuildDir(t *testing.T, cwd, osName, arch string) string {
	buildDir := filepath.Join(getBuildDirRoot(cwd), fmt.Sprintf("%s_%s", osName, arch))
	err := os.MkdirAll(buildDir, os.ModePerm)
	require.NoError(t, err)
	return buildDir
}

// getBinaryVersion runs `<path> version` and parses out the version string (e.g. "0.293.0").
func getBinaryVersion(t *testing.T, path string) string {
	t.Helper()
	out, err := exec.Command(path, "version").Output()
	require.NoError(t, err)
	// Output is "Databricks CLI v<version>\n"; strip the prefix.
	line := strings.TrimSpace(string(out))
	line = strings.TrimPrefix(line, "Databricks CLI v")
	return line
}

func BuildCLI(t *testing.T, buildDir, coverDir, osName, arch string) string {
	execPath := filepath.Join(buildDir, "databricks")
	if osName == "windows" {
		execPath += ".exe"
	}

	args := []string{
		"go", "build", "-o", execPath,
	}

	if coverDir != "" {
		args = append(args, "-cover")
	}

	if osName == "windows" {
		// Get this error on my local Windows:
		// error obtaining VCS status: exit status 128
		// Use -buildvcs=false to disable VCS stamping.
		args = append(args, "-buildvcs=false")
	}

	RunCommand(t, args, "..", []string{"GOOS=" + osName, "GOARCH=" + arch})
	return execPath
}

// buildSelectionCmd builds the test selection command, so a test can run it the way a
// developer does.
func buildSelectionCmd(t *testing.T, buildDir string) string {
	execPath := filepath.Join(buildDir, "selection"+exeSuffix)

	args := []string{"go", "build", "-o", execPath}
	if runtime.GOOS == "windows" {
		// See BuildCLI: VCS stamping fails on Windows.
		args = append(args, "-buildvcs=false")
	}
	// The package path goes last: go build reads anything after it as another package.
	args = append(args, "./internal/selection/cmd")
	RunCommand(t, args, ".", nil)

	return execPath
}

// inprocessSkipReason returns why the test in dir cannot run under -inprocess, or
// "" when it can. A script that runs the CLI through ptytest needs a terminal for
// the CLI, which the in-process CLI does not have, so its prompts never appear.
func inprocessSkipReason(dir string) string {
	script, err := os.ReadFile(filepath.Join(dir, "script"))
	if err != nil || !usesTerminal(string(script)) {
		return ""
	}
	return "Disabled under -inprocess: the script runs the CLI on a terminal through ptytest, which needs the built binary"
}

// usesTerminal reports whether a script runs the CLI, $CLI, through ptytest, the
// harness's terminal driver. A script that runs other programs through ptytest,
// as the ptytest selftest does, does not need the CLI on a terminal and still runs.
// See TestUsesTerminal for why a substring match is enough.
func usesTerminal(script string) bool {
	return strings.Contains(script, "ptytest") && strings.Contains(script, "$CLI")
}

// buildFakeAgentCLIs builds the stand-in for the claude, codex, gemini and copilot CLIs once, and copies it under each
// name, since a PATH lookup finds a binary by name. It returns the directory that holds them. It takes no *testing.T,
// so that it can run in the errgroup of the builds.
func buildFakeAgentCLIs(buildDir string) (string, error) {
	dir := filepath.Join(buildDir, "agent-clis")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	built := filepath.Join(dir, "fakeagent"+exeSuffix)
	args := []string{"go", "build", "-o", built}
	if runtime.GOOS == "windows" {
		// See BuildCLI: VCS stamping fails on Windows.
		args = append(args, "-buildvcs=false")
	}
	// The package path goes last: go build reads anything after it as another package.
	args = append(args, "./internal/fakeagent")
	if out, err := exec.Command(args[0], args[1:]...).CombinedOutput(); err != nil {
		return "", fmt.Errorf("building the agent CLI stand-in failed: %w\n%s", err, out)
	}

	data, err := os.ReadFile(built)
	if err != nil {
		return "", err
	}
	for _, name := range []string{"claude", "codex", "gemini", "copilot"} {
		// Rename over the old file: rewriting an executable in place keeps its inode, which macOS may kill on exec.
		path := filepath.Join(dir, name+exeSuffix)
		if err := os.WriteFile(path+".tmp", data, 0o755); err != nil {
			return "", err
		}
		if err := os.Rename(path+".tmp", path); err != nil {
			return "", err
		}
	}
	return dir, nil
}

// buildPtytest builds ptytest into buildDir/ptytest. It takes no *testing.T so it can
// run in the errgroup of the builds. It builds on every platform: on Windows the
// binary fails at start, which is a clearer error than a missing binary.
func buildPtytest(buildDir string) error {
	dir := filepath.Join(buildDir, "ptytest")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	args := []string{"go", "build", "-o", filepath.Join(dir, "ptytest"+exeSuffix)}
	if runtime.GOOS == "windows" {
		// See BuildCLI: VCS stamping fails on Windows.
		args = append(args, "-buildvcs=false")
	}
	// The package path goes last: go build reads anything after it as another package.
	args = append(args, "./internal/ptytest")
	if out, err := exec.Command(args[0], args[1:]...).CombinedOutput(); err != nil {
		return fmt.Errorf("building ptytest failed: %w\n%s", err, out)
	}
	return nil
}

// readGOFIPS140 returns the GOFIPS140 version the Taskfile pins for `task`
// builds; the release pipeline pins the same value independently in
// .goreleaser.yaml.
func readGOFIPS140(t *testing.T, cwd string) string {
	path := filepath.Join(cwd, "..", "Taskfile.yml")
	data, err := os.ReadFile(path)
	require.NoError(t, err)

	var taskfile struct {
		Env struct {
			GOFIPS140 string `yaml:"GOFIPS140"`
		} `yaml:"env"`
	}
	require.NoError(t, yaml.Unmarshal(data, &taskfile))
	require.NotEmpty(t, taskfile.Env.GOFIPS140, "GOFIPS140 not set in Taskfile.yml")
	return taskfile.Env.GOFIPS140
}

// CreateReleaseArtifacts builds release artifacts for the given OS using amd64 and arm64 architectures,
// archives them into zip files, and returns the directory containing the release artifacts.
func CreateReleaseArtifacts(t *testing.T, cwd, coverDir, osName string) string {
	releasesDir := filepath.Join(getBuildDirRoot(cwd), "releases")
	require.NoError(t, os.MkdirAll(releasesDir, os.ModePerm))
	for _, arch := range []string{"amd64", "arm64"} {
		CreateReleaseArtifact(t, cwd, releasesDir, coverDir, osName, arch)
	}
	return releasesDir
}

func CreateReleaseArtifact(t *testing.T, cwd, releasesDir, coverDir, osName, arch string) {
	buildDir := getBuildDir(t, cwd, osName, arch)
	execPath := BuildCLI(t, buildDir, coverDir, osName, arch)
	execInfo, err := os.Stat(execPath)
	require.NoError(t, err)

	zipName := fmt.Sprintf("databricks_cli_%s_%s.zip", osName, arch)
	zipPath := filepath.Join(releasesDir, zipName)

	zipFile, err := os.Create(zipPath)
	require.NoError(t, err)
	defer zipFile.Close()

	zipWriter := zip.NewWriter(zipFile)
	defer zipWriter.Close()

	header, err := zip.FileInfoHeader(execInfo)
	require.NoError(t, err)
	header.Name = "databricks"
	header.Method = zip.Deflate

	writer, err := zipWriter.CreateHeader(header)
	require.NoError(t, err)

	binaryFile, err := os.Open(execPath)
	require.NoError(t, err)
	defer binaryFile.Close()

	_, err = io.Copy(writer, binaryFile)
	require.NoError(t, err)

	t.Logf("Created %s %s release: %s", osName, arch, zipPath)
}

// resolveLatestVersion returns the latest released CLI version (e.g. "0.293.0"),
// using a file-based cache in buildDir valid for 1 hour.
func resolveLatestVersion(t *testing.T, buildDir string) string {
	cachePath := filepath.Join(buildDir, "latest_version.txt")
	if info, err := os.Stat(cachePath); err == nil && time.Since(info.ModTime()) < time.Hour {
		data, err := os.ReadFile(cachePath)
		require.NoError(t, err)
		if version := strings.TrimSpace(string(data)); version != "" {
			return version
		}
	}

	const url = "https://api.github.com/repos/databricks/cli/releases/latest"
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, nil)
	require.NoError(t, err)
	// Unauthenticated requests from shared CI runner IPs hit the GitHub API rate limit.
	if token := os.Getenv("GITHUB_TOKEN"); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode, "failed to fetch %s: %s", url, resp.Status)

	var release struct {
		TagName string `json:"tag_name"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&release))
	version := strings.TrimPrefix(release.TagName, "v")
	require.NotEmpty(t, version, "empty tag_name in GitHub latest release response")

	require.NoError(t, os.WriteFile(cachePath, []byte(version), 0o644))
	return version
}

// DownloadCLI downloads a released CLI binary archive for the given version,
// extracts the executable, and returns its path.
func DownloadCLI(t *testing.T, buildDir, version string) string {
	execPath, err := downloadCLI(buildDir, version)
	require.NoError(t, err)
	return execPath
}

// downloadCLI is the error-returning version of [DownloadCLI], safe to call
// from goroutines other than the test goroutine.
func downloadCLI(buildDir, version string) (string, error) {
	// Prepare target directory for this version
	versionDir := filepath.Join(buildDir, version)
	if err := os.MkdirAll(versionDir, 0o755); err != nil {
		return "", err
	}

	execName := "databricks"
	if runtime.GOOS == "windows" {
		execName += ".exe"
	}
	execPath := filepath.Join(versionDir, execName)

	// If already downloaded, reuse
	if _, err := os.Stat(execPath); err == nil {
		return execPath, nil
	}

	osName := runtime.GOOS
	archName := runtime.GOARCH

	// Compose archive name per release naming scheme
	archiveName := fmt.Sprintf("databricks_cli_%s_%s_%s.zip", version, osName, archName)
	url := fmt.Sprintf("https://github.com/databricks/cli/releases/download/v%s/%s", version, archiveName)
	zipPath := filepath.Join(versionDir, archiveName)

	if err := downloadToFile(url, zipPath); err != nil {
		return "", err
	}
	if err := extractFileFromZip(zipPath, execName, versionDir); err != nil {
		return "", err
	}

	return execPath, nil
}

// downloadToFile downloads contents from url into the given destination path
func downloadToFile(url, destPath string) error {
	if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
		return err
	}
	out, err := os.Create(destPath)
	if err != nil {
		return err
	}
	defer out.Close()

	resp, err := http.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("failed to download %s: %s", url, resp.Status)
	}

	_, err = io.Copy(out, resp.Body)
	return err
}

// extractFileFromZip finds a file by name inside a zip archive and writes it
// into destDir using the file's base name. Returns an error if not found.
func extractFileFromZip(zipPath, fileName, destDir string) error {
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer r.Close()

	targetBase := filepath.Base(fileName)
	destPath := filepath.Join(destDir, targetBase)
	for _, f := range r.File {
		if filepath.Base(f.Name) != targetBase {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		defer rc.Close()

		out, err := os.OpenFile(destPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
		if err != nil {
			return err
		}
		_, err = io.Copy(out, rc)
		_ = out.Close()
		return err
	}
	return fmt.Errorf("file %s not found in archive %s", targetBase, zipPath)
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	info, err := in.Stat()
	if err != nil {
		return err
	}

	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, info.Mode())
	if err != nil {
		return err
	}
	defer out.Close()

	_, err = io.Copy(out, in)
	return err
}

func formatOutput(w io.Writer, err error) {
	if err == nil {
		return
	}
	if exiterr, ok := errors.AsType[*exec.ExitError](err); ok {
		exitCode := exiterr.ExitCode()
		fmt.Fprintf(w, "\nExit code: %d\n", exitCode)
	} else {
		fmt.Fprintf(w, "\nError: %s\n", err)
	}
}

func tryReading(t *testing.T, path string) (string, bool) {
	info, err := os.Stat(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s: %s", path, err)
		}
		return "", false
	}

	if info.Size() > MaxFileSize {
		t.Errorf("%s: ignoring, too large: %d", path, info.Size())
		return "", false
	}

	data, err := os.ReadFile(path)
	if err != nil {
		// already checked ErrNotExist above
		t.Errorf("%s: %s", path, err)
		return "", false
	}

	// Do not check output.txt for UTF8 validity, because 'deploy --debug' logs binary request/responses
	doUTF8Check := filepath.Base(path) != "output.txt"

	if doUTF8Check && !utf8.Valid(data) {
		t.Errorf("%s: not valid utf-8", path)
		return "", false
	}

	return string(data), true
}

func CopyDir(src, dst string, inputs, outputs map[string]bool) error {
	return filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		name := info.Name()

		relPath, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}

		if strings.HasPrefix(relPath, "out") {
			if !info.IsDir() {
				outputs[relPath] = true
			}
			return nil
		} else {
			inputs[relPath] = true
		}

		if _, ok := Scripts[name]; ok {
			return nil
		}

		// test.toml is harness config, not a bundle source; copying it into the test
		// dir would upload it during "bundle deploy" and skew the synced file set.
		if name == internal.ConfigFilename {
			return nil
		}

		destPath := filepath.Join(dst, relPath)

		if info.IsDir() {
			return os.MkdirAll(destPath, info.Mode())
		}

		return copyFile(path, destPath)
	})
}

func ListDir(t *testing.T, src string) []string {
	var files []string
	err := filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			// Do not FailNow here.
			// The output comparison is happening after this call which includes output.txt which
			// includes errors printed by commands which include explanation why a given file cannot be read.
			t.Errorf("Error when listing %s: path=%s: %s", src, path, err)
			return nil
		}

		if info.IsDir() {
			return nil
		}

		relPath, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}

		files = append(files, relPath)
		return nil
	})
	if err != nil {
		t.Errorf("Failed to list %s: %s", src, err)
	}
	return files
}

func getUVDefaultCacheDir(t *testing.T) string {
	// According to uv docs https://docs.astral.sh/uv/concepts/cache/#caching-in-continuous-integration
	// the default cache directory is
	// "A system-appropriate cache directory, e.g., $XDG_CACHE_HOME/uv or $HOME/.cache/uv on Unix and %LOCALAPPDATA%\uv\cache on Windows"
	cacheDir, err := os.UserCacheDir()
	require.NoError(t, err)
	if runtime.GOOS == "windows" {
		return cacheDir + "\\uv\\cache"
	} else {
		return cacheDir + "/uv"
	}
}

// getUVPythonInstallDir returns the directory where uv stores managed Python installations.
// Must be called before HOME is overridden in tests, so that uv resolves the real install path.
func getUVPythonInstallDir(t *testing.T) string {
	cmd := exec.Command("uv", "python", "dir")
	out, err := cmd.Output()
	if err != nil {
		t.Logf("uv python dir failed: %v; falling back to cache-based path", err)
		cacheDir, err2 := os.UserCacheDir()
		require.NoError(t, err2)
		return filepath.Join(cacheDir, "uv", "python_installs")
	}
	return strings.TrimSpace(string(out))
}

func RunCommand(t *testing.T, args []string, dir string, env []string) {
	start := time.Now()
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.CombinedOutput()
	elapsed := time.Since(start)
	t.Logf("%s took %s", args, elapsed)

	require.NoError(t, err, "%s failed: %s\n%s", args, err, out)
	if len(out) > 0 {
		t.Logf("%s output: %s", args, out)
	}
}

type LoggedRequest struct {
	Headers http.Header `json:"headers,omitempty"`
	Method  string      `json:"method"`
	Path    string      `json:"path"`
	Body    any         `json:"body,omitempty"`
	RawBody string      `json:"raw_body,omitempty"`
}

func isTruePtr(value *bool) bool {
	return value != nil && *value
}

func runWithLog(t *testing.T, cmd *exec.Cmd, out *os.File, tail bool, timeout time.Duration) (string, error) {
	r, w := io.Pipe()
	cmd.Stdout = w
	cmd.Stderr = w
	processErrCh := make(chan error, 1)

	cmd.Cancel = func() error {
		processErrCh <- fmt.Errorf("Test script killed due to a timeout (%s)", timeout)
		_ = cmd.Process.Kill()
		_ = w.Close()
		return nil
	}

	start := time.Now()
	err := cmd.Start()
	if err != nil {
		return "", err
	}

	go func() {
		processErrCh <- cmd.Wait()
		_ = w.Close()
	}()

	mostRecentLine := ""

	reader := bufio.NewReader(r)
	for {
		line, err := reader.ReadString('\n')
		if tail {
			msg := strings.TrimRight(line, "\n")
			if len(msg) > 0 {
				logWithDurationSince(t, start, msg)
			}
		}
		if len(line) > 0 {
			mostRecentLine = line
			if strings.HasPrefix(line, TestLogPrefix) {
				// if tail is true, we already logged it above
				if !tail {
					logWithDurationSince(t, start, strings.TrimRight(line, "\n"))
				}
			} else {
				_, err = out.WriteString(line)
				require.NoError(t, err)
			}
		}
		if errors.Is(err, io.EOF) {
			break
		}
		require.NoError(t, err)
	}

	mostRecentLine = strings.TrimRight(mostRecentLine, "\n")
	skipReason := ""
	if strings.HasPrefix(mostRecentLine, "SKIP_TEST") {
		skipReason = mostRecentLine
	}

	return skipReason, <-processErrCh
}

func logWithDurationSince(t *testing.T, start time.Time, msg string) {
	d := time.Since(start)
	t.Logf("%2d.%03d %s", d/time.Second, (d%time.Second)/time.Millisecond, msg)
}

func getCloudEnvBase(cloudEnv string) string {
	switch cloudEnv {
	// no idea why, but
	// aws-prod-ucws sets CLOUD_ENV to "ucws"
	// gcp-prod-ucws sets CLOUD_ENV to "gcp-ucws"
	// azure-prod-ucws sets CLOUD_ENV to "azure"
	case "aws", "ucws":
		return "aws"
	case "azure":
		return "azure"
	case "gcp", "gcp-ucws":
		return "gcp"
	case "":
		return "aws"
	default:
		return "unknown-cloudEnv-" + cloudEnv
	}
}

func getNodeTypeID(cloudEnv string) string {
	base := getCloudEnvBase(cloudEnv)
	switch base {
	case "aws":
		return "i3.xlarge"
	case "azure":
		return "Standard_E4ds_v5"
	case "gcp":
		return "n1-standard-4"
	case "":
		return "i3.xlarge"
	default:
		return "nodetype-" + cloudEnv
	}
}

// buildDatabricksBundlesWheel builds the databricks-bundles wheel and returns the path to the wheel.
func buildDatabricksBundlesWheel(t *testing.T, buildDir string) string {
	// Clean up directory, remove all but the latest wheel
	// Doing this avoids ambiguity if the build command below does not touch any whl files,
	// because it considers it already good. However, we would not know which one it considered good,
	// so we prepare here by keeping only one.
	_ = prepareWheelBuildDirectory(t, buildDir)

	RunCommand(t, []string{"uv", "build", "-q", "--wheel", "--no-index", "--out-dir", buildDir}, "../python", []string{})

	latestWheel := prepareWheelBuildDirectory(t, buildDir)
	if latestWheel == "" {
		// Many tests don't need the wheel, so continue there rather than hard fail
		t.Errorf("databricks-bundles wheel not found in %s", buildDir)
	}

	return latestWheel
}

// Find all possible whl files in 'dir' and clean up all but the one with most recent mtime
// Return that full path to the wheel with most recent mtime (that was not cleaned up)
func prepareWheelBuildDirectory(t *testing.T, dir string) string {
	var wheels []string

	files, err := os.ReadDir(dir)
	require.NoError(t, err)

	var latestWheel string
	var latestTime time.Time

	// First pass: find the latest wheel
	for _, file := range files {
		name := file.Name()
		if strings.HasPrefix(name, "databricks_bundles-") && strings.HasSuffix(name, ".whl") {
			info, err := file.Info()
			require.NoError(t, err)
			name = filepath.Join(dir, name)
			wheels = append(wheels, name)
			if info.ModTime().After(latestTime) {
				latestWheel = name
				latestTime = info.ModTime()
			}
		}
	}

	// Second pass: delete all wheels except the latest
	for _, wheel := range wheels {
		if wheel != latestWheel {
			err := os.Remove(wheel)
			if err == nil {
				t.Logf("Cleaning up %s", wheel)
			} else {
				t.Errorf("Cleaning up %s failed: %s", wheel, err)
			}
		}
	}

	return latestWheel
}

func BuildYamlfmt(t *testing.T) {
	RunCommand(t, []string{"go", "tool", "-modfile=tools/task/go.mod", "task", "build-yamlfmt"}, "..", []string{})
}

// loadScriptReplacements adds the replacements appended to replsPath by the scripts.
// The first offset lines were written by the harness itself and are already in repls.
func loadScriptReplacements(t *testing.T, repls *testdiff.ReplacementsContext, replsPath string, offset int) {
	b, err := os.ReadFile(replsPath)
	require.NoError(t, err)
	lines := strings.Split(string(b), "\n")
	for _, line := range lines[min(offset, len(lines)):] {
		line = strings.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		// Scripts only add literal replacements; regular expressions come from the harness.
		var entry struct {
			Literal string
			New     string
			Order   int
		}
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Errorf("Error parsing %s: %#v: %s", ReplsEnvVar, line, err)
			continue
		}
		if entry.Literal == "" || entry.New == "" {
			t.Errorf("Incomplete entry in %s: %#v", ReplsEnvVar, line)
			continue
		}
		repls.SetWithOrder(entry.Literal, entry.New, entry.Order)
	}
}

type pathFilter struct {
	// contains substrings from the variants other than current.
	// E.g. if EnvVaryOutput is MODE = ["a", "b"] and current test running MODE="a" then
	// notSelected contains ".b." meaning if filename contains that (e.g. out.deploy.b.txt) then we ignore it here.
	notSelected []string
}

// preparePathFilter builds filter based on EnvVaryOutput and current variant env.
func preparePathFilter(config internal.TestConfig, customEnv []string) pathFilter {
	if config.EnvVaryOutput == nil {
		return pathFilter{}
	}
	key := *config.EnvVaryOutput
	vals := config.EnvMatrix[key]
	if len(vals) <= 1 {
		return pathFilter{}
	}
	selected := ""
	for _, kv := range customEnv {
		items := strings.SplitN(kv, "=", 2)
		if len(items) == 2 && items[0] == key {
			selected = items[1]
			break
		}
	}
	if selected == "" {
		return pathFilter{}
	}
	var others []string
	for _, v := range vals {
		if v == selected {
			continue
		}
		others = append(others, "."+v+".")
	}
	return pathFilter{
		notSelected: others,
	}
}

// shouldSkip returns true if the given file belongs to a non-selected variant.
func shouldSkip(filter pathFilter, relPath string) bool {
	for _, infix := range filter.notSelected {
		if strings.Contains(relPath, infix) {
			return true
		}
	}
	return false
}

// Under -inprocess the CLI runs in the test binary, whose standard streams are not
// a terminal, so a script that drives it through ptytest cannot pass there. The
// check is a substring match on the script, so it can over-skip a script that names
// both in a comment; the skip then gives its reason. It does not read script.prepare.
func TestUsesTerminal(t *testing.T) {
	assert.True(t, usesTerminal("trace ptytest --wait-timeout 20s -- $CLI auth login <<'TAPE'\n"))
	assert.False(t, usesTerminal("trace ptytest -- sh -c 'echo ready; exec cat' <<'TAPE'\n"))
	assert.False(t, usesTerminal("trace $CLI auth login --host $DATABRICKS_HOST\n"))
}

// replayDirOf returns the directory ptytest writes its replays of the test's
// terminal runs to, for a person to watch (not compared), and clears the replays
// directly in it, so the files are this run's. Nested tests have their own
// directories below it, so only files are removed. A variant's directory is the
// test's with "~N" appended; no test directory has a "~" in its name, so it cannot
// collide with a sibling test's.
func replayDirOf(t *testing.T, dir string, variant int) string {
	cwd, err := os.Getwd()
	require.NoError(t, err)
	replayDir := filepath.Join(getBuildDirRoot(cwd), "ptytest", dir)
	if variant != 0 {
		replayDir += "~" + strconv.Itoa(variant)
	}
	entries, err := os.ReadDir(replayDir)
	if errors.Is(err, fs.ErrNotExist) {
		return replayDir
	}
	require.NoError(t, err)
	for _, e := range entries {
		if e.Type().IsRegular() && strings.HasSuffix(e.Name(), "replay.svg") {
			require.NoError(t, os.Remove(filepath.Join(replayDir, e.Name())))
		}
	}
	return replayDir
}
