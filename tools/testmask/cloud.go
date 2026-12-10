package main

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// cloudSelectTarget says that the PR cloud run has a test to run. It is named after the
// Taskfile task that run executes; unlike ciTargets, it does not come from the task's sources.
const cloudSelectTarget = "cloud-select"

// invariantConfigsPrefix holds the configs the invariant tests are generated from. A config is
// not in a test directory, yet changing one selects those tests, which run on cloud.
const invariantConfigsPrefix = "acceptance/bundle/invariant/configs/"

// SelectsCloudTests reports whether a pull request that changes files can run a test on cloud.
//
// The PR cloud run only runs the acceptance tests the pull request changes, and of those only
// the ones enabled for cloud. It makes that selection with acceptance/internal/selection, which
// the tools module cannot import; this repeats just enough of it to tell when nothing is left
// to run. Whatever is in doubt counts as a cloud test: skipping the run must never cost a test.
func SelectsCloudTests(root string, files []string) bool {
	for _, file := range files {
		if strings.HasPrefix(file, invariantConfigsPrefix) {
			return true
		}
		if dir := testDir(root, file); dir != "" && !isLocalOnly(root, dir) {
			return true
		}
	}
	return false
}

// testDir returns the acceptance test that file belongs to, as a repo-relative directory, or ""
// if it belongs to none. Like the selection, it is the innermost directory with a script.
func testDir(root, file string) string {
	if !strings.HasPrefix(file, "acceptance/") {
		return ""
	}
	for dir := path.Dir(file); dir != "acceptance"; dir = path.Dir(dir) {
		_, err := os.Stat(filepath.Join(root, filepath.FromSlash(dir), "script"))
		// Only a missing script rules a directory out.
		if !errors.Is(err, fs.ErrNotExist) {
			return dir
		}
	}
	return ""
}

// isLocalOnly reports whether the test in dir never runs on cloud. The harness writes each
// test's effective settings to out.test.toml (acceptance/internal/materialized_config.go);
// only its "Cloud = false" line counts, so a missing file or another format means cloud.
func isLocalOnly(root, dir string) bool {
	contents, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(dir), "out.test.toml"))
	if err != nil {
		return false
	}
	for line := range strings.Lines(string(contents)) {
		if strings.TrimSpace(line) == "Cloud = false" {
			return true
		}
	}
	return false
}
