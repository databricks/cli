// Package selection picks the acceptance tests a branch changed, so a run can cover what a
// PR touches instead of the whole suite. The acceptance harness uses it for
// DATABRICKS_TEST_SELECT_CHANGED; the cmd subpackage exposes the same selection as a
// command, to inspect what a given change would run.
package selection

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/databricks/cli/acceptance/internal"
)

const (
	// EnvVar holds the number of changed tests to select. Unset means no selection.
	EnvVar = "DATABRICKS_TEST_SELECT_CHANGED"

	// EntryPointScript is the file whose presence marks a directory as a test case.
	EntryPointScript = "script"

	// acceptanceDirPrefix is where the test dirs live relative to the repo root, since
	// git reports repo-relative paths while test dirs are named relative to acceptance/.
	acceptanceDirPrefix = "acceptance/"

	invariantConfigsPrefix = acceptanceDirPrefix + "bundle/invariant/configs/"
	invariantDirPrefix     = "bundle/invariant/"
)

// Test is one test the selection picked: a whole test dir, or one variant of it when only
// some of its variants changed.
type Test struct {
	// Dir is the test dir, relative to acceptance/.
	Dir string

	// Filter is the KEY=value the variant is selected by, empty when every variant of the
	// dir runs. Each variant is picked, and scored, on its own: adding one invariant config
	// makes that config's variant new without touching the others.
	Filter string

	// Score is why the test was picked; see the score constants.
	Score int
}

// Name is the test as go test names it, without the variants the selection says nothing
// about (see MatchesFilters).
func (t Test) Name() string {
	if t.Filter == "" {
		return t.Dir
	}
	return t.Dir + "/" + t.Filter
}

// Result is the outcome of a selection.
type Result struct {
	// Selected lists the picked tests, highest score first and alphabetical within a
	// score.
	Selected []Test

	// Dropped counts the changed tests that did not fit Limit.
	Dropped int

	// Limit is the cap this selection was made with.
	Limit int
}

// Tests maps each selected test dir to the variant filters it runs with, the form the
// acceptance harness looks tests up by. A nil slice means every variant of the dir runs.
func (r Result) Tests() map[string][]string {
	tests := make(map[string][]string, len(r.Selected))
	for _, test := range r.Selected {
		if test.Filter == "" {
			tests[test.Dir] = nil
			continue
		}
		if filters, ok := tests[test.Dir]; !ok || filters != nil {
			tests[test.Dir] = append(filters, test.Filter)
		}
	}
	return tests
}

// Keep returns the selection with only the tests whose dir keep accepts, cut to limit, so
// that the limit goes to tests a run doesn't skip. Call it on a selection made without a limit.
func (r Result) Keep(keep func(dir string) bool, limit int) Result {
	var kept []Test
	for _, test := range r.Selected {
		if keep(test.Dir) {
			kept = append(kept, test)
		}
	}
	dropped := r.Dropped + max(len(kept)-limit, 0)
	return Result{Selected: kept[:min(len(kept), limit)], Dropped: dropped, Limit: limit}
}

// Counts says how many tests were selected and how many the limit cut.
func (r Result) Counts() string {
	return fmt.Sprintf("Selected %d changed tests (limit=%d, %d not selected)", len(r.Selected), r.Limit, r.Dropped)
}

// Summary is the whole outcome on one line, for the test log.
func (r Result) Summary() string {
	names := make([]string, 0, len(r.Selected))
	for _, test := range r.Selected {
		names = append(names, test.Name())
	}
	return r.Counts() + ": " + strings.Join(names, " ")
}

// ParseLimit reads the number of tests to select from a raw EnvVar value. An empty value
// yields 0, which means no selection.
func ParseLimit(raw string) (int, error) {
	if raw == "" {
		return 0, nil
	}

	limit, err := strconv.Atoi(raw)
	if err != nil || limit <= 0 {
		return 0, fmt.Errorf("invalid %s=%q, expected a positive integer", EnvVar, raw)
	}

	return limit, nil
}

// MatchesFilters reports whether envset satisfies every KEY=value filter. A filter matches
// unless its key is present in envset with a different value. Filters that share a key are
// alternatives: the environment has one value per key, so requiring each of them separately
// would match nothing, while a selection naming several values of a key (one INPUT_CONFIG
// per changed invariant config) means any of them.
func MatchesFilters(envset, filters []string) bool {
	envMap := make(map[string]string, len(envset))
	for _, kv := range envset {
		key, value, _ := strings.Cut(kv, "=")
		envMap[key] = value
	}

	expected := make(map[string][]string, len(filters))
	for _, filter := range filters {
		key, value, _ := strings.Cut(filter, "=")
		expected[key] = append(expected[key], value)
	}

	for key, values := range expected {
		if actual, ok := envMap[key]; ok && !slices.Contains(values, actual) {
			return false
		}
	}
	return true
}

// Variants returns the env sets dir runs with, read from its materialized config
// (out.test.toml), which already has the excluded matrix values removed. Excludes that name a
// combination of variables are not recorded there, so a returned variant can still be one the
// harness skips.
//
// A dir with no readable materialized config has no matrix, which expands to a single variant
// with no env set, so every filter matches it. That is the conservative answer: it can only
// select more tests, never fewer, and the harness parses the same file strictly when it runs a
// test, so a malformed one is reported there.
//
// TestInvariant materializes no config, so an invariant suite's variants come from the
// test.toml files that apply to it instead, with their exclusions.
func Variants(root, dir string) [][]string {
	if strings.HasPrefix(dir, invariantDirPrefix) {
		matrix, exclude := inheritedEnvMatrix(root, dir)
		return internal.ExpandEnvMatrix(matrix, exclude, nil)
	}

	var config internal.TestConfig

	contents, err := os.ReadFile(filepath.Join(root, dir, internal.MaterializedConfigFile))
	if err == nil {
		_, _ = toml.Decode(string(contents), &config)
	}

	return internal.ExpandEnvMatrix(config.EnvMatrix, nil, nil)
}

// inheritedEnvMatrix returns the EnvMatrix and EnvMatrixExclude that the test.toml files from
// root down to dir give dir. As internal.LoadConfig merges them, a key set closer to dir
// overrides the same key above it. A file that is missing or does not parse adds nothing; the
// harness reports a malformed one when it runs the test.
func inheritedEnvMatrix(root, dir string) (matrix, exclude map[string][]string) {
	matrix, exclude = map[string][]string{}, map[string][]string{}
	parts := strings.Split(dir, "/")
	for depth := 0; depth <= len(parts); depth++ {
		var config internal.TestConfig
		path := filepath.Join(root, filepath.Join(parts[:depth]...), internal.ConfigFilename)
		if _, err := toml.DecodeFile(path, &config); err != nil {
			continue
		}
		maps.Copy(matrix, config.EnvMatrix)
		maps.Copy(exclude, config.EnvMatrixExclude)
	}
	return matrix, exclude
}

// hasVariant reports whether the test dir at root/dir runs a variant matching filter.
func hasVariant(root, dir, filter string) bool {
	for _, envset := range Variants(root, dir) {
		if MatchesFilters(envset, []string{filter}) {
			return true
		}
	}
	return false
}

// FindTestDirs returns every test dir under root, named relative to root with forward
// slashes, sorted.
func FindTestDirs(root string) ([]string, error) {
	var dirs []string

	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || entry.Name() != EntryPointScript {
			return nil
		}
		rel, err := filepath.Rel(root, filepath.Dir(path))
		if err != nil {
			return err
		}
		dirs = append(dirs, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		return nil, err
	}

	slices.Sort(dirs)
	return dirs, nil
}

// FindInvariantDirs returns the invariant suites under root, named relative to root like
// FindTestDirs, sorted. TestInvariant runs them; a suite is a subdir of bundle/invariant with
// its own test.toml, which configs/, data/, fixtures/ and workers/ don't have.
func FindInvariantDirs(root string) ([]string, error) {
	entries, err := os.ReadDir(filepath.Join(root, filepath.FromSlash(invariantDirPrefix)))
	if err != nil {
		return nil, err
	}
	var dirs []string
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		dir := invariantDirPrefix + entry.Name()
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(dir), internal.ConfigFilename)); err == nil {
			dirs = append(dirs, dir)
		}
	}
	return dirs, nil
}

// FromGit selects among testDirs the tests this branch changed, at most limit of them.
//
// --merge-base diffs the working tree against the merge base of HEAD and
// origin/main. This covers committed, staged, and unstaged changes alike —
// the working tree reflects all three. Untracked files (not yet git-added)
// are not visible to git diff and will not be re-enabled until staged or
// committed. The three-dot form origin/main...HEAD only covers committed
// changes and misses unstaged edits, which breaks the "touch a config, run
// the test" local dev workflow (same reason lintdiff.py uses --merge-base).
//
// tools/testmask makes the same comparison to skip the PR cloud run when it has no test to
// run (GetFilesChangedFromMain; the tools module cannot import this package). Keep the two
// in sync.
func FromGit(root string, testDirs map[string]bool, fixtures map[string]internal.Fixture, limit int) (Result, error) {
	out, err := exec.Command("git", "diff", "--name-status", "--merge-base", "-M", "origin/main").Output()
	if err != nil {
		// A failed diff (most commonly a missing origin/main in a shallow CI checkout)
		// must not be silently treated as "nothing changed": that disables change
		// detection and lets newly added tests skip. Every caller (push.yml PR cells,
		// integration runs) fetches origin/main, so the caller should fail loudly.
		if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
			if stderr := strings.TrimSpace(string(exitErr.Stderr)); stderr != "" {
				return Result{}, fmt.Errorf("git diff --merge-base origin/main failed: %w: %s", err, stderr)
			}
		}
		return Result{}, fmt.Errorf("git diff --merge-base origin/main failed: %w", err)
	}

	diff, err := withoutAddedExclusions(root, strings.TrimSpace(string(out)))
	if err != nil {
		return Result{}, err
	}
	return FromDiff(root, diff, testDirs, fixtures, limit), nil
}

// withoutAddedExclusions ignores invariant configs that only disable more variants:
// none of the remaining variants changed, so running the whole directory adds no coverage.
func withoutAddedExclusions(root, diff string) (string, error) {
	lines := strings.Split(diff, "\n")
	var base string
	for i, line := range lines {
		fields := strings.Split(line, "\t")
		if len(fields) != 2 || fields[0] != "M" {
			continue
		}
		path := fields[1]
		if !strings.HasPrefix(path, acceptanceDirPrefix+invariantDirPrefix) || filepath.Base(path) != internal.ConfigFilename {
			continue
		}
		if base == "" {
			out, err := exec.Command("git", "merge-base", "HEAD", "origin/main").CombinedOutput()
			if err != nil {
				return "", fmt.Errorf("finding selection merge base: %w: %s", err, strings.TrimSpace(string(out)))
			}
			base = strings.TrimSpace(string(out))
		}
		before, err := exec.Command("git", "show", base+":"+path).CombinedOutput()
		if err != nil {
			return "", fmt.Errorf("reading %s at %s: %w: %s", path, base, err, strings.TrimSpace(string(before)))
		}
		after, err := os.ReadFile(filepath.Join(root, strings.TrimPrefix(path, acceptanceDirPrefix)))
		if err != nil {
			return "", fmt.Errorf("reading %s: %w", path, err)
		}
		added := addedExclusions(before, after)
		if len(added) == 0 {
			continue
		}
		inherited, err := inheritedExclusions(base, path)
		if err != nil {
			return "", err
		}
		// A new leaf rule can override an inherited rule and re-enable its old variants.
		shadowsInherited := false
		for name := range added {
			if inherited[name] {
				shadowsInherited = true
				break
			}
		}
		if !shadowsInherited {
			lines[i] = ""
		}
	}
	return strings.Join(lines, "\n"), nil
}

// addedExclusions returns the new rules if adding exclusions is the only config change.
func addedExclusions(before, after []byte) map[string][]string {
	var oldConfig, newConfig internal.TestConfig
	if metadata, err := toml.Decode(string(before), &oldConfig); err != nil || len(metadata.Undecoded()) > 0 {
		return nil
	}
	if metadata, err := toml.Decode(string(after), &newConfig); err != nil || len(metadata.Undecoded()) > 0 {
		return nil
	}
	oldRules, newRules := oldConfig.EnvMatrixExclude, newConfig.EnvMatrixExclude
	if len(newRules) <= len(oldRules) {
		return nil
	}
	for name, rule := range oldRules {
		if !reflect.DeepEqual(rule, newRules[name]) {
			return nil
		}
	}
	oldConfig.EnvMatrixExclude, newConfig.EnvMatrixExclude = nil, nil
	if !reflect.DeepEqual(oldConfig, newConfig) {
		return nil
	}
	for name := range oldRules {
		delete(newRules, name)
	}
	return newRules
}

// inheritedExclusions returns the ancestor exclusion rule names at base.
func inheritedExclusions(base, path string) (map[string]bool, error) {
	args := []string{"ls-tree", "-r", "--full-tree", "--name-only", base, "--"}
	for dir := filepath.Dir(filepath.Dir(path)); filepath.ToSlash(dir)+"/" != acceptanceDirPrefix; dir = filepath.Dir(dir) {
		args = append(args, filepath.ToSlash(filepath.Join(dir, internal.ConfigFilename)))
	}
	args = append(args, acceptanceDirPrefix+internal.ConfigFilename)
	out, err := exec.Command("git", args...).CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("listing inherited configs at %s: %w: %s", base, err, strings.TrimSpace(string(out)))
	}
	rules := map[string]bool{}
	for path := range strings.FieldsSeq(string(out)) {
		contents, err := exec.Command("git", "show", base+":"+path).CombinedOutput()
		if err != nil {
			return nil, fmt.Errorf("reading %s at %s: %w: %s", path, base, err, strings.TrimSpace(string(contents)))
		}
		var config internal.TestConfig
		if _, err := toml.Decode(string(contents), &config); err != nil {
			return nil, fmt.Errorf("parsing %s at %s: %w", path, base, err)
		}
		for name := range config.EnvMatrixExclude {
			rules[name] = true
		}
	}
	return rules, nil
}

// testDirForFile maps a repo-relative changed file (e.g. acceptance/bundle/foo/script)
// to its owning test dir relative to acceptance/ (e.g. bundle/foo), or "" if the file
// is outside acceptance/ or not under any known test dir.
func testDirForFile(repoRelPath string, testDirs map[string]bool) string {
	parts := strings.Split(filepath.ToSlash(repoRelPath), "/")
	if len(parts) < 2 || parts[0]+"/" != acceptanceDirPrefix {
		return ""
	}
	// Longest ancestor first so nested tests map to the innermost test dir.
	for depth := len(parts); depth > 1; depth-- {
		candidate := strings.Join(parts[1:depth], "/")
		if testDirs[candidate] {
			return candidate
		}
	}
	return ""
}

// changedDir records how one test dir changed and which of its variants should run.
type changedDir struct {
	// filters holds one record per variant the dir is restricted to. Empty means every
	// variant runs.
	filters []variantFilter

	// allVariants is set by a change to the dir itself, as opposed to a change to an
	// invariant config the dir is generated from. It clears filters and keeps a later
	// config change from narrowing the dir back down to one config.
	allVariants bool

	// newTest is set when the dir's script is new, so the whole test is new. moved is set
	// when the script arrived as an identical rename, so the test only changed location.
	newTest bool
	moved   bool

	// nonRenameChange is set by a change that is not a rename, so a dir that both moved and
	// changed is not scored as a pure move.
	nonRenameChange bool

	// fixture is set when a file the test is made of changed, generated when a file the
	// test produces changed (out*). A dir with only generated changes is one whose golden
	// output was regenerated.
	fixture   bool
	generated bool

	// subscribed is set when a source of a harness fixture the test subscribes to changed
	// (internal.Fixture.Sources): the test runs on what the fixture builds.
	subscribed bool
}

// The cap takes the highest scoring dirs, and the scores add up, so a dir that changed in
// several ways outranks one that changed in a single way. A new test is the most likely to
// be broken, while a dir where nothing but the golden output changed scores lowest: that
// usually follows a change elsewhere in the tree and lands on hundreds of dirs at once,
// which would otherwise fill the quota with tests this branch never edited. A change to a
// fixture also lands on every test that subscribes to it, so those tests rank below the ones
// the branch edited.
const (
	scoreNewTest    = 5
	scoreChange     = 5
	scoreSubscribed = 2
	scoreGenerated  = 1
	scoreMoved      = 1
)

// scoreVariant scores one variant the dir is restricted to, by what selected that variant: a
// change to the dir itself would have dropped the restriction.
func scoreVariant(f variantFilter) int {
	score := 0
	if f.newVariant {
		score += scoreNewTest
	}
	if f.configChanged {
		score += scoreChange
	}
	if f.subscribed {
		score += scoreSubscribed
	}
	return score
}

func (d *changedDir) score() int {
	if d.moved && !d.nonRenameChange {
		// The files of a moved dir all arrive as renames. Moving a test does not change what
		// it does, so those renames do not also count as changes.
		if d.subscribed {
			return scoreMoved + scoreSubscribed
		}
		return scoreMoved
	}

	score := 0
	if d.newTest {
		score += scoreNewTest
	}
	if d.fixture {
		score += scoreChange
	}
	if d.subscribed {
		score += scoreSubscribed
	}
	if d.generated {
		score += scoreGenerated
	}
	if d.moved {
		// A dir that moved and changed is scored for both.
		score += scoreMoved
	}
	return score
}

// variantFilter is one variant of a dir, selected because the invariant config it is
// generated from changed or uses a changed fixture the dir subscribes to.
type variantFilter struct {
	// env is the KEY=value the variant is selected by.
	env string

	// newVariant is set when the config is new, so this variant of the dir is new while its
	// other variants are not.
	newVariant bool

	// configChanged is set when the config changed; subscribed when it uses a changed fixture.
	configChanged bool
	subscribed    bool
}

// changedDirs maps a test dir, relative to acceptance/, to how it changed.
type changedDirs map[string]*changedDir

// addFilter restricts the dir to one more variant, unless a change to the dir itself
// already runs every variant. Repeating a variant (a config and its setup script, or a
// config that also uses a changed fixture) merges the records.
func (d *changedDir) addFilter(add variantFilter) {
	if d.allVariants {
		return
	}
	for i, filter := range d.filters {
		if filter.env == add.env {
			d.filters[i].newVariant = filter.newVariant || add.newVariant
			d.filters[i].configChanged = filter.configChanged || add.configChanged
			d.filters[i].subscribed = filter.subscribed || add.subscribed
			return
		}
	}
	d.filters = append(d.filters, add)
}

func (c changedDirs) get(dir string) *changedDir {
	if d, ok := c[dir]; ok {
		return d
	}
	d := &changedDir{}
	c[dir] = d
	return d
}

// invariantConfigName returns the config a changed file under acceptance/bundle/invariant/
// configs/ belongs to (job.yml.tmpl for both job.yml.tmpl and job.yml.tmpl-init.sh), or ""
// for any other path.
func invariantConfigName(path string) string {
	if !strings.HasPrefix(path, invariantConfigsPrefix) {
		return ""
	}
	name := strings.TrimPrefix(path, invariantConfigsPrefix)
	// A config's setup and teardown scripts belong to the config they are named after.
	name = strings.TrimSuffix(name, "-init.sh")
	name = strings.TrimSuffix(name, "-cleanup.sh")
	if !strings.HasSuffix(name, ".yml.tmpl") {
		return ""
	}
	return name
}

// isGeneratedFile reports whether path is a file the test generates rather than a fixture
// the test is made of. A file counts as generated when its path relative to the test dir
// starts with "out" (output.txt, out.requests.txt, out.test.toml) — the same rule the
// harness uses to split inputs from outputs when it copies a test dir, so a nested file
// such as subdir/outer.py stays a fixture.
func isGeneratedFile(path, dir string) bool {
	return strings.HasPrefix(strings.TrimPrefix(path, acceptanceDirPrefix+dir+"/"), "out")
}

// markChanged records a changed file against its test dir. The dir runs in full, and the file
// counts as a fixture unless it is output the test generates.
func markChanged(dirs changedDirs, dir, path string) *changedDir {
	d := dirs.get(dir)
	// A change to the dir itself runs every variant, so any variant filter it picked up from a
	// config change is dropped and a later one is ignored.
	d.allVariants = true
	d.filters = nil
	if isGeneratedFile(path, dir) {
		d.generated = true
	} else {
		d.fixture = true
	}
	return d
}

// FromDiff selects among testDirs the tests touched by `git diff --name-status` output,
// keeping at most limit of them in the order documented on the score constants. root is the
// acceptance directory, read for the variants each test dir runs and the fixtures it
// subscribes to. fixtures are the harness fixtures by the names test.toml uses.
//
// tools/testmask/cloud.go repeats which files select a test, to skip the PR cloud run when it
// has no test to run. A file that selects a test here must select one there too. Both are
// tested on the cases in testdata/cloud_run.toml; add one for a new rule.
func FromDiff(root, diff string, testDirs map[string]bool, fixtures map[string]internal.Fixture, limit int) Result {
	dirs := changedDirs{}
	changedFixtures := map[string]bool{}
	// Read on the first changed Go file of package invariant (see invariantCodeUsers).
	var codeUsers map[string][]string
	codeUsersLoaded := false

	for line := range strings.SplitSeq(diff, "\n") {
		// A rename line carries both paths ("R100\told\tnew"); the last field is the
		// path that exists now.
		fields := strings.Split(line, "\t")
		if len(fields) < 2 {
			continue
		}
		status := fields[0]
		path := fields[len(fields)-1]

		// Both paths of a rename: a file that left a fixture changed it as well.
		for name, fixture := range fixtures {
			for _, changed := range fields[1:] {
				if isFixtureSource(fixture, changed) {
					changedFixtures[name] = true
				}
			}
		}

		// A rename also changes the dir the file left: it lost an input and may no longer
		// pass. It only counts while that test dir still exists, so moving a whole dir does
		// not select the dir it came from.
		if strings.HasPrefix(status, "R") && len(fields) >= 3 {
			if source := testDirForFile(fields[1], testDirs); source != "" {
				markChanged(dirs, source, fields[1])
			}
		}

		// A changed invariant config re-enables every invariant subdir, but only for the
		// variants generated from that config.
		if configName := invariantConfigName(path); configName != "" {
			filter := "INPUT_CONFIG=" + configName
			for dir := range testDirs {
				if !strings.HasPrefix(dir, invariantDirPrefix) {
					continue
				}
				// A dir that does not run this config would be selected with every
				// variant skipped, spending the limit on a test that runs nothing.
				// A deleted config is gone from every matrix, so this drops it too.
				if !hasVariant(root, dir, filter) {
					continue
				}
				d := dirs.get(dir)
				// The config is the fixture these dirs are generated from. A new config
				// adds one variant of each dir, so only that variant is new; the
				// -init.sh / -cleanup.sh companions of a config change how an existing
				// variant runs.
				isNewConfig := status == "A" && strings.HasSuffix(path, configName)
				d.addFilter(variantFilter{env: filter, newVariant: isNewConfig, configChanged: true})
			}
			continue
		}

		// out.test.toml under the invariant tree regenerates automatically when
		// INPUT_CONFIG changes; ignore it so a regenerated matrix does not unlock all
		// variants of every invariant subdir. The test.toml beside it is hand-written, so
		// it is a fixture like any other.
		// Docs there (DESIGN.md, README.md) run in no suite.
		if strings.HasPrefix(path, acceptanceDirPrefix+invariantDirPrefix) {
			if filepath.Base(path) == internal.MaterializedConfigFile || strings.HasSuffix(path, ".md") {
				continue
			}
		}

		dir := testDirForFile(path, testDirs)
		// The invariant suites share what is beside them under bundle/invariant (data/,
		// fixtures/, workers/, configs/*.go), so a change there changes every suite; a Go
		// file of package invariant changes the suites that reach it (below). The configs are handled above, one variant each. The test.toml above the
		// suites is left out: it lists the configs, and a config added to it is selected by
		// its own change, one variant per suite, instead of every variant of every suite.
		if dir == "" && strings.HasPrefix(path, acceptanceDirPrefix+invariantDirPrefix) && path != acceptanceDirPrefix+invariantDirPrefix+internal.ConfigFilename {
			name, isPackageFile := strings.CutPrefix(path, acceptanceDirPrefix+invariantDirPrefix)
			isPackageFile = isPackageFile && !strings.Contains(name, "/") && strings.HasSuffix(name, ".go")
			// The package's own tests run in go test of the package, not in any suite.
			if isPackageFile && strings.HasSuffix(name, "_test.go") {
				continue
			}
			// A Go file of package invariant changes only the suites that can run its code.
			// When that can't be told (a file deleted, or code that doesn't parse), every suite.
			var only map[string]bool
			if isPackageFile {
				if !codeUsersLoaded {
					codeUsers, _ = invariantCodeUsers(root, invariantSuites(testDirs))
					codeUsersLoaded = true
				}
				if suites, ok := codeUsers[name]; ok {
					only = map[string]bool{}
					for _, suite := range suites {
						only[suite] = true
					}
				}
			}
			for suite := range testDirs {
				if !strings.HasPrefix(suite, invariantDirPrefix) || (only != nil && !only[suite]) {
					continue
				}
				d := markChanged(dirs, suite, path)
				if !strings.HasPrefix(status, "R") {
					d.nonRenameChange = true
				}
			}
			continue
		}
		if dir == "" {
			continue
		}

		d := markChanged(dirs, dir, path)
		if !strings.HasPrefix(status, "R") {
			d.nonRenameChange = true
		}
		// The status of the dir's script says how the dir itself changed.
		if strings.HasSuffix(path, "/script") {
			switch status {
			case "A":
				d.newTest = true
			case "R100":
				// Only an identical rename is a pure move. A rename that also rewrote the
				// script is a change like any other.
				d.moved = true
			}
		}
	}

	if len(changedFixtures) > 0 {
		configs := subscriptions{}
		configsUsing := map[string][]string{}
		for dir := range testDirs {
			for name, enabled := range configs.fixturesOf(root, dir) {
				if !enabled || !changedFixtures[name] {
					continue
				}
				uses := fixtures[name].Uses
				if strings.HasPrefix(dir, invariantDirPrefix) && uses != nil && !scriptsUse(root, dir, uses) {
					// An invariant test that subscribes for its configs runs on what the
					// fixture builds only in the variants generated from those.
					if _, ok := configsUsing[name]; !ok {
						configsUsing[name] = invariantConfigsUsing(root, uses)
					}
					for _, config := range configsUsing[name] {
						filter := "INPUT_CONFIG=" + config
						if hasVariant(root, dir, filter) {
							dirs.get(dir).addFilter(variantFilter{env: filter, subscribed: true})
						}
					}
					continue
				}
				d := dirs.get(dir)
				// The test runs on what the fixture builds, whichever variant it is. The
				// changed configs it was restricted to still count as changes to it.
				for _, filter := range d.filters {
					d.fixture = d.fixture || filter.configChanged
				}
				d.allVariants = true
				d.filters = nil
				d.subscribed = true
			}
		}
	}

	tests := make([]Test, 0, len(dirs))
	for _, dir := range slices.Sorted(maps.Keys(dirs)) {
		d := dirs[dir]
		if len(d.filters) == 0 {
			tests = append(tests, Test{Dir: dir, Score: d.score()})
			continue
		}
		for _, filter := range d.filters {
			tests = append(tests, Test{Dir: dir, Filter: filter.env, Score: scoreVariant(filter)})
		}
	}

	// Highest score first, then by name, so the limit cuts the same set whatever order the
	// diff happens to list the changed files in.
	slices.SortFunc(tests, func(a, b Test) int {
		if byScore := b.Score - a.Score; byScore != 0 {
			return byScore
		}
		return strings.Compare(a.Name(), b.Name())
	})

	dropped := max(len(tests)-limit, 0)
	tests = tests[:len(tests)-dropped]
	return Result{Selected: tests, Dropped: dropped, Limit: limit}
}

// invariantSuites returns the invariant suites among testDirs, sorted.
func invariantSuites(testDirs map[string]bool) []string {
	var suites []string
	for dir := range testDirs {
		if strings.HasPrefix(dir, invariantDirPrefix) {
			suites = append(suites, dir)
		}
	}
	slices.Sort(suites)
	return suites
}

// scriptsUse reports whether the script of the test dir, or a script.prepare or
// script.cleanup the harness runs with it, matches uses.
func scriptsUse(root, dir string, uses *regexp.Regexp) bool {
	if fileMatches(filepath.Join(root, dir, "script"), uses) {
		return true
	}
	for d := dir; ; d = filepath.Dir(d) {
		if fileMatches(filepath.Join(root, d, "script.prepare"), uses) || fileMatches(filepath.Join(root, d, "script.cleanup"), uses) {
			return true
		}
		if d == "." || d == "" {
			return false
		}
	}
}

// invariantConfigsUsing returns the invariant configs whose template or setup and teardown
// scripts match uses.
func invariantConfigsUsing(root string, uses *regexp.Regexp) []string {
	dir := filepath.Join(root, invariantDirPrefix, "configs")
	entries, _ := os.ReadDir(dir)
	var names []string
	for _, entry := range entries {
		name := invariantConfigName(invariantConfigsPrefix + entry.Name())
		if name != "" && !slices.Contains(names, name) && fileMatches(filepath.Join(dir, entry.Name()), uses) {
			names = append(names, name)
		}
	}
	return names
}

func fileMatches(path string, re *regexp.Regexp) bool {
	contents, err := os.ReadFile(path)
	return err == nil && re.Match(contents)
}

// isFixtureSource reports whether the repo-relative path is built from one of the fixture's
// Sources.
func isFixtureSource(fixture internal.Fixture, path string) bool {
	path = filepath.ToSlash(path)
	for _, source := range fixture.Sources {
		if strings.HasPrefix(path, source) && !IsUnbuiltSourceFile(path[len(source):]) {
			return true
		}
	}
	return false
}

// IsUnbuiltSourceFile reports whether a file at path, relative to a fixture's source
// directory, is one the fixture doesn't build: a test, a doc or testdata.
func IsUnbuiltSourceFile(path string) bool {
	return strings.HasSuffix(path, "_test.go") || strings.HasSuffix(path, ".md") ||
		strings.HasPrefix(path, "testdata/") || strings.Contains(path, "/testdata/")
}

// subscriptions caches the Fixtures map of each directory, merged from the test.toml files
// from root down to it, as the harness merges them: a key set closer to the test wins.
type subscriptions map[string]map[string]bool

// fixturesOf returns the fixtures the test dir subscribes to. A test.toml that does not parse
// adds nothing; the harness reports it when it runs the test.
func (s subscriptions) fixturesOf(root, dir string) map[string]bool {
	if merged, ok := s[dir]; ok {
		return merged
	}
	var merged map[string]bool
	if dir == "." || dir == "" {
		merged = map[string]bool{}
	} else {
		merged = maps.Clone(s.fixturesOf(root, filepath.ToSlash(filepath.Dir(dir))))
	}
	var config struct{ Fixtures map[string]bool }
	if _, err := toml.DecodeFile(filepath.Join(root, dir, internal.ConfigFilename), &config); err == nil {
		maps.Copy(merged, config.Fixtures)
	}
	s[dir] = merged
	return merged
}
