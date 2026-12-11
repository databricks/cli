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

// invariantConfigsPrefix holds the configs the invariant tests are generated from. A config is
// not in a test directory, yet changing one selects those tests, which run on cloud.
const invariantConfigsPrefix = "acceptance/bundle/invariant/configs/"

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
		if isCloudRunPlumbing(file) || strings.HasPrefix(file, invariantConfigsPrefix) || inCloudTest(root, file) {
			return true
		}
	}
	return false
}

// isCloudRunPlumbing reports whether file is part of what the cloud run goes through even
// when it selects no test: the task it runs, the runner of that task, and the test harness,
// which makes the selection. No other check of a pull request takes their cloud paths, and a
// change to them can change what the run selects, which the copy of the rules here would miss.
func isCloudRunPlumbing(file string) bool {
	return file == "Taskfile.yml" ||
		strings.HasPrefix(file, "tools/testrunner/") ||
		strings.HasPrefix(file, "acceptance/internal/") ||
		(path.Dir(file) == "acceptance" && strings.HasSuffix(file, ".go"))
}

// inCloudTest reports whether file belongs to an acceptance test that runs on cloud. Like the
// selection, it takes the innermost directory with a script as the test of a file.
func inCloudTest(root, file string) bool {
	if !strings.HasPrefix(file, "acceptance/") {
		return false
	}
	for dir := path.Dir(file); dir != "acceptance"; dir = path.Dir(dir) {
		// Lstat, because the selection counts a script that is a broken symlink too.
		info, err := os.Lstat(filepath.Join(root, filepath.FromSlash(dir), "script"))
		// Only a missing script, or a directory of that name, rules a directory out.
		if errors.Is(err, fs.ErrNotExist) || (err == nil && info.IsDir()) {
			continue
		}
		return err != nil || !isLocalOnly(root, dir)
	}
	return false
}

// isLocalOnly reports whether the test.toml files that apply to the test in dir keep it off
// cloud. The harness merges them from acceptance/ down to the test, so the innermost one that
// sets Cloud decides (LoadConfig in acceptance/internal/config.go). If any of them cannot be
// read, the test counts as a cloud test.
func isLocalOnly(root, dir string) bool {
	// Without a test.toml that sets Cloud, the harness reads it as false.
	local, decided := true, false
	for ; dir != "."; dir = path.Dir(dir) {
		var config map[string]any
		_, err := toml.DecodeFile(filepath.Join(root, filepath.FromSlash(dir), "test.toml"), &config)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return false
		}
		if decided {
			continue
		}
		for key, value := range config {
			// The harness matches a key to its setting in any case, so a file that spells
			// Cloud in two ways can enable the cloud run with either.
			if strings.EqualFold(key, "Cloud") {
				decided = true
				local = local && value == false
			}
		}
	}
	return local
}
