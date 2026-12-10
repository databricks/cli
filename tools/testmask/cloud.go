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

// cloudSelectTarget says that the PR cloud run has a test to run. It is named after the
// Taskfile task that run executes; unlike ciTargets, it does not come from the task's sources.
const cloudSelectTarget = "cloud-select"

// invariantConfigsPrefix holds the configs the invariant tests are generated from. A config is
// not in a test directory, yet changing one selects those tests, which run on cloud.
const invariantConfigsPrefix = "acceptance/bundle/invariant/configs/"

// SelectsCloudTests reports whether the PR cloud run has a test to run. files are the files in
// which the checked-out commit differs from main (GetFilesChangedFromMain), and root is the
// root of that checkout.
//
// The cloud run only runs the acceptance tests that differ from main, and of those only the
// ones enabled for cloud. It makes that selection with acceptance/internal/selection, which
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

// isLocalOnly reports whether the test in dir never runs on cloud. Both the test.toml files,
// which the harness goes by, and the out.test.toml it generates from them must say so: the
// CI jobs that run a part of the tests do not check that out.test.toml is up to date.
func isLocalOnly(root, dir string) bool {
	return generatedLocalOnly(root, dir) && configuredLocalOnly(root, dir)
}

// generatedLocalOnly reports whether the out.test.toml of the test in dir says that the test
// never runs on cloud (acceptance/internal/materialized_config.go). Only its "Cloud = false"
// line counts, so a missing file or another format means cloud.
func generatedLocalOnly(root, dir string) bool {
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

// configuredLocalOnly reports whether the test.toml files that apply to the test in dir keep
// it off cloud. The harness merges them from acceptance/ down to the test, so the innermost
// one that sets Cloud decides (LoadConfig in acceptance/internal/config.go).
func configuredLocalOnly(root, dir string) bool {
	for ; dir != "."; dir = path.Dir(dir) {
		var config struct{ Cloud *bool }
		_, err := toml.DecodeFile(filepath.Join(root, filepath.FromSlash(dir), "test.toml"), &config)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return false
		}
		if config.Cloud != nil {
			return !*config.Cloud
		}
	}
	// No test.toml sets Cloud, which the harness reads as false.
	return true
}
