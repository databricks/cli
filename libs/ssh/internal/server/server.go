package server

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/user"
	"path"
	"path/filepath"
	"strconv"
	"time"

	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/ssh/internal/agentlauncher"
	"github.com/databricks/cli/libs/ssh/internal/workspace"
	"github.com/databricks/cli/libs/ssh/proxy"
	"github.com/databricks/cli/libs/telemetry"
	"github.com/databricks/cli/libs/telemetry/protos"
	"github.com/databricks/databricks-sdk-go"
)

//go:embed jupyter-init.py
var jupyterInitScript string

type ServerOptions struct {
	// The version that the client started this server with
	Version string
	// Maximum of concurrent ssh/ws connections
	MaxClients int
	// Delay before shutting down the server when there are no active connections
	ShutdownDelay time.Duration
	// ServerTimeout is the maximum lifetime the job was submitted with. Recorded in metadata.json
	// only: the Jobs run timeout enforces it.
	ServerTimeout time.Duration
	// The cluster ID that the client started this server on (required for Driver Proxy connections)
	ClusterID string
	// SessionID is the unique identifier for the session (cluster ID for dedicated clusters, connection name for serverless).
	// Used for metadata storage path. Defaults to ClusterID if not set.
	SessionID string
	// Serverless indicates whether the server is running on serverless compute.
	Serverless bool
	// UsagePolicyID the job was submitted with. Persisted to metadata.json so reconnects
	// can tell which usage policy the running server was started under.
	UsagePolicyID string
	// KeepDetachedProcesses prevents idle shutdown while detached processes are running.
	KeepDetachedProcesses bool
	// BaseEnvironment, EnvironmentVersion, Accelerator and AcceleratorPoolID the serverless job
	// was submitted with. Persisted to metadata.json so reconnects can check the running server.
	BaseEnvironment    string
	EnvironmentVersion int
	Accelerator        string
	// AcceleratorPoolID is the GPU pool the serverless job was submitted with.
	AcceleratorPoolID string
	// JobRunID is the ID of the run that started this server. With a pool requested, the server
	// records the pool that run reports rather than AcceleratorPoolID.
	JobRunID string
	// The directory to store sshd configuration
	ConfigDir string
	// The name of the secrets scope to use for client and server keys
	SecretScopeName string
	// The name of a secret containing the server's private key value
	ServerPrivateKeyName string
	// The name of a secret containing the server's public key value
	ServerPublicKeyName string
	// The name of a secret containing the client's public key (authorized key)
	AuthorizedKeySecretName string
	// The default port to listen on (for /ssh and /metadata requests from the clients)
	DefaultPort int
	// If the default port is taken, the server will try to listen on the first free port in the DefaultPort + PortRange range
	PortRange int
	// The session's nodes, for a multi-node AI Runtime session; zero for one node.
	Nodes Nodes
}

func Run(ctx context.Context, client *databricks.WorkspaceClient, opts ServerOptions) error {
	ctx, logBuf := captureWarnLogs(ctx)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	startFuseRegistration(ctx, client, opts.Serverless)

	port, err := findAvailablePort(opts.DefaultPort, opts.PortRange)
	if err != nil {
		return fmt.Errorf("failed to find available port: %w", err)
	}
	// Each node forwards to its peers on its own port, so every node must listen on the same one.
	if opts.Nodes.Count() > 1 && port != opts.DefaultPort {
		return fmt.Errorf("port %d is taken; every node of a multi-node session must listen on it", opts.DefaultPort)
	}

	listenAddr := fmt.Sprintf("0.0.0.0:%d", port)
	log.Info(ctx, "Starting server on "+listenAddr)

	// Resolved once and shared by the metadata write and the agent launchers.
	wsHome, err := workspace.GetWorkspaceHomeDir(ctx, client)
	if err != nil {
		return fmt.Errorf("failed to resolve the workspace home directory: %w", err)
	}

	acceleratorPoolID, acceleratorPoolRecorded := opts.AcceleratorPoolID, opts.Serverless
	var jobRunID int64
	if opts.AcceleratorPoolID != "" {
		acceleratorPoolID, acceleratorPoolRecorded, jobRunID = reportedAcceleratorPool(ctx, client, opts.JobRunID)
	}

	// Save metadata including ClusterID (required for Driver Proxy connections in serverless mode)
	metadata := &workspace.WorkspaceMetadata{
		Port:                    port,
		ClusterID:               opts.ClusterID,
		UsagePolicyID:           opts.UsagePolicyID,
		KeepDetachedProcesses:   opts.KeepDetachedProcesses,
		BaseEnvironment:         opts.BaseEnvironment,
		EnvironmentVersion:      opts.EnvironmentVersion,
		Accelerator:             opts.Accelerator,
		EnvironmentRecorded:     opts.Serverless,
		AcceleratorPoolID:       acceleratorPoolID,
		AcceleratorPoolRecorded: acceleratorPoolRecorded,
		JobRunID:                jobRunID,
		MaxClients:              opts.MaxClients,
		ShutdownDelay:           opts.ShutdownDelay,
		ServerTimeout:           opts.ServerTimeout,
		LifecycleRecorded:       true,
	}
	err = workspace.SaveWorkspaceMetadata(ctx, client, wsHome, opts.Version, opts.SessionID, metadata)
	if err != nil {
		return fmt.Errorf("failed to save metadata to the workspace: %w", err)
	}

	sshdConfigPath, err := prepareSSHDConfig(ctx, client, opts)
	if err != nil {
		return fmt.Errorf("failed to setup SSH configuration: %w", err)
	}
	if err := restrictKeyExchange(ctx, sshdConfigPath); err != nil {
		return fmt.Errorf("failed to restrict SSH key exchange: %w", err)
	}

	err = saveJupyterInitScript(ctx)
	if err != nil {
		return fmt.Errorf("failed to save Jupyter init script: %w", err)
	}

	// Best-effort: this only fixes bare python/pip resolution in interactive
	// sessions. The tunnel works without it (the non-interactive `-- <cmd>` path
	// is unaffected), so a write failure on a locked-down home must not abort the
	// server. Mirrors the /run/sshd handling in prepareSSHDConfig.
	if err := seedEnvActivation(ctx); err != nil {
		log.Warnf(ctx, "Failed to seed environment activation, bare python/pip may resolve to the wrong interpreter in interactive sessions: %v", err)
	}

	// Best-effort for the same reason as seedEnvActivation: the tunnel works without them.
	if err := installAgentLaunchers(ctx, wsHome); err != nil {
		log.Warnf(ctx, "Failed to install agent launchers, the affected agents won't be available in SSH sessions: %v", err)
	}

	createServerCommand := func(ctx context.Context) *exec.Cmd {
		return createSSHDProcess(ctx, sshdConfigPath)
	}
	connections := proxy.NewConnectionsManager(opts.MaxClients, opts.ShutdownDelay)
	sshHandler := routeToNode(opts.Nodes, port, connections, proxy.NewProxyServer(ctx, connections, createServerCommand))
	http.Handle("/ssh", sshHandler)
	http.HandleFunc("/metadata", serveMetadata)
	http.HandleFunc("/logs", logBuf.serveHTTP)
	capabilities := capabilitiesHandler(opts.Nodes)
	http.Handle("/capabilities", capabilities)

	http.Handle("/driver-proxy-http/ssh", sshHandler)
	http.HandleFunc("/driver-proxy-http/metadata", serveMetadata)
	http.HandleFunc("/driver-proxy-http/logs", logBuf.serveHTTP)
	http.Handle("/driver-proxy-http/capabilities", capabilities)

	listenErr := make(chan error, 1)
	go func() {
		listenErr <- http.ListenAndServe(listenAddr, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Normalize double slashes from the driver proxy (e.g. //metadata -> /metadata)
			r.URL.Path = path.Clean(r.URL.Path)
			http.DefaultServeMux.ServeHTTP(w, r)
		}))
	}()

	idleErr := make(chan error, 1)
	go func() {
		idleErr <- waitForIdleShutdown(ctx, connections, opts.KeepDetachedProcesses, procRoot, os.Getpid())
	}()

	select {
	case err := <-listenErr:
		return err
	case err := <-idleErr:
		if err != nil {
			return err
		}
		// Return rather than exiting in place, so the notebook that started us gets to run
		// its teardown and this process reports the shutdown through the CLI's normal path.
		log.Info(ctx, fmt.Sprintf("No SSH clients for %v, shutting down...", opts.ShutdownDelay))
		reportDetachedDescendants(ctx, opts, procRoot, os.Getpid())
		return nil
	}
}

// reportedAcceleratorPool returns the pool the run jobRunID reports on its SSH server task, whether
// it confirms one, and the parsed run ID. A pool that can't be read, or that the run doesn't report,
// is recorded as unconfirmed, so a connect with a pool does not use this server.
func reportedAcceleratorPool(ctx context.Context, client *databricks.WorkspaceClient, jobRunID string) (string, bool, int64) {
	runID, err := strconv.ParseInt(jobRunID, 10, 64)
	if err != nil {
		log.Warnf(ctx, "Cannot verify the accelerator pool, invalid job run ID %q: %v", jobRunID, err)
		return "", false, 0
	}
	// The backend may not keep the requested pool, so the pool the run reports is what is recorded.
	pool, err := workspace.ReadRunAcceleratorPool(ctx, client, runID)
	if err != nil {
		log.Warnf(ctx, "Cannot verify the accelerator pool of run %d: %v", runID, err)
		return "", false, runID
	}
	if pool == "" {
		log.Warnf(ctx, "Run %d does not report the requested accelerator pool", runID)
		return "", false, runID
	}
	return pool, true, runID
}

// reportDetachedDescendants records what the session leaves behind when the server shuts
// down. Only the server can see this: the client that started the session is long gone by
// the time the idle timer fires, and the notebook's teardown runs after this process exits.
func reportDetachedDescendants(ctx context.Context, opts ServerOptions, root string, selfPid int) {
	pids, err := detachedDescendants(root, selfPid)
	if err != nil {
		log.Debugf(ctx, "Failed to look for detached processes: %v", err)
		return
	}

	// Warning, not info: without --keep-detached-processes these processes do not outlive the
	// run, and until now they vanished with no explanation anywhere. The client reads this
	// back through /logs.
	if len(pids) > 0 && !opts.KeepDetachedProcesses {
		log.Warnf(ctx, "Shutting down with %d detached process(es) still running (pids %s). "+
			"They do not survive the end of this run. To keep them, reconnect with "+
			"\"databricks ssh connect --keep-detached-processes\", which keeps the SSH server running while they run.",
			len(pids), formatPids(pids))
	}

	computeType := protos.SshTunnelComputeTypeDedicated
	if opts.Serverless {
		computeType = protos.SshTunnelComputeTypeServerless
	}
	telemetry.Log(ctx, protos.DatabricksCliLog{
		SshTunnelTeardownEvent: &protos.SshTunnelTeardownEvent{
			ComputeType:                      computeType,
			KeepDetachedRequested:            opts.KeepDetachedProcesses,
			HadDetachedDescendantsAtTeardown: len(pids) > 0,
		},
	})
}

// capabilitiesHandler tells the client which optional parts of the tunnel protocol this server
// speaks. A server from an older CLI has no such route and returns 404, which the client reads as
// "none of them" - the negotiation this endpoint exists for.
func capabilitiesHandler(nodes Nodes) http.Handler {
	capabilities := map[string]int{
		proxy.ResumeVersionParameter: proxy.ResumeProtocolVersion,
		NodeCountCapability:          nodes.Count(),
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(capabilities); err != nil {
			http.Error(w, "Failed to write capabilities", http.StatusInternalServerError)
		}
	})
}

func serveMetadata(w http.ResponseWriter, r *http.Request) {
	currentUser, err := user.Current()
	if err != nil {
		http.Error(w, "Failed to get current user", http.StatusInternalServerError)
		return
	}
	_, err = io.WriteString(w, currentUser.Username)
	if err != nil {
		http.Error(w, "Failed to write current user", http.StatusInternalServerError)
	}
}

func findAvailablePort(startPort, maxAttempts int) (int, error) {
	for i := range maxAttempts {
		port := startPort + i
		addr := fmt.Sprintf(":%d", port)

		listener, err := net.Listen("tcp", addr)
		if err == nil {
			listener.Close()
			return port, nil
		}
	}
	return 0, fmt.Errorf("no available port found after %d attempts starting from port %d", maxAttempts, startPort)
}

func saveJupyterInitScript(ctx context.Context) error {
	ipythonStartupDir := os.ExpandEnv("$HOME/.ipython/profile_default/startup")

	err := os.MkdirAll(ipythonStartupDir, 0o755)
	if err != nil {
		return fmt.Errorf("failed to create IPython startup directory %s: %w", ipythonStartupDir, err)
	}

	initScriptPath := filepath.Join(ipythonStartupDir, "init_script.py")
	err = os.WriteFile(initScriptPath, []byte(jupyterInitScript), 0o644)
	if err != nil {
		return fmt.Errorf("failed to write Jupyter init script to %s: %w", initScriptPath, err)
	}

	log.Info(ctx, "Saved Jupyter init script to: "+initScriptPath)
	return nil
}

// envActivationMarker identifies the block seedEnvActivation appends to ~/.bashrc,
// so a server restart within the same home directory doesn't append it twice.
const envActivationMarker = "# added by databricks ssh tunnel (DECO-27499)"

// envActivationSnippet re-prepends the environment interpreter's bin directory to
// PATH for interactive SSH sessions. The client runs an interactive, non-login
// shell (bash -i), which sources /etc/bash.bashrc; on serverless that file runs
// activate_root_python_environment.sh, which prepends the cluster-libraries python
// ahead of the environment interpreter that sshd forwards via SetEnv. bash sources
// ~/.bashrc after /etc/bash.bashrc, so re-prepending here wins and bare python/pip
// resolve to $DATABRICKS_VIRTUAL_ENV. The guard makes it a no-op when the variable
// is unset. /etc/bash.bashrc and /etc/profile.d are root-owned and not writable by
// the non-root serverless user, so ~/.bashrc is the only usable hook.
//
// The bootstrap sets DATABRICKS_VIRTUAL_ENV to sys.executable, always an absolute
// path, so dirname yields the interpreter's bin directory (not "." for a bare name).
const envActivationSnippet = envActivationMarker + `
if [ -n "$DATABRICKS_VIRTUAL_ENV" ]; then
	export PATH="$(dirname "$DATABRICKS_VIRTUAL_ENV"):$PATH"
fi
`

func seedEnvActivation(ctx context.Context) error {
	homeDir, err := env.UserHomeDir(ctx)
	if err != nil {
		return fmt.Errorf("failed to get home directory: %w", err)
	}
	bashrcPath := filepath.Join(homeDir, ".bashrc")

	existing, err := os.ReadFile(bashrcPath)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("failed to read %s: %w", bashrcPath, err)
	}
	if bytes.Contains(existing, []byte(envActivationMarker)) {
		log.Info(ctx, "Environment activation already present in "+bashrcPath)
		return nil
	}

	// Append so the snippet runs after /etc/bash.bashrc and any existing ~/.bashrc
	// content; the newline guards against a file that doesn't end in one.
	separator := ""
	if len(existing) > 0 && !bytes.HasSuffix(existing, []byte("\n")) {
		separator = "\n"
	}
	content := string(existing) + separator + envActivationSnippet
	err = os.WriteFile(bashrcPath, []byte(content), 0o644)
	if err != nil {
		return fmt.Errorf("failed to write %s: %w", bashrcPath, err)
	}

	log.Info(ctx, "Seeded environment activation in "+bashrcPath)
	return nil
}

// installAgentLaunchers writes the agent launchers under $HOME; prepareSSHDConfig
// puts them on PATH for every session. The launchers run the agent shim from the
// same uploaded CLI binary this server runs from.
func installAgentLaunchers(ctx context.Context, wsHome string) error {
	binary, err := os.Executable()
	if err != nil {
		return fmt.Errorf("failed to resolve the CLI binary: %w", err)
	}
	return agentlauncher.Install(ctx, binary, wsHome)
}
