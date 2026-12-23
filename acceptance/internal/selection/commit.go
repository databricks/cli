package selection

import (
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"slices"
	"strings"
)

// commitClouds are the prefixes a commit message line can name tests with. "cloud" names a
// test for every cloud; the others name it for that cloud only. tools/testmask/commit.go
// repeats this list (the tools module cannot import this package); keep the two in sync.
var commitClouds = []string{"aws", "azure", "gcp", "cloud"}

// commitLineRe matches a "<cloud>: <test names>" line once surrounding whitespace is trimmed.
var commitLineRe = regexp.MustCompile(`^(` + strings.Join(commitClouds, "|") + `):(.*)$`)

// githubMergeRe matches the message of the merge commit GitHub creates for refs/pull/N/merge,
// which is what pull_request CI checks out: "Merge <head sha> into <base sha>".
var githubMergeRe = regexp.MustCompile(`^Merge ([0-9a-f]{40}) into [0-9a-f]{40}$`)

// The go tests that run the acceptance dirs. Commit message names are full go test names, so
// they start with one of these. TestInvariant runs the invariant suites, each by the name of
// its dir under bundle/invariant; TestAccept runs every other test dir, by its path.
const (
	testAcceptName    = "TestAccept"
	testInvariantName = "TestInvariant"
)

// TestName returns the go test name that runs the test dir dir.
func TestName(dir string) string {
	if suite, ok := strings.CutPrefix(dir, invariantDirPrefix); ok {
		return testInvariantName + "/" + suite
	}
	return testAcceptName + "/" + dir
}

// invariantRoot is the dir of the invariant suites, bundle/invariant.
var invariantRoot = strings.TrimSuffix(invariantDirPrefix, "/")

// namePath returns the path under acceptance/ that a go test name stands for, the inverse of
// TestName: "" for a bare TestAccept (every test), bundle/invariant for a bare TestInvariant.
// invariant is set for a TestInvariant name, which selects only the suites, as a TestAccept
// name selects only the other dirs. ok is false for a name of any other go test.
func namePath(name string) (path string, invariant, ok bool) {
	for _, suite := range []struct{ name, root string }{{testAcceptName, ""}, {testInvariantName, invariantRoot}} {
		rest, ok := strings.CutPrefix(name, suite.name)
		if !ok || (rest != "" && !strings.HasPrefix(rest, "/")) {
			continue
		}
		rest = strings.Trim(rest, "/")
		invariant := suite.name == testInvariantName
		switch {
		case suite.root == "":
			return rest, invariant, true
		case rest == "":
			return suite.root, invariant, true
		default:
			return suite.root + "/" + rest, invariant, true
		}
	}
	return "", false, false
}

// RenamedInvariantName returns the name to use instead of name if name is one the invariant
// suites had when TestAccept ran them: TestAccept/bundle/invariant/no_drift is now
// TestInvariant/no_drift. Such a name selects nothing.
func RenamedInvariantName(name string) (string, bool) {
	rest, ok := strings.CutPrefix(name, testAcceptName+"/"+invariantRoot)
	if !ok || (rest != "" && !strings.HasPrefix(rest, "/")) {
		return "", false
	}
	return testInvariantName + rest, true
}

// CommitName is one test name from a commit message line, with the cloud it was named for.
type CommitName struct {
	// Cloud is one of commitClouds.
	Cloud string

	// Name is the test name as written, e.g. TestAccept/bundle/resources/jobs.
	Name string
}

// ParseCommitMessage returns the test names on the "<cloud>: <names>" lines of msg. A line may
// list several whitespace-separated names. Lines with any other prefix are ignored. A line with
// a cloud prefix and a word that is not a go test name is returned as rejected instead: "aws:
// fix flaky TestAccept retries" is prose, and taking its bare TestAccept as a name would run
// the whole suite, but "aws: `TestAccept/x`" is a request that must not be dropped silently.
func ParseCommitMessage(msg string) (names []CommitName, rejected []string) {
	for line := range strings.SplitSeq(msg, "\n") {
		line = strings.TrimSpace(line)
		m := commitLineRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		words := strings.Fields(m[2])
		if len(words) == 0 {
			continue
		}
		if slices.ContainsFunc(words, func(word string) bool { return !strings.HasPrefix(word, "Test") }) {
			rejected = append(rejected, line)
			continue
		}
		for _, name := range words {
			names = append(names, CommitName{Cloud: m[1], Name: name})
		}
	}
	return names, rejected
}

// NamesForCloud returns the names that apply to cloud (an aws/azure/gcp base cloud name), or
// every name when cloud is empty, which is a local run: there a test named for any cloud is
// also selected locally.
func NamesForCloud(names []CommitName, cloud string) []string {
	var out []string
	for _, n := range names {
		if cloud == "" || n.Cloud == "cloud" || n.Cloud == cloud {
			if !slices.Contains(out, n.Name) {
				out = append(out, n.Name)
			}
		}
	}
	return out
}

// Named maps a test dir to how the names in a commit message selected it.
type Named map[string]*NamedDir

// NamedDir records the names that selected one test dir.
type NamedDir struct {
	// Filters holds the variant filters of each name that selected the dir. A nil entry means
	// a name selected every variant of the dir. Names are kept apart because each one's
	// filters must all hold together, while the names themselves are alternatives.
	Filters [][]string

	// Exact is set when a name is the dir itself or one of its variants, as opposed to a
	// path above it (or a bare TestAccept) that selects a whole subtree.
	Exact bool
}

// Has reports whether any name selected dir.
func (n Named) Has(dir string) bool {
	_, ok := n[dir]
	return ok
}

// Exact reports whether a name is dir itself or one of its variants. Only such names lift
// CloudSlow: a name like "cloud: TestAccept/bundle" asks for a subtree, not for its slowest
// tests, which -short keeps out of the PR run's time budget.
func (n Named) Exact(dir string) bool {
	d, ok := n[dir]
	return ok && d.Exact
}

// Matches reports whether a name selected the variant envset of dir.
func (n Named) Matches(dir string, envset []string) bool {
	d, ok := n[dir]
	if !ok {
		return false
	}
	for _, filters := range d.Filters {
		if filters == nil || MatchesFilters(envset, filters) {
			return true
		}
	}
	return false
}

// add records that a name selected dir with filters, nil for every variant. exact is set
// when the name is dir or one of its variants.
func (n Named) add(dir string, filters []string, exact bool) {
	d, ok := n[dir]
	if !ok {
		d = &NamedDir{}
		n[dir] = d
	}
	d.Filters = append(d.Filters, filters)
	d.Exact = d.Exact || exact
}

// ResolveNames maps go test names to the test dirs they select, and returns the names that
// selected nothing. A name selects:
//   - "TestAccept": every test;
//   - "TestAccept/<path>": every test dir that is <path> or under <path>/, with all variants;
//   - "TestAccept/<dir>/<KEY=value>[/<KEY=value>...]": the variants of test dir <dir> that
//     have those values, i.e. a variant subtest name as go test prints it. root is the
//     acceptance directory, read for the variants each dir runs, so a misspelled key or value
//     is reported rather than selecting every variant or none;
//   - "TestInvariant", "TestInvariant/<suite>" and their variants: the same for the invariant
//     suites, as TestName names them. A TestAccept name selects none of them.
func ResolveNames(root string, names []string, testDirs map[string]bool) (Named, []string) {
	named := Named{}
	var unmatched []string
	for _, name := range names {
		if !resolveName(root, name, testDirs, named) {
			unmatched = append(unmatched, name)
		}
	}
	return named, unmatched
}

func resolveName(root, name string, testDirs map[string]bool, named Named) bool {
	rest, invariant, ok := namePath(name)
	if !ok {
		return false
	}
	found := false
	for dir := range testDirs {
		if !runsDir(testDirs, dir, invariant) {
			continue
		}
		if rest == "" || dir == rest || strings.HasPrefix(dir, rest+"/") {
			named.add(dir, nil, rest != "" && dir == rest)
			found = true
		}
	}
	if found {
		return true
	}

	// The longest test dir the name starts with, followed by the variant.
	for i := strings.LastIndex(rest, "/"); i > 0; i = strings.LastIndex(rest[:i], "/") {
		dir := rest[:i]
		if !runsDir(testDirs, dir, invariant) {
			continue
		}
		filters := strings.Split(rest[i+1:], "/")
		if !slices.ContainsFunc(Variants(root, dir), func(envset []string) bool { return hasAll(envset, filters) }) {
			return false
		}
		named.add(dir, filters, true)
		return true
	}
	return false
}

// runsDir reports whether dir is in testDirs and run by TestInvariant if invariant is set, by
// TestAccept if not.
func runsDir(testDirs map[string]bool, dir string, invariant bool) bool {
	return testDirs[dir] && strings.HasPrefix(dir, invariantDirPrefix) == invariant
}

// hasAll reports whether every KEY=value filter is literally in envset. Unlike MatchesFilters,
// a key the envset lacks does not match, so a misspelled key selects nothing.
func hasAll(envset, filters []string) bool {
	for _, filter := range filters {
		if !slices.Contains(envset, filter) {
			return false
		}
	}
	return true
}

// LastCommitMessage returns the message of the commit at HEAD. On the merge commit GitHub
// creates for a pull request, it returns the message of the pull request's head commit
// instead, which is the last commit its author pushed.
func LastCommitMessage() (string, error) {
	msg, err := commitMessage("HEAD")
	if err != nil {
		return "", err
	}
	if m := githubMergeRe.FindStringSubmatch(strings.TrimSpace(msg)); m != nil {
		return commitMessage(m[1])
	}
	return msg, nil
}

func commitMessage(rev string) (string, error) {
	out, err := exec.Command("git", "log", "-1", "--format=%B", rev).Output()
	if err != nil {
		if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
			return "", fmt.Errorf("git log -1 %s failed: %w: %s", rev, err, strings.TrimSpace(string(exitErr.Stderr)))
		}
		return "", fmt.Errorf("git log -1 %s failed: %w", rev, err)
	}
	return string(out), nil
}

// CommitSelection is what the last commit message selects for one run.
type CommitSelection struct {
	// Named holds the selected test dirs.
	Named Named

	// Matched lists the names that selected a test, Unmatched the ones that selected none.
	Matched   []string
	Unmatched []string

	// Renamed lists the old names of invariant suites (RenamedInvariantName), which select
	// nothing either but have a name to use instead.
	Renamed []string

	// Rejected lists the lines with a cloud prefix that were not read as test names (see
	// ParseCommitMessage).
	Rejected []string

	// Where is the cloud the selection is for, or "local".
	Where string
}

// Summary is the selection on one line, for the test log.
func (c CommitSelection) Summary() string {
	return fmt.Sprintf("Selected %d test dirs named in the last commit message (%s): %s", len(c.Named), c.Where, strings.Join(c.Matched, " "))
}

// Warnings returns one line per name that selected nothing and per rejected line, so a
// request that is not honored is visible in the test log.
func (c CommitSelection) Warnings() []string {
	var warnings []string
	for _, name := range c.Unmatched {
		warnings = append(warnings, fmt.Sprintf("%q in the last commit message matches no acceptance test", name))
	}
	for _, name := range c.Renamed {
		newName, _ := RenamedInvariantName(name)
		warnings = append(warnings, fmt.Sprintf("%q in the last commit message matches no acceptance test: the invariant suites run in TestInvariant, use %q", name, newName))
	}
	for _, line := range c.Rejected {
		warnings = append(warnings, fmt.Sprintf("ignoring %q in the last commit message: every word after the cloud prefix must be a test name such as TestAccept/<path> or TestInvariant/<suite>", line))
	}
	return warnings
}

// FromCommitMessage selects among testDirs the tests the last commit message names for cloud
// (empty for a local run, see NamesForCloud). root is the acceptance directory.
//
// TestAccept and TestInvariant each select among their own dirs. A name that selects none of
// testDirs is reported as unmatched only if it selects none of the other's dirs either, so
// each warns about the names that run nowhere.
func FromCommitMessage(root string, testDirs map[string]bool, cloud string) (CommitSelection, error) {
	msg, err := LastCommitMessage()
	if err != nil {
		return CommitSelection{}, err
	}
	parsed, rejected := ParseCommitMessage(msg)
	names := NamesForCloud(parsed, cloud)
	named, unmatched := ResolveNames(root, names, testDirs)
	matched := slices.DeleteFunc(slices.Clone(names), func(name string) bool { return slices.Contains(unmatched, name) })
	if len(unmatched) > 0 {
		allDirs, err := AllTestDirs(root)
		if err != nil {
			return CommitSelection{}, err
		}
		_, unmatched = ResolveNames(root, unmatched, allDirs)
	}
	var renamed []string
	unmatched = slices.DeleteFunc(unmatched, func(name string) bool {
		_, ok := RenamedInvariantName(name)
		if ok {
			renamed = append(renamed, name)
		}
		return ok
	})
	where := "local"
	if cloud != "" {
		where = cloud
	}
	return CommitSelection{Named: named, Matched: matched, Unmatched: unmatched, Renamed: renamed, Rejected: rejected, Where: where}, nil
}

// AllTestDirs returns the test dirs of both TestAccept and TestInvariant (FindTestDirs and
// FindInvariantDirs).
func AllTestDirs(root string) (map[string]bool, error) {
	acceptDirs, err := FindTestDirs(root)
	if err != nil {
		return nil, err
	}
	invariantDirs, err := FindInvariantDirs(root)
	if err != nil {
		return nil, err
	}
	dirs := make(map[string]bool, len(acceptDirs)+len(invariantDirs))
	for _, dir := range slices.Concat(acceptDirs, invariantDirs) {
		dirs[dir] = true
	}
	return dirs, nil
}
