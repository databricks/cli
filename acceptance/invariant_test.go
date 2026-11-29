// TestInvariant runs the invariant suites of bundle/invariant: it expands each suite's test.toml
// matrix into variants, selects them like TestAccept and runs them on a shared worker pool.

package acceptance_test

import (
	"flag"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/databricks/cli/libs/testdiff"

	"github.com/databricks/cli/acceptance/bundle/invariant"
	// Each suite registers itself in its package's init.
	_ "github.com/databricks/cli/acceptance/bundle/invariant/auto-migrate"
	// Each config with hooks registers them in its file's init.
	_ "github.com/databricks/cli/acceptance/bundle/invariant/configs"
	_ "github.com/databricks/cli/acceptance/bundle/invariant/continue_293"
	_ "github.com/databricks/cli/acceptance/bundle/invariant/delete_idempotent"
	_ "github.com/databricks/cli/acceptance/bundle/invariant/destroy_idempotent"
	_ "github.com/databricks/cli/acceptance/bundle/invariant/migrate"
	_ "github.com/databricks/cli/acceptance/bundle/invariant/no_drift"
	_ "github.com/databricks/cli/acceptance/bundle/invariant/validate_bitmap"

	"github.com/databricks/cli/acceptance/fixtures/oldcli"
	"github.com/databricks/cli/acceptance/internal"
	"github.com/databricks/cli/bundle/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"
)

const invariantRootDir = invariant.RootDir

// discoverInvariantDirs returns the invariant test directories relative to acceptance/,
// matching the discovery order of TestAccept.
func discoverInvariantDirs(t *testing.T) []string {
	t.Helper()
	dirs, err := selection.FindInvariantDirs(".")
	require.NoError(t, err)
	require.NotEmpty(t, dirs, "no invariant test directories found under %s", invariantRootDir)
	return dirs
}

// expandInvariantVariants returns the exact list of "<dir>/<variant>" names that
// TestInvariant runs for the given cloud setting.
func expandInvariantVariants(t *testing.T, onCloud, liteboxConfigured bool) []string {
	t.Helper()
	var extraVars []string
	if onCloud {
		extraVars = append(extraVars, "CONFIG_Cloud=true")
	}
	slices.Sort(keys)

	for _, key := range keys {
		var covered bool
		var hint string
		switch {
		case strings.HasSuffix(key, ".permissions"):
			group := strings.TrimSuffix(key, ".permissions")
			covered = withPermissions[group]
			hint = "attaches permissions to a " + group + " resource"
		case strings.HasSuffix(key, ".grants"):
			group := strings.TrimSuffix(key, ".grants")
			covered = withGrants[group]
			hint = "attaches grants to a " + group + " resource"
		default:
			covered = present[key]
			hint = "defines a " + key + " resource"
		}

		if LackingInvariantTest[key] {
			assert.False(t, covered,
				"%q is covered by a config in %s; remove it from LackingInvariantTest", key, invariantConfigsDir)
			continue
		}
		assert.True(t, covered,
			"no config in %s %s; add one or allowlist %q", invariantConfigsDir, hint, key)
	}
}

// TestInvariantConfigsListed ensures every template in invariantConfigsDir is run by the
// invariant matrix, and that every matrix entry names an existing template. A template
// missing from the matrix is silently never run.
func TestInvariantConfigsListed(t *testing.T) {
	matrix := internal.DoLoadConfig(t, invariantTestConfig).EnvMatrix["INPUT_CONFIG"]
	listed := make(map[string]bool, len(matrix))
	for _, name := range matrix {
		listed[name] = true
	}

	existing := map[string]bool{}
	for _, name := range invariantConfigNames(t) {
		existing[name] = true

		assert.True(t, listed[name],
			"%q in %s is not in INPUT_CONFIG of %s, so it never runs; add it there",
			name, invariantConfigsDir, invariantTestConfig)
	}

	for _, name := range matrix {
		assert.True(t, existing[name], "INPUT_CONFIG entry %q has no template in %s", name, invariantConfigsDir)
	}
}

// scanInvariantConfigs parses every config in the invariant configs directory and
// returns the set of resource groups present, the groups with at least one resource
// carrying permissions, and the groups with at least one resource carrying grants.
func scanInvariantConfigs(t *testing.T) (present, withPermissions, withGrants map[string]bool) {
	present = map[string]bool{}
	withPermissions = map[string]bool{}
	withGrants = map[string]bool{}

	for _, name := range invariantConfigNames(t) {
		path := filepath.Join(invariantConfigsDir, name)
		contents, err := os.ReadFile(path)
		require.NoError(t, err)

		var doc struct {
			Resources map[string]any `yaml:"resources"`
		}
		require.NoError(t, yaml.Unmarshal(contents, &doc), "failed to parse %s", path)

		// Some configs (e.g. PyDABs) declare resources outside of YAML.
		for groupName, group := range doc.Resources {
			present[groupName] = true

			resources, _ := group.(map[string]any)
			for _, resource := range resources {
				cfg, _ := resource.(map[string]any)
				if _, ok := cfg["permissions"]; ok {
					withPermissions[groupName] = true
				}
				if _, ok := cfg["grants"]; ok {
					withGrants[groupName] = true
				}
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

// TestInvariantVariants checks that every suite dir has a registered suite and every registered
// suite a dir, and that their matrices expand to variants, with the cloud ones a subset of the
// local ones.
func TestInvariantVariants(t *testing.T) {
	assert.Empty(t, unregisteredSuites(discoverInvariantDirs(t), invariant.Names()))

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

// unregisteredSuites returns a problem for each suite dir without a registered suite (its package
// is missing, or not imported above) and each registered suite without a dir.
func unregisteredSuites(dirs, registered []string) []string {
	var problems []string
	names := make([]string, 0, len(dirs))
	for _, dir := range dirs {
		name := strings.TrimPrefix(dir, invariantRootDir+"/")
		names = append(names, name)
		if !slices.Contains(registered, name) {
			problems = append(problems, "no suite registered for "+dir)
		}
	}
	for _, name := range registered {
		if !slices.Contains(names, name) {
			problems = append(problems, fmt.Sprintf("suite %q is registered, but %s/%s is not a suite dir", name, invariantRootDir, name))
		}
	}
	return problems
}

func TestUnregisteredSuites(t *testing.T) {
	dirs := []string{"bundle/invariant/a", "bundle/invariant/b"}
	assert.Empty(t, unregisteredSuites(dirs, []string{"a", "b"}))
	assert.Equal(t, []string{"no suite registered for bundle/invariant/b"}, unregisteredSuites(dirs, []string{"a"}))
	assert.Equal(t, []string{`suite "c" is registered, but bundle/invariant/c is not a suite dir`}, unregisteredSuites(dirs, []string{"a", "b", "c"}))
}

// TestInvariant runs the acceptance/bundle/invariant suite in memory with the CLI
// executed in-process and the fake workspace served via an in-memory http.RoundTripper
// (or against the real workspace when CLOUD_ENV is set). With -clipath or -useversion it
// runs that CLI binary instead, against a loopback server (see invariantCLIPath).
func TestInvariant(t *testing.T) {
	if OnlyOutTestToml {
		t.Skip("Skipping test execution (only regenerating out.test.toml)")
	}
	if RegrMain || RegrRelease {
		t.Skip("TestAccept runs the regression report, for both tests")
	}

	// Select as TestAccept does: under changed-test selection only the changed dirs (and of a dir
	// that changed in some variants, those); under a subset, a random fraction plus the changed.
	invariantDirs := discoverInvariantDirs(t)
	subset := newSubsetSelector(t, testdiff.OverwriteMode, Forcerun)
	changedLimit, err := selection.ParseLimit(os.Getenv(selection.EnvVar))
	require.NoError(t, err)
	selectChanged := changedLimit > 0
	var changed map[string][]string
	var named selection.Named
	if selectChanged || subset.enabled {
		suiteDirs := dirSet(invariantDirs)
		result, err := selection.FromGit(".", suiteDirs, internal.RegisteredFixtures(), math.MaxInt)
		require.NoError(t, err)
		changed = result.Tests()
		subset.changed = changed

		// As in TestAccept, the suites the last commit message names run too.
		namedCloud := ""
		if cloudEnv := os.Getenv("CLOUD_ENV"); cloudEnv != "" {
			namedCloud = getCloudEnvBase(cloudEnv)
		}
		commit, err := selection.FromCommitMessage(".", suiteDirs, namedCloud)
		require.NoError(t, err)
		named = commit.Named
		subset.named = named
		if len(named) > 0 {
			t.Log(commit.Summary())
		}
		for _, warning := range commit.Warnings() {
			t.Log("WARNING: " + warning)
		}
	}
	if selectChanged && len(changed) == 0 && len(named) == 0 {
		t.Skip("No invariant test changed or named in the last commit message (" + selection.EnvVar + ")")
	}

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
	cliPath := invariantCLIPath(t, buildDir)
	wheelPath := ""
	if WheelPath != "" {
		wheelPath, err = filepath.Abs(WheelPath)
		require.NoError(t, err)
	}

	var inMemServer *testserver.Server
	if cliPath == "" {
		// The default GOGC spends a third of the run in GC; 400 keeps peak RSS near 1.2 GB.
		prevGC := debug.SetGCPercent(400)
		t.Cleanup(func() { debug.SetGCPercent(prevGC) })
		if !isCloud {
			inMemServer = internal.NewDefaultInMemoryServer(t, rootCfg.Server, LogRequests)
		}
	}

	runner := newInvariantRunner(t, cwd, buildDir, cloudEnv, dataFiles, rootCfg, inMemServer)
	runner.cliPath = cliPath
	runner.wheelPath = wheelPath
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
		if cliPath == "" {
			prewarmWG.Go(func() { _, _ = runner.getPydabsPool() })
		}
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
		_, dirChanged := changed[dir]
		if selectChanged && !dirChanged && !named.Has(dir) {
			continue
		}
		suiteName := strings.TrimPrefix(dir, invariantRootDir+"/")
		cfg, cfgPath := internal.LoadConfig(t, dir)
		if skipReason := getSkipReason(&cfg, cfgPath, named.Exact(dir), liteboxConfigured); skipReason != "" {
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
			if selectChanged && !isSelectedVariant(changed, named, dir, envset) {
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

// invariantCLIPath returns the CLI binary the suites run, as -clipath or -useversion select it
// for TestAccept, or "" to run the CLI of this checkout in-process. The regression report runs
// TestInvariant with them to compare the suites against other CLI builds.
func invariantCLIPath(t *testing.T, buildDir string) string {
	t.Helper()
	if CLIPath != "" {
		path, err := filepath.Abs(CLIPath)
		require.NoError(t, err)
		return path
	}
	if UseVersion == "" {
		return ""
	}
	version := UseVersion
	if version == "latest" {
		version = resolveLatestVersion(t, buildDir)
	}
	path, err := oldcli.Download(t.Context(), version, filepath.Join(buildDir, "invariant_cli", version))
	require.NoError(t, err)
	return path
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
