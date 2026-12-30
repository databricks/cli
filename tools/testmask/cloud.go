package main

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/BurntSushi/toml"
)

// cloudSelectTarget tells CI to start the PR cloud run. It is named after the Taskfile task
// that run executes; unlike ciTargets, it does not come from the task's sources.
const cloudSelectTarget = "cloud-select"

// invariantPrefix holds the invariant suites and the configs, data and code they share. The
// suites have a test.toml but no script, so testDir does not see them. The selection counts a
// change under here as a change to some of them, which may all be local-only; this doesn't
// tell, so it starts the run.
const invariantPrefix = "acceptance/bundle/invariant/"

// isInvariantSource reports whether file is under invariantPrefix and not a doc, which runs
// in no suite.
func isInvariantSource(file string) bool {
	return strings.HasPrefix(file, invariantPrefix) && !strings.HasSuffix(file, ".md")
}

// wheelSourcesPrefix holds the Python package the wheel fixture builds, the one fixture
// source outside acceptance/. A change there selects the tests that subscribe to the wheel.
const wheelSourcesPrefix = "python/databricks/"

// isWheelSource reports whether file is under wheelSourcesPrefix and built into the wheel. It
// repeats the selection's IsUnbuiltSourceFile: tests, docs and testdata build into nothing.
func isWheelSource(file string) bool {
	rest, ok := strings.CutPrefix(file, wheelSourcesPrefix)
	if !ok {
		return false
	}
	return !strings.HasSuffix(rest, "_test.go") && !strings.HasSuffix(rest, ".md") &&
		!strings.HasPrefix(rest, "testdata/") && !strings.Contains(rest, "/testdata/")
}

// NeedsCloudRun reports whether the PR cloud run has anything to run. files are the files in
// which the checked-out commit differs from main (GetFilesChangedFromMain), and root is the
// root of that checkout.
//
// The cloud run only runs the acceptance tests that differ from main, and of those only the
// ones enabled for cloud. It makes that selection with acceptance/internal/selection, which
// the tools module cannot import; this repeats just enough of it to tell when nothing is left
// to run. Whatever is in doubt counts as a cloud test: skipping the run must never cost a test.
func NeedsCloudRun(root string, files []string) bool {
	for _, file := range files {
		if isCloudRunPlumbing(file) || isInvariantSource(file) || isWheelSource(file) {
			return true
		}
		if !strings.HasPrefix(file, "acceptance/") {
			continue
		}
		dir, err := testDir(root, file)
		switch {
		case err != nil:
			return true
		case strings.HasSuffix(file, ".go") && (dir == "" || strings.HasPrefix(file, "acceptance/internal/")):
			// Go code outside the tests is the harness, which makes the selection, and the
			// cleanup after it. Both are plumbing in the sense of isCloudRunPlumbing. It also
			// holds the fixtures, which select the tests that subscribe to them; this doesn't
			// read subscriptions, so it counts them as cloud tests. Below
			// acceptance/internal it is the harness even in a directory that has a script.
			return true
		case dir != "" && !isLocalOnly(root, dir):
			return true
		}
	}
	return false
}

// isCloudRunPlumbing reports whether file is part of what the cloud run goes through even
// when it selects no test: the workflow that starts it, the task it runs and the runner of
// that task. No other check of a pull request takes their cloud paths, and a change to them
// can change what the run selects, which the copy of the rules here would miss.
func isCloudRunPlumbing(file string) bool {
	return file == ".github/workflows/push.yml" ||
		file == "Taskfile.yml" ||
		strings.HasPrefix(file, "tools/testrunner/")
}

// testDir returns the acceptance test that file belongs to, as a repo-relative directory, or ""
// if it belongs to none. Like the selection, it is the innermost directory with a script. It
// fails if it cannot tell whether a directory has one.
func testDir(root, file string) (string, error) {
	for dir := path.Dir(file); strings.HasPrefix(dir, "acceptance/"); dir = path.Dir(dir) {
		// Lstat, because the selection counts a script that is a broken symlink too.
		info, err := os.Lstat(filepath.Join(root, filepath.FromSlash(dir), "script"))
		switch {
		case errors.Is(err, fs.ErrNotExist):
			continue
		case err != nil:
			return "", err
		case info.IsDir():
			// The selection does not count a directory of that name.
			continue
		}
		return dir, nil
	}
	return "", nil
}

// isLocalOnly reports whether the test.toml files that apply to the test in dir keep it off
// cloud. The harness merges them from acceptance/ down to the test, so the innermost one that
// sets Cloud decides (LoadConfig in acceptance/internal/config.go). A file that does not
// parse, or a Cloud setting that is not a boolean, fails the harness and means cloud here.
func isLocalOnly(root, dir string) bool {
	// Set once a file has decided: the ones above it can no longer enable the cloud run.
	decided := false
	for ; dir != "."; dir = path.Dir(dir) {
		var config map[string]any
		_, err := toml.DecodeFile(filepath.Join(root, filepath.FromSlash(dir), "test.toml"), &config)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return false
		}
		setsCloud := false
		for key, value := range config {
			// The harness matches a key to its setting in any case, so a file that spells
			// Cloud in two ways can enable the cloud run with either.
			if !strings.EqualFold(key, "Cloud") {
				continue
			}
			enabled, isBool := value.(bool)
			if !isBool || (enabled && !decided) {
				return false
			}
			setsCloud = true
		}
		decided = decided || setsCloud
	}
	// Without a test.toml that enables it, the harness keeps a test off cloud.
	return true
}
