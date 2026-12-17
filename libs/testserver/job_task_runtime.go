package testserver

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/databricks/databricks-sdk-go/service/jobs"
)

// TestRuntimeVersion is DATABRICKS_RUNTIME_VERSION in the job tasks of a server
// with JobTaskRuntime.
const TestRuntimeVersion = "client.5.0"

// runtimeWorkspaceHostname is the workspace's hostname in job tasks of a server
// with JobTaskRuntime. It resolves to the loopback address only inside the
// task's sandbox. It is on a Databricks domain because the CLI only trusts the
// serverless proxy to name a workspace there.
const runtimeWorkspaceHostname = "test-workspace.cloud.databricks.com"

// runtimeSpogHostname is a SPOG (unified) host in job tasks of a server with
// JobTaskRuntime, for a bundle target to name with this workspace's ID. Tasks
// find its URL in TESTSERVER_SPOG_HOST.
const runtimeSpogHostname = "spog.cloud.databricks.com"

// runtimeSpogAccountID is the account that the SPOG host's metadata names.
const runtimeSpogAccountID = "spog-account"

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
// The workspace URL there is https on a name, so the task reaches the server
// through a TLS proxy at https://test-workspace.cloud.databricks.com:<port>,
// with that name mapped to the loopback address in the sandbox's /etc/hosts and
// the proxy's certificate trusted through SSL_CERT_FILE. As on Databricks
// compute, the host file names that URL for a task on a cluster, and for a
// serverless task a loopback proxy whose /.well-known/databricks-config names
// it.
func (s *FakeWorkspace) prepareTaskProcess(cmd *exec.Cmd, task jobs.Task) (func(), error) {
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

	cert, certPEM, err := newTaskRuntimeCertificate(runtimeWorkspaceHostname, runtimeSpogHostname)
	if err != nil {
		return nil, err
	}
	proxy := httptest.NewUnstartedServer(newTaskRuntimeProxy(target))
	proxy.TLS = &tls.Config{Certificates: []tls.Certificate{cert}}
	proxy.StartTLS()
	_, port, err := net.SplitHostPort(proxy.Listener.Addr().String())
	if err != nil {
		proxy.Close()
		return nil, err
	}
	workspaceURL := "https://" + net.JoinHostPort(runtimeWorkspaceHostname, port)
	host := workspaceURL
	closeServers := proxy.Close
	if onServerless(task) {
		serverlessProxy := newServerlessProxy(workspaceURL)
		host = serverlessProxy.URL
		closeServers = func() {
			serverlessProxy.Close()
			proxy.Close()
		}
	}
	dir, err := os.MkdirTemp("", "job-task-runtime-*")
	if err != nil {
		closeServers()
		return nil, err
	}
	cleanup := func() {
		closeServers()
		os.RemoveAll(dir)
	}
	procDir := filepath.Join(dir, "proc-self")
	hostsFile := filepath.Join(dir, "hosts")
	certFile := filepath.Join(dir, "cert.pem")
	if err := writeTaskRuntimeFiles(procDir, hostsFile, certFile, s.token, host, certPEM); err != nil {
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
		"--ro-bind", hostsFile, "/etc/hosts",
		"--", cmd.Path)
	cmd.Args = append(append([]string{bwrap}, args...), cmd.Args[1:]...)
	cmd.Path = bwrap

	environ := cmd.Env
	if environ == nil {
		environ = os.Environ()
	}
	cmd.Env = nil
	for _, kv := range environ {
		if !isCredentialEnv(kv) {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	cmd.Env = append(cmd.Env,
		"DATABRICKS_RUNTIME_VERSION="+TestRuntimeVersion,
		"SSL_CERT_FILE="+certFile,
		"TESTSERVER_SPOG_HOST=https://"+net.JoinHostPort(runtimeSpogHostname, port))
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
// runtimeWorkspaceHostname to the loopback address, and the TLS proxy's
// certificate.
func writeTaskRuntimeFiles(procDir, hostsFile, certFile, token, host string, certPEM []byte) error {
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
	if err := os.WriteFile(filepath.Join(procDir, "host"), []byte(host), 0o600); err != nil {
		return err
	}
	hosts := "127.0.0.1 localhost " + runtimeWorkspaceHostname + " " + runtimeSpogHostname + "\n::1 localhost\n"
	if err := os.WriteFile(hostsFile, []byte(hosts), 0o644); err != nil {
		return err
	}
	return os.WriteFile(certFile, certPEM, 0o644)
}

// credentialEnvPrefixes are the variables the SDK reads credentials from.
// Databricks compute sets none of them for a task; a CI runner may set some,
// such as GitHub Actions' OIDC token request.
var credentialEnvPrefixes = []string{
	"DATABRICKS_",
	"ACTIONS_ID_TOKEN_REQUEST_",
	"SYSTEM_ACCESSTOKEN=",
	"ARM_",
	"GOOGLE_CREDENTIALS=",
}

func isCredentialEnv(kv string) bool {
	for _, prefix := range credentialEnvPrefixes {
		if strings.HasPrefix(kv, prefix) {
			return true
		}
	}
	return false
}

// newTaskRuntimeProxy forwards the task's requests to target. On the SPOG host
// it serves unified host metadata itself, since the server answers with this
// workspace's for every host.
func newTaskRuntimeProxy(target *url.URL) http.Handler {
	forward := &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) { r.SetURL(target) },
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hostname, _, _ := net.SplitHostPort(r.Host)
		if hostname != runtimeSpogHostname || r.URL.Path != "/.well-known/databricks-config" {
			forward.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{
			"oidc_endpoint": "https://" + r.Host + "/oidc/accounts/" + runtimeSpogAccountID,
			"account_id":    runtimeSpogAccountID,
			"host_type":     "UNIFIED_HOST",
		})
	})
}

// newServerlessProxy stands for the loopback proxy that serverless compute
// names as the host: its host metadata names the workspace URL.
func newServerlessProxy(workspaceURL string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/.well-known/databricks-config" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{
			"oidc_endpoint": workspaceURL + "/oidc",
			"workspace_id":  strconv.Itoa(TestWorkspaceID),
			"host_type":     "WORKSPACE_HOST",
		})
	}))
}

// onServerless reports whether task runs on serverless compute: it names no
// cluster of its own, of the job's, or an existing one.
func onServerless(task jobs.Task) bool {
	return task.NewCluster == nil && task.ExistingClusterId == "" && task.JobClusterKey == ""
}

// newTaskRuntimeCertificate returns a self-signed certificate for hostnames
// and its PEM encoding, for the task's sandbox to trust.
func newTaskRuntimeCertificate(hostnames ...string) (tls.Certificate, []byte, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	template := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: hostnames[0]},
		DNSNames:              hostnames,
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	cert := tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
	return cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), nil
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
