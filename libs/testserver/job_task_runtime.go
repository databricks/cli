package testserver

import (
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/databricks/databricks-sdk-go/service/compute"
	"github.com/databricks/databricks-sdk-go/service/jobs"
)

// TestRuntimeVersion is DATABRICKS_RUNTIME_VERSION in the job tasks of a server
// with JobTaskRuntime.
const TestRuntimeVersion = "client.5.0"

// runtimeWorkspaceHostname is the workspace's hostname in job tasks of a server
// with JobTaskRuntime. It is the name on the certificate httptest serves TLS
// with, and resolves to the loopback address only inside the task's sandbox.
const runtimeWorkspaceHostname = "example.com"

// prepareTaskProcess makes cmd, a job task's process, see what a process on
// Databricks compute sees when the server has JobTaskRuntime set; otherwise it
// leaves cmd as is. The returned function removes what it created.
//
// On Databricks compute a job task has no DATABRICKS_* credentials of its own,
// DATABRICKS_RUNTIME_VERSION is set, and the workspace filesystem serves the
// run's credential and workspace URL at /Workspace/.proc/self/{token,host}.
// Adding /Workspace needs a view of the filesystem of its own, so the process
// runs under bubblewrap (bwrap), which makes this Linux only.
//
// The workspace URL there is https on a name, as on classic compute: the SDK
// sends the token to a loopback address only through the serverless proxy,
// which the server doesn't fake. So the task reaches the server through a TLS
// proxy at https://example.com:<port>, with example.com mapped to the loopback
// address in the sandbox's /etc/hosts and the proxy's certificate trusted
// through SSL_CERT_FILE.
//
// Dedicated (single user) clusters serve no credential there, so a task on one
// gets no /Workspace/.proc at all, which is what the SDK sees on that compute.
func (s *FakeWorkspace) prepareTaskProcess(cmd *exec.Cmd, jobSettings *jobs.JobSettings, task jobs.Task) (func(), error) {
	if !s.jobTaskRuntime {
		return func() {}, nil
	}
	bwrap, err := exec.LookPath("bwrap")
	if err != nil {
		return nil, fmt.Errorf("JobTaskRuntime runs job tasks under bubblewrap: %w", err)
	}
	target, err := url.Parse(s.url)
	if err != nil {
		return nil, err
	}

	proxy := httptest.NewTLSServer(&httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) { r.SetURL(target) },
	})
	dir, err := os.MkdirTemp("", "job-task-runtime-*")
	if err != nil {
		proxy.Close()
		return nil, err
	}
	cleanup := func() {
		proxy.Close()
		os.RemoveAll(dir)
	}
	procDir := filepath.Join(dir, "proc-self")
	hostsFile := filepath.Join(dir, "hosts")
	certFile := filepath.Join(dir, "cert.pem")
	if err := writeTaskRuntimeFiles(procDir, hostsFile, certFile, s.token, proxy); err != nil {
		cleanup()
		return nil, err
	}

	args, err := bwrapRootArgs()
	if err != nil {
		cleanup()
		return nil, err
	}
	args = append(args, "--die-with-parent", "--dir", "/Workspace")
	if !onDedicatedCluster(jobSettings, task) {
		args = append(args, "--dir", "/Workspace/.proc", "--ro-bind", procDir, "/Workspace/.proc/self")
	}
	args = append(args, "--ro-bind", hostsFile, "/etc/hosts", "--", cmd.Path)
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
	cmd.Env = append(cmd.Env,
		"DATABRICKS_RUNTIME_VERSION="+TestRuntimeVersion,
		"SSL_CERT_FILE="+certFile)
	return cleanup, nil
}

// runTaskProcess runs a job task's process, which the caller started preparing
// with the workspace lock held (run-now runs tasks before it returns). With
// JobTaskRuntime the task is the CLI under test, which calls this server, so the
// lock is released while it runs.
func (s *FakeWorkspace) runTaskProcess(cmd *exec.Cmd) ([]byte, error) {
	if s.jobTaskRuntime {
		s.mu.Unlock()
		defer s.mu.Lock()
	}
	return cmd.CombinedOutput()
}

// writeTaskRuntimeFiles writes what the task's sandbox binds: the workspace
// filesystem's token and host files in procDir, an /etc/hosts that maps
// runtimeWorkspaceHostname to the loopback address, and proxy's certificate.
func writeTaskRuntimeFiles(procDir, hostsFile, certFile, token string, proxy *httptest.Server) error {
	_, port, err := net.SplitHostPort(proxy.Listener.Addr().String())
	if err != nil {
		return err
	}
	tokenJSON, err := json.Marshal(map[string]string{
		"status":     "success",
		"error_code": "",
		"pat_token":  token,
	})
	if err != nil {
		return err
	}
	if err := os.Mkdir(procDir, 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(procDir, "token"), tokenJSON, 0o600); err != nil {
		return err
	}
	host := "https://" + net.JoinHostPort(runtimeWorkspaceHostname, port)
	if err := os.WriteFile(filepath.Join(procDir, "host"), []byte(host), 0o600); err != nil {
		return err
	}
	hosts := "127.0.0.1 localhost " + runtimeWorkspaceHostname + "\n::1 localhost\n"
	if err := os.WriteFile(hostsFile, []byte(hosts), 0o644); err != nil {
		return err
	}
	cert := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: proxy.Certificate().Raw})
	return os.WriteFile(certFile, cert, 0o644)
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

// onDedicatedCluster reports whether task runs on a new cluster in dedicated
// (single user) access mode, its own or one of the job's.
func onDedicatedCluster(jobSettings *jobs.JobSettings, task jobs.Task) bool {
	cluster := task.NewCluster
	if cluster == nil && task.JobClusterKey != "" && jobSettings != nil {
		for i := range jobSettings.JobClusters {
			if jobSettings.JobClusters[i].JobClusterKey == task.JobClusterKey {
				cluster = jobSettings.JobClusters[i].NewCluster
			}
		}
	}
	if cluster == nil {
		return false
	}
	switch cluster.DataSecurityMode {
	case compute.DataSecurityModeSingleUser, compute.DataSecurityModeDataSecurityModeDedicated:
		return true
	}
	return false
}
