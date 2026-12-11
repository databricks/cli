package testserver

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// TestRuntimeVersion is DATABRICKS_RUNTIME_VERSION in the job tasks of a server
// with JobTaskRuntime.
const TestRuntimeVersion = "client.5.0"

// prepareTaskProcess makes cmd, a job task's process, see what a process on
// Databricks compute sees when the server has JobTaskRuntime set; otherwise it
// leaves cmd as is. The returned function removes what it created.
//
// On Databricks compute a job task has no DATABRICKS_* credentials of its own,
// DATABRICKS_RUNTIME_VERSION is set, and the workspace filesystem serves the
// run's credential and workspace URL at /Workspace/.proc/self/{token,host}.
// Adding /Workspace needs a view of the filesystem of its own, so the process
// runs under bubblewrap (bwrap), which makes this Linux only.
func (s *FakeWorkspace) prepareTaskProcess(cmd *exec.Cmd) (func(), error) {
	if !s.jobTaskRuntime {
		return func() {}, nil
	}
	bwrap, err := exec.LookPath("bwrap")
	if err != nil {
		return nil, fmt.Errorf("JobTaskRuntime runs job tasks under bubblewrap: %w", err)
	}

	procDir, err := os.MkdirTemp("", "workspace-proc-self-*")
	if err != nil {
		return nil, err
	}
	cleanup := func() { os.RemoveAll(procDir) }
	token, err := json.Marshal(map[string]string{
		"status":     "success",
		"error_code": "",
		"pat_token":  s.token,
	})
	if err == nil {
		err = os.WriteFile(filepath.Join(procDir, "token"), token, 0o600)
	}
	if err == nil {
		err = os.WriteFile(filepath.Join(procDir, "host"), []byte(s.url), 0o600)
	}
	if err != nil {
		cleanup()
		return nil, err
	}

	args, err := bwrapRootArgs()
	if err != nil {
		cleanup()
		return nil, err
	}
	args = append(args,
		"--die-with-parent",
		"--dir", "/Workspace",
		"--dir", "/Workspace/.proc",
		"--ro-bind", procDir, "/Workspace/.proc/self",
		"--", cmd.Path)
	cmd.Args = append(append([]string{bwrap}, args...), cmd.Args[1:]...)
	cmd.Path = bwrap

	environ := cmd.Env
	if environ == nil {
		environ = os.Environ()
	}
	cmd.Env = nil
	for _, kv := range environ {
		if !strings.HasPrefix(kv, "DATABRICKS_") {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	cmd.Env = append(cmd.Env, "DATABRICKS_RUNTIME_VERSION="+TestRuntimeVersion)
	return cleanup, nil
}

// bwrapRootArgs returns bwrap arguments that rebuild the host's root directory
// entry by entry. The root bwrap builds them in is a tmpfs, so, unlike when
// binding the host's root as a whole, /Workspace can be added to it.
func bwrapRootArgs() ([]string, error) {
	entries, err := os.ReadDir("/")
	if err != nil {
		return nil, err
	}
	var args []string
	for _, e := range entries {
		path := "/" + e.Name()
		switch {
		case e.Name() == "Workspace":
			return nil, errors.New("JobTaskRuntime: the host already has a /Workspace")
		case e.Type()&os.ModeSymlink != 0:
			target, err := os.Readlink(path)
			if err != nil {
				return nil, err
			}
			args = append(args, "--symlink", target, path)
		case !e.IsDir():
			// Files directly under / (such as a swap file) are not needed.
		case path == "/proc":
			args = append(args, "--proc", path)
		default:
			args = append(args, "--dev-bind", path, path)
		}
	}
	return args, nil
}
