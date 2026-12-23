package internal

import (
	"errors"
	"fmt"
	"hash/fnv"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"dario.cat/mergo"
	"github.com/BurntSushi/toml"
	"github.com/databricks/cli/libs/testdiff"
	"github.com/databricks/cli/libs/testserver"
	ignore "github.com/sabhiram/go-gitignore"
	"github.com/stretchr/testify/require"
)

const ConfigFilename = "test.toml"

type TestConfig struct {
	// Place to describe what's wrong with this test. Does not affect how the test is run.
	Badness *string

	// Execution phase for this test. Phase 1 tests run after all phase 0 tests complete,
	// which is useful when a test depends on the output of another tests.
	// Some tests run diff against sister test output to highlight the differences.
	// Some tests summarize output of many child tests.
	Phase int `inherit:"false"`

	// Which OSes the test is enabled on. Each string is compared against runtime.GOOS.
	// If absent, default to true.
	GOOS map[string]bool

	// Every test runs locally against the fake server in libs/testserver. None of the
	// three cloud fields that follow can prevent that: they are only consulted when
	// CLOUD_ENV is set (an additional run against a real workspace) and can only
	// subtract from that run. What skips a test locally is a different set entirely:
	// GOOS, RunsOnDbr, DATABRICKS_TEST_SELECT_CHANGED.

	// Which Clouds the test is enabled on. Allowed values: "aws", "azure", "gcp".
	// If absent, default to true.
	// Only checked if CLOUD_ENV is not empty.
	CloudEnvs map[string]bool

	// If true, ALSO run this test against a real workspace when cloud env is configured.
	// Does not affect the local run, which happens either way.
	Cloud *bool

	// Only meaningful alongside Cloud=true: the cloud run is skipped when -short is passed.
	// This also sets -tail when -v is passed. It does not enable the cloud run on its own.
	CloudSlow *bool

	// If false, skip this test when Litebox serves DMS and the workspace API.
	// Unlike Cloud, an unset value means the test runs.
	Litebox *bool

	// If set, current user will be set to a service principal-like UUID instead of email (default is false)
	IsServicePrincipal *bool

	// List of additional replacements to apply on this test.
	// Old is a regexp, New is a replacement expression.
	Repls []testdiff.Replacement

	// List of server stubs to load. Example configuration:
	//
	// [[Server]]
	// Pattern = "POST /api/2.2/jobs/create"
	// Response.Body = '''
	// {
	// 	"job_id": 1111
	// }
	// '''
	Server []ServerStub

	// Record the requests made to the server and write them as output to
	// out.requests.txt
	RecordRequests *bool

	// Fault mode (-faultcount, see request_fault.go) reruns the test with one request failed.
	// Set to false for a test that can't pass that way, e.g. one that pins the exact sequence of
	// requests, or drives a released CLI whose retries this repo can't fix. Tests that kill or
	// fail requests themselves (kill_after.py, fault.py, hook.py) are left out without it.
	FaultInjection *bool

	// Request keys or patterns ("GET /api/2.0/bundle/enrollments:check", "*" within a path
	// segment, "**" across segments) that fault mode never fails, e.g. a request whose failure
	// is a known and accepted gap. An entry can end with a kind or a pattern of kinds
	// ("POST /api/2.2/jobs/runs/submit *-after") to skip only those. An entry without a query
	// covers the request with any query. Inherited from parent test.toml files.
	FaultSkip []string

	// If true, local runs route the CLI through the recording proxy (libs/testproxy)
	// instead of straight to the testserver, matching the cloud topology.
	Proxy *bool

	// List of request headers to include when recording requests.
	IncludeRequestHeaders []string

	// Map of name -> regexp. Each run of consecutive output lines matching one of the
	// regexps is sorted before comparison. Use for output whose line order is not
	// deterministic, e.g. "bundle deploy" reporting resources as they are applied in
	// parallel. Entries are keyed by name so an inner test.toml can replace an
	// inherited pattern by reusing its name, or switch it off via SortLinesOn.
	SortLines map[string]string

	// Map of SortLines name -> whether to apply it. If a name is not listed, defaults
	// to true; set it to false to drop an inherited pattern for this test.
	SortLinesOn map[string]bool

	// Map of name -> regexp. Output lines matching an enabled regexp are removed from the
	// compared output and written to the test log instead. Use for lines that depend on
	// timing or fault injection, e.g. retry warnings. Entries are keyed by name so an inner
	// test.toml can replace an inherited pattern by reusing its name, or disable it by
	// setting it to "".
	SuppressLines map[string]string

	// List of gitignore patterns to ignore when checking output files
	Ignore []string

	CompiledIgnoreObject *ignore.GitIgnore

	// Environment variables
	// If the same variable is defined both in Env and EnvMatrix, the one in EnvMatrix takes precedence
	// regardless of which config file it is defined in.
	// Note, keys are sorted alphabetically rather in order they are defined. This matter when one key reference another (same for EnvMatrix).
	Env map[string]string

	// Environment variables matrix.
	// For each key you can specify zero, one or more values.
	// If you specify zero, the key is omitted, as if it was not defined at all.
	// Otherwise, for each value, you will get a new test with that environment variable
	// set to that value (and replacement configured to match the value).
	// If there are multiple variables defined, all combinations of tests are created,
	// similar to github actions matrix strategy.
	EnvMatrix map[string][]string

	// Environment variables matrix exclusion list.
	// Exclude certain configuration from the grid generated by EnvMatrix.
	// The key is arbitrary string and the value is a list of KEY=value pairs to exclude: a
	// combination is excluded when it has, for every KEY in the list, one of the values listed for it.
	// A value may be a path.Match pattern, where "*" doesn't match "/".
	// For example:
	//   EnvMatrixExclude.nodmsplan = ["READPLAN=1", "DMS=true"]
	//   EnvMatrixExclude.jobs = ["INPUT_CONFIG=job.yml.tmpl", "INPUT_CONFIG=job_with_task.yml.tmpl"]
	//   EnvMatrixExclude.apps = ["INPUT_CONFIG=app*.yml.tmpl"]
	// Special pseudo-var CONFIG_Cloud=true is available for excluding combinations on cloud runs.
	// A TestInvariant suite can also exclude its own subtests: a rule with SUBTEST=<subtest name>
	// values never excludes a whole variant, only the subtests it names (invariant.Variant.ExcludedBy).
	EnvMatrixExclude map[string][]string

	// List of keys for which to do string replacement value -> [KEY]. If not set, defaults to true.
	EnvRepl map[string]bool

	// Name of EnvMatrix key that determines variant-specific output file names.
	// If set and present in EnvMatrix, update mode will run all variants for this key,
	// and comparison will only consider files containing the current variant value.
	EnvVaryOutput *string

	// Maximum amount of time the test is allowed to run, will be killed after that.
	Timeout time.Duration

	// On windows/local run, max(Timeout, TimeoutWindows) is used for timeout
	TimeoutWindows time.Duration

	// For cloud tests, max(Timeout, TimeoutCloud) is used for timeout
	// For cloud+windows tests, max(Timeout, TimeoutWindows, TimeoutCloud) is used for timeout
	TimeoutCloud time.Duration

	// On CI, we want to increase timeout, to account for slower environment
	TimeoutCIMultiplier float64

	// Whether this test runs on DBR (-workspace-tmp-dir). Cloud runs on DBR are opt-in
	// (true); local runs on DBR are opt-out (false).
	RunsOnDbr *bool

	// Fixtures this test needs, by the names the packages in acceptance/fixtures register.
	// Each fixture runs before the tests that need it, once per run (see
	// acceptance/fixtures/README.md). Set a name to false to drop an inherited fixture.
	Fixtures map[string]bool

	// In the local run, the test server runs job tasks as Databricks compute does: without
	// DATABRICKS_* credentials, with DATABRICKS_RUNTIME_VERSION set and the run's credential
	// at /Workspace/.proc/self. It runs them under bubblewrap (bwrap), so the test must be
	// Linux only (GOOS) and bwrap must be on PATH. See testserver.Server.JobTaskRuntime.
	JobTaskRuntime *bool
}

type ServerStub struct {
	// The HTTP method and path to match. Examples:
	// 1. /api/2.0/clusters/list (matches all methods)
	// 2. GET /api/2.0/clusters/list
	Pattern string

	// The response body to return.
	Response testserver.Response

	// Artificial delay to simulate slow responses.
	// Configure as "1ms", "2s", "3m", etc.
	// See [time.ParseDuration] for details.
	Delay time.Duration
}

// FindConfigs finds all the config relevant for this test,
// ordered from the most outermost (at acceptance/) to current test directory (identified by dir).
// Argument dir must be a relative path from the root of acceptance tests (<project_root>/acceptance/).
func FindConfigs(t *testing.T, dir string) []string {
	var configs []string
	for {
		path := filepath.Join(dir, ConfigFilename)
		_, err := os.Stat(path)

		if err == nil {
			configs = append(configs, path)
		}

		if dir == "" || dir == "." {
			break
		}

		dir = filepath.Dir(dir)

		if err == nil || errors.Is(err, fs.ErrNotExist) {
			continue
		}

		t.Fatalf("Error while reading %s: %s", path, err)
	}

	slices.Reverse(configs)
	return configs
}

// LoadConfig loads the config file. Non-leaf configs are cached.
func LoadConfig(t *testing.T, dir string) (TestConfig, string) {
	configs := FindConfigs(t, dir)

	if len(configs) == 0 {
		return TestConfig{}, "(no config)"
	}

	result := DoLoadConfig(t, configs[0])
	leafConfigPath := filepath.Join(dir, ConfigFilename)
	leafConfig := TestConfig{}
	hasLeafConfig := configs[0] == leafConfigPath
	if hasLeafConfig {
		leafConfig = result
	}

	for _, cfgName := range configs[1:] {
		cfg := DoLoadConfig(t, cfgName)
		if cfgName == leafConfigPath {
			leafConfig = cfg
			hasLeafConfig = true
		}
		err := mergo.Merge(
			&result,
			cfg,
			mergo.WithOverride,
			mergo.WithoutDereference,
			mergo.WithAppendSlice,
			mergo.WithTransformers(mapTransformer{}),
		)
		if err != nil {
			t.Fatalf("Error during config merge: %s: %s", cfgName, err)
		}
	}

	restoreNonInheritable(&result, leafConfig, hasLeafConfig)

	// Always ignore .cache directory (used by local cache)
	result.Ignore = append(result.Ignore, ".cache")
	result.CompiledIgnoreObject = ignore.CompileIgnoreLines(result.Ignore...)

	// Validate incompatible configuration combinations
	configDesc := filepath.ToSlash(strings.Join(configs, ", "))
	validateConfig(t, result, configDesc)

	return result, configDesc
}

// validateConfig checks for incompatible configuration combinations.
func validateConfig(t *testing.T, config TestConfig, configPath string) {
	// RunsOnDbr and RecordRequests are incompatible because serverless does not
	// allow access to localhost ports, which the test proxy server requires.
	if isTruePtr(config.RunsOnDbr) && isTruePtr(config.RecordRequests) {
		t.Fatalf("Invalid config %s: RunsOnDbr and RecordRequests cannot both be true. "+
			"Serverless does not allow access to localhost ports, which the test proxy server requires.", configPath)
	}

	// bubblewrap, which JobTaskRuntime runs job tasks under, exists only on Linux.
	if isTruePtr(config.JobTaskRuntime) {
		for _, goos := range []string{"darwin", "windows"} {
			if enabled, ok := config.GOOS[goos]; !ok || enabled {
				t.Fatalf("Invalid config %s: JobTaskRuntime needs GOOS.%s = false", configPath, goos)
			}
		}
	}

	// Reject Ignore patterns that target out* files, since those are generated
	// output files and must never be ignored.
	for _, pattern := range config.Ignore {
		name := strings.TrimLeft(pattern, "!/")
		if strings.HasPrefix(name, "out") {
			t.Fatalf("Invalid config %s: Ignore pattern %q targets output files (out*). "+
				"Output files must not be ignored.", configPath, pattern)
		}
	}

	if err := checkExcludePatterns(config.EnvMatrixExclude); err != nil {
		t.Fatalf("Invalid config %s: %s", configPath, err)
	}
}

// checkExcludePatterns rejects a bad pattern, which would match nothing and so turn its rule off.
func checkExcludePatterns(exclude map[string][]string) error {
	for _, name := range slices.Sorted(maps.Keys(exclude)) {
		for _, pair := range exclude[name] {
			if _, err := path.Match(pair, ""); err != nil {
				return fmt.Errorf("EnvMatrixExclude.%s: bad pattern %q: %w", name, pair, err)
			}
		}
	}
	return nil
}

func DoLoadConfig(t *testing.T, path string) TestConfig {
	bytes, err := os.ReadFile(path)
	require.NoError(t, err, "Failed to read test config %s: %s", path, err)

	var config TestConfig
	meta, err := toml.Decode(string(bytes), &config)
	require.NoError(t, err, "Failed to parse config %s", path)

	if len(meta.Keys()) == 0 {
		t.Fatalf("test.toml has no settings (delete it instead of leaving it empty): %s", path)
	}

	keys := meta.Undecoded()
	for ind, key := range keys {
		t.Errorf("Undecoded key in %s[%d]: %#v", path, ind, key)
	}

	return config
}

// restoreNonInheritable resets fields tagged with `inherit:"false"` to their leaf config values.
// If there is no leaf config, those fields are reset to their zero value.
func restoreNonInheritable(result *TestConfig, leafConfig TestConfig, hasLeafConfig bool) {
	typ := reflect.TypeFor[TestConfig]()
	val := reflect.ValueOf(result).Elem()
	leafVal := reflect.ValueOf(leafConfig)
	for i := range typ.NumField() {
		field := typ.Field(i)
		if field.Tag.Get("inherit") == "false" {
			if hasLeafConfig {
				val.Field(i).Set(leafVal.Field(i))
			} else {
				val.Field(i).SetZero()
			}
		}
	}
}

// mapTransformer is a mergo transformer that merges two maps
// by overriding values in the destination map with values from the source map.
//
// In our case, source map is located in test directory, and destination map is located
// in a parent directory.
type mapTransformer struct{}

func (t mapTransformer) Transformer(typ reflect.Type) func(dst, src reflect.Value) error {
	if typ.Kind() == reflect.Map {
		return func(dst, src reflect.Value) error {
			if dst.IsNil() {
				dst.Set(reflect.MakeMap(typ))
			}

			return mergo.Merge(dst.Addr().Interface(), src.Interface(), mergo.WithOverride)
		}
	}

	return nil
}

// This function takes EnvMatrix and expands into a slice of environment configurations.
// Each environment configuration is a slice of env vars in standard Golang format.
// For example,
//
//	input: {"KEY": ["A", "B"], "OTHER": ["VALUE"]}
//
// output: [["KEY=A", "OTHER=VALUE"], ["KEY=B", "OTHER=VALUE"]]
//
// If any entries is an empty list, that variable is dropped from the matrix before processing.
// The exclude parameter specifies combinations to exclude from the result.
// The extraVars parameter specifies additional env vars to include for exclusion matching only;
// they are stripped from the final result.
func ExpandEnvMatrix(matrix, exclude map[string][]string, extraVars []string) [][]string {
	result := [][]string{{}}

	if len(matrix) == 0 {
		return result
	}

	// Filter out keys with empty value slices
	filteredMatrix := make(map[string][]string)
	for key, values := range matrix {
		if len(values) > 0 {
			filteredMatrix[key] = values
		}
	}

	if len(filteredMatrix) == 0 {
		return result
	}

	keys := slices.Sorted(maps.Keys(filteredMatrix))

	// Build an expansion of all combinations.
	// At each step we look at a given key and append each possible value to each
	// possible result accumulated up to this point.

	for _, key := range keys {
		values := filteredMatrix[key]
		var newResult [][]string

		for _, env := range result {
			for _, value := range values {
				newEnv := make([]string, len(env)+1)
				copy(newEnv, env)
				newEnv[len(env)] = key + "=" + value
				newResult = append(newResult, newEnv)
			}
		}

		result = newResult
	}

	// Add extraVars to each envset for exclusion matching
	if len(extraVars) > 0 {
		for i := range result {
			result[i] = append(result[i], extraVars...)
		}
	}

	// Filter out excluded combinations
	if len(exclude) > 0 {
		result = filterExcludedEnvSets(result, exclude)
	}

	// Strip extraVars from the final result
	if len(extraVars) > 0 {
		extraSet := make(map[string]bool, len(extraVars))
		for _, v := range extraVars {
			extraSet[v] = true
		}
		for i, envset := range result {
			filtered := envset[:0]
			for _, kv := range envset {
				if !extraSet[kv] {
					filtered = append(filtered, kv)
				}
			}
			result[i] = filtered
		}
	}

	return result
}

// filterExcludedEnvSets removes environment sets that match exclusion rules.
// An environment set is excluded if it matches any exclusion rule (see matchesExclusionRule).
func filterExcludedEnvSets(envSets [][]string, exclude map[string][]string) [][]string {
	var filtered [][]string

	for _, envSet := range envSets {
		excluded := false

		// Check each exclusion rule
		for _, excludeRule := range exclude {
			if matchesExclusionRule(envSet, excludeRule) {
				excluded = true
				break
			}
		}

		if !excluded {
			filtered = append(filtered, envSet)
		}
	}

	return filtered
}

// SubsetExpanded selects one variant from an already-expanded and exclusion-filtered
// list, using consistent hashing on testDir.
func SubsetExpanded(expanded [][]string, testDir string) [][]string {
	if len(expanded) <= 1 {
		return expanded
	}
	h := fnv.New64a()
	h.Write([]byte(testDir))
	return [][]string{expanded[h.Sum64()%uint64(len(expanded))]}
}

// ExclusionRule returns the name of the first rule of exclude, by name, that excludes envSet,
// or "" if none does.
func ExclusionRule(envSet []string, exclude map[string][]string) string {
	for _, name := range slices.Sorted(maps.Keys(exclude)) {
		if matchesExclusionRule(envSet, exclude[name]) {
			return name
		}
	}
	return ""
}

// matchesExclusionRule returns true if envSet contains, for every KEY in excludeRule, one of the
// KEY=value pairs excludeRule lists for it. A listed pair may be a path.Match pattern.
func matchesExclusionRule(envSet, excludeRule []string) bool {
	matched := map[string]bool{}
	for _, excludePair := range excludeRule {
		key, _, _ := strings.Cut(excludePair, "=")
		matched[key] = matched[key] || slices.ContainsFunc(envSet, func(pair string) bool {
			ok, _ := path.Match(excludePair, pair)
			return ok
		})
	}
	for _, ok := range matched {
		if !ok {
			return false
		}
	}
	return true
}
