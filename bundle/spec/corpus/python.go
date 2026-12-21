package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"

	"github.com/databricks/cli/bundle/spec/interp"
)

// The Python phases (spec §9). The old pipeline runs the Python process of a bundle with a python
// section twice, and the comparison needs what each run was given and what it returned: the new side
// does not run Python, it is given the same files. Both runs write into one folder, so the python3 the
// old pipeline finds is a wrapper that runs the interpreter of the machine and then keeps the files of
// the phase in a folder of its own.

// pythonWrapper is the python3 on PATH of a run: %s is the interpreter of the machine.
const pythonWrapper = `#!/bin/sh
%s "$@"
rc=$?
phase=""
files=""
while [ $# -gt 0 ]; do
  case "$1" in
    --phase) phase=$2 ;;
    --input | --output | --diagnostics | --locations) files="$files $2" ;;
  esac
  shift
done
for f in $files; do
  if [ -n "$phase" ] && [ -f "$f" ]; then
    mkdir -p "$(dirname "$f")/$phase"
    cp "$f" "$(dirname "$f")/$phase/"
  fi
done
exit $rc
`

// pythonSetup makes the process able to run the Python phases: the wrapper comes first on PATH, and
// the databricks.bundles package is the one of this repository (root/python), as the acceptance tests
// run it for PYDAB_VERSION=current. It fails on a machine without python3.
func pythonSetup(root string) error {
	interpreter, err := exec.LookPath("python3")
	if err != nil {
		return err
	}
	pkg, err := filepath.Abs(filepath.Join(root, "python"))
	if err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(pkg, "databricks", "bundles", "build.py")); err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "spec-corpus-python-")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "python3"), fmt.Appendf(nil, pythonWrapper, interpreter), 0o700); err != nil {
		return err
	}
	path, _ := os.LookupEnv("PATH")
	if err := os.Setenv("PATH", dir+string(os.PathListSeparator)+path); err != nil {
		return err
	}
	return os.Setenv("PYTHONPATH", pkg)
}

// pythonReady prepares the process once, for the first pair that needs it: the folder of the repository
// is known by then (pythonRoot). It is nil when the Python phases can run.
var (
	pythonRoot  string
	pythonReady = sync.OnceValue(func() error { return pythonSetup(pythonRoot) })
)

// pythonTmpVar is the variable that names the folder the old pipeline keeps the files of the Python
// process in (bundle/env TempDir, python_mutator.go createCacheDir).
const pythonTmpVar = "DATABRICKS_BUNDLE_TMP"

// pythonRuns reads the files the wrapper kept under tmp: the runs of the two phases, nil for a phase
// that did not run (the bundle failed before it).
func pythonRuns(tmp string) (load, mutate *interp.PythonRun) {
	return pythonRun(tmp, "load_resources"), pythonRun(tmp, "apply_mutators")
}

func pythonRun(tmp, phase string) *interp.PythonRun {
	dir := filepath.Join(tmp, "default", "python", phase)
	in, err := os.ReadFile(filepath.Join(dir, "input.json"))
	if err != nil {
		return nil
	}
	// a phase that failed has no output; its diagnostics are the old side's
	out, _ := os.ReadFile(filepath.Join(dir, "output.json"))
	locs, _ := os.ReadFile(filepath.Join(dir, "locations.json"))
	diags, _ := os.ReadFile(filepath.Join(dir, "diagnostics.json"))
	return &interp.PythonRun{Input: in, Output: out, Locations: locs, Diagnostics: diags}
}
