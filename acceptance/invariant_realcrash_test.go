package acceptance_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/databricks/cli/acceptance/bundle/invariant"
	"github.com/databricks/cli/acceptance/internal"
	"github.com/stretchr/testify/require"
)

// TestInvariantRealCrash runs invariant.RealCrash on the variants of crashed_create and
// crashed_update. It spawns a CLI binary per command, so it is not part of TestInvariant and runs
// only when INVARIANT_REALCRASH is set:
//
//	INVARIANT_REALCRASH=<cases per variant>
//	INVARIANT_REALCRASH_SEED=<seed>        the run's seed, random if not set
//	INVARIANT_REALCRASH_CASE=<case seed>   run only this case, with -run naming its variant
//	INVARIANT_REALCRASH_RECORDS=<dir>      where the records go, build/realcrash/<time> if not set
//	INVARIANT_REALCRASH_PARALLEL=<n>       variants run at once, GOMAXPROCS/2 if not set
//
// The binary is -clipath, or built from this checkout.
func TestInvariantRealCrash(t *testing.T) {
	cases := os.Getenv("INVARIANT_REALCRASH")
	if cases == "" {
		t.Skip("set INVARIANT_REALCRASH=<cases per variant> to run")
	}
	require.Empty(t, os.Getenv("CLOUD_ENV"), "the real-crash suites run against the local testserver")
	n, err := strconv.Atoi(cases)
	require.NoError(t, err, "INVARIANT_REALCRASH")
	require.Positive(t, n, "INVARIANT_REALCRASH")
	seed := uint64(time.Now().UnixNano())
	if s := os.Getenv("INVARIANT_REALCRASH_SEED"); s != "" {
		seed, err = strconv.ParseUint(s, 10, 64)
		require.NoError(t, err, "INVARIANT_REALCRASH_SEED")
	}
	var only uint64
	if s := os.Getenv("INVARIANT_REALCRASH_CASE"); s != "" {
		only, err = strconv.ParseUint(s, 10, 64)
		require.NoError(t, err, "INVARIANT_REALCRASH_CASE")
	}
	workers := max(runtime.GOMAXPROCS(0)/2, 1)
	if s := os.Getenv("INVARIANT_REALCRASH_PARALLEL"); s != "" {
		workers, err = strconv.Atoi(s)
		require.NoError(t, err, "INVARIANT_REALCRASH_PARALLEL")
		require.Positive(t, workers, "INVARIANT_REALCRASH_PARALLEL")
	}

	cwd, err := os.Getwd()
	require.NoError(t, err)
	buildDir := getBuildDir(t, cwd, runtime.GOOS, runtime.GOARCH)
	records := os.Getenv("INVARIANT_REALCRASH_RECORDS")
	if records == "" {
		records = filepath.Join(buildDir, "realcrash", time.Now().UTC().Format("20060102-150405"))
	}
	cliPath := invariantCLIPath(t, buildDir)
	if cliPath == "" {
		cliPath = buildRealCrashCLI(t, cwd, buildDir)
	}
	t.Logf("seed %d, binary %s, records in %s", seed, cliPath, records)

	rootCfg, _ := internal.LoadConfig(t, invariantRootDir)
	runner := newInvariantRunner(t, cwd, buildDir, "", loadInvariantDataFiles(t), rootCfg, nil)
	runner.cliPath = cliPath
	if WheelPath != "" {
		runner.wheelPath, err = filepath.Abs(WheelPath)
		require.NoError(t, err)
	}
	log := invariant.NewRealCrashLog(records)
	suites := map[string]invariant.Suite{}

	type queuedVariant struct {
		suite, dir string
		cfg        internal.TestConfig
		envset     []string
	}
	var queue []queuedVariant
	for _, mode := range []string{"create", "update"} {
		suite := "realcrash_" + mode
		suites[suite] = invariant.RealCrash(invariant.RealCrashOptions{Update: mode == "update", Cases: n, Seed: seed, Case: only, Log: log})
		// The crashed suite's matrix and exclusions, so a record names the rule of a known bug.
		dir := invariantRootDir + "/crashed_" + mode
		cfg, _ := internal.LoadConfig(t, dir)
		// A case runs up to ten commands, each a process: the deploy to crash and the v1 deploy run
		// again for each not-killed retry.
		cfg.Timeout += time.Duration(n) * 2 * time.Minute
		for _, envset := range internal.ExpandEnvMatrix(cfg.EnvMatrix, cfg.EnvMatrixExclude, nil) {
			queue = append(queue, queuedVariant{suite: suite, dir: dir, cfg: cfg, envset: envset})
		}
	}
	runner.lookupSuite = func(name string) invariant.Suite { return suites[name] }

	var next atomic.Int64
	var wg sync.WaitGroup
	for range min(workers, len(queue)) {
		wg.Go(func() {
			for {
				i := int(next.Add(1) - 1)
				if i >= len(queue) {
					return
				}
				q := queue[i]
				t.Run(q.suite+"/"+strings.Join(q.envset, "/"), func(t *testing.T) {
					runner.runVariantOnce(t, q.suite, q.dir, q.cfg, q.envset, buildTestEnv(q.cfg.Env, q.envset), nil)
				})
			}
		})
	}
	wg.Wait()
	t.Log(log.Summary())
}

func buildRealCrashCLI(t *testing.T, cwd, buildDir string) string {
	cli := filepath.Join(buildDir, "realcrash", "databricks"+internal.ExeSuffix)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", "build", "-o", cli, ".")
	cmd.Dir = filepath.Dir(cwd)
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "go build:\n%s", out)
	return cli
}
