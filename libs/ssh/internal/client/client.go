package client

import (
	"cmp"
	"context"
	"crypto/md5"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/databricks/cli/internal/build"
	"github.com/databricks/cli/libs/auth"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/httptransport"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/ssh/internal/openssh"
	"github.com/databricks/cli/libs/ssh/internal/tailwriter"
	"github.com/databricks/cli/libs/ssh/internal/vscode"
	sshWorkspace "github.com/databricks/cli/libs/ssh/internal/workspace"
	"github.com/databricks/cli/libs/ssh/keys"
	"github.com/databricks/cli/libs/ssh/proxy"
	"github.com/databricks/cli/libs/ssh/sshconfig"
	"github.com/databricks/cli/libs/telemetry"
	"github.com/databricks/cli/libs/telemetry/protos"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/retries"
	"github.com/databricks/databricks-sdk-go/service/compute"
	"github.com/databricks/databricks-sdk-go/service/environments"
	"github.com/databricks/databricks-sdk-go/service/files"
	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/databricks/databricks-sdk-go/service/settingsv2"
	"github.com/databricks/databricks-sdk-go/service/workspace"
	"github.com/gorilla/websocket"
)

//go:embed ssh-server-bootstrap.py
var sshServerBootstrapScript string

var errServerMetadata = errors.New("server metadata error")

// portFwdServerlessSetting is the workspace setting an administrator turns off to disable port
// forwarding to serverless compute, which the tunnel needs.
const portFwdServerlessSetting = "port_fwd_serverless_enabled"

var errPortForwardingDisabled = errors.New("port forwarding to serverless compute is disabled for this workspace " +
	"(setting " + portFwdServerlessSetting + "), and the SSH tunnel needs it. " +
	"Ask a workspace or account admin to enable it, or connect to a dedicated cluster with --cluster")

// errDriverProxyForbidden is a 403 from the driver proxy. Unlike the other non-200 responses, which a
// server that is still starting produces too, retrying cannot change it: the workspace forbids the
// connection, e.g. because an administrator disabled port forwarding to serverless compute.
var errDriverProxyForbidden = errors.New("the workspace refused the SSH tunnel connection")

var (
	connectionNameRegex  = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]*$`)
	acceleratorNameRegex = regexp.MustCompile(`^GPU_[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)
)

// Serverless environment versions used when --environment-version is not set. GPU stays on 4
// because the standard version 5 and 6 environments ship no torch on GPU.
const (
	DefaultCPUEnvironmentVersion = 5
	DefaultGPUEnvironmentVersion = 4
)

const (
	sshServerTaskKey         = sshWorkspace.SSHServerTaskKey
	serverlessEnvironmentKey = "ssh_tunnel_serverless"
	minEnvironmentVersion    = 4
)

// How long, and how often, waitForSubmittedServer polls for the metadata of the server it
// submitted. Package-level vars so tests can shorten them.
var (
	serverMetadataTimeout      = 5 * time.Minute
	serverMetadataPollInterval = 2 * time.Second
)

// acceleratorProvisioningNotice maps a GPU accelerator type to the upfront notice
// shown while its serverless compute is provisioned. Latencies vary widely by type
// (a single A10 is acquired in minutes; an 8xH100 node is ~10 min at P50 and can
// exceed 30 min at P90), so the wording is tuned per type to set expectations
// accurately. Types absent from this map fall back to a generic message.
var acceleratorProvisioningNotice = map[string]string{
	"GPU_1xA10":  "Provisioning GPU_1xA10 compute. This usually takes a few minutes and may take longer when capacity is constrained.",
	"GPU_8xH100": "Provisioning GPU_8xH100 compute. This typically takes around 10 minutes and can exceed 30 minutes when capacity is constrained.",
}

type ClientOptions struct {
	// Id of the cluster to connect to (for dedicated clusters)
	ClusterID string
	// The node of a multi-node AI Runtime session to connect to, numbered from 0. A server that
	// predates multi-node sessions has only node 0.
	Node int
	// Called once the server is up, when its session has more than one node, to pick Node.
	// Client-side only: not part of the ProxyCommand, which carries the node picked.
	ChooseNode func(ctx context.Context, nodeCount int) (int, error)
	// Connection name (for serverless compute). Used as unique identifier instead of ClusterID.
	ConnectionName string
	// GPU accelerator type (for serverless compute)
	Accelerator string
	// AcceleratorPoolID is the GPU pool the server job is scheduled on. Serverless GPU only.
	AcceleratorPoolID string
	// Delay before shutting down the server after the last client disconnects
	ShutdownDelay time.Duration
	// Maximum number of SSH clients
	MaxClients int
	// Indicates that the CLI runs as a ProxyCommand - it should establish ws connection
	// to the cluster and proxy all traffic through stdin/stdout.
	// In the non proxy mode the CLI spawns an ssh client with the ProxyCommand config.
	ProxyMode bool
	// Open remote IDE window with a specific ssh config (empty, 'vscode', or 'cursor')
	IDE string
	// Remote folder the IDE opens and the interactive shell starts in. Empty means the user's
	// workspace home folder (/Workspace/Users/<user>/). Client-side only: not part of the ProxyCommand.
	Folder string
	// Expected format: "<user_name>,<port>,<cluster_id>".
	// If present, the CLI won't attempt to start the server.
	ServerMetadata string
	// How often the CLI should reconnect to the server with new auth.
	HandoverTimeout time.Duration
	// How often the CLI pings the tunnel websocket to keep an idle session alive.
	KeepaliveInterval time.Duration
	// Max amount of time the server process is allowed to live
	ServerTimeout time.Duration
	// MaxClientsSet, ShutdownDelaySet and ServerTimeoutSet report whether the user set
	// --max-clients, --shutdown-delay and --server-timeout. Only those are compared with a running
	// server's settings; the others accept whatever is running. Client-side only: not part of the
	// ProxyCommand, whose parse sets them again.
	MaxClientsSet    bool
	ShutdownDelaySet bool
	ServerTimeoutSet bool
	// Max amount of time to wait for the SSH server task to reach RUNNING state
	TaskStartupTimeout time.Duration
	// Directory for local SSH tunnel development releases.
	// If not present, the CLI will use github releases with the current version.
	ReleasesDir string
	// Directory for local SSH keys. Defaults to ~/.databricks/ssh-tunnel-keys
	SSHKeysDir string
	// Directory for the known hosts files the CLI maintains for tunnel connections.
	// Defaults to ~/.databricks/ssh-tunnel-known-hosts. The file within it is always named
	// after the session, so this relocates a directory the CLI owns and rewrites; it never
	// names a file to overwrite.
	KnownHostsDir string
	// Client public key name located in the ssh-tunnel secrets scope.
	ClientPublicKeyName string
	// Client private key name located in the ssh-tunnel secrets scope.
	ClientPrivateKeyName string
	// Server public key name located in the ssh-tunnel secrets scope. The server publishes
	// its host key there; the client pins it so ssh can verify the server.
	ServerPublicKeyName string
	// If true, the CLI will attempt to start the cluster if it is not running.
	AutoStartCluster bool
	// Optional auth profile name. If present, will be added as --profile flag to the ProxyCommand while spawning ssh client.
	Profile string
	// Additional arguments to pass to the SSH client in the non proxy mode.
	AdditionalArgs []string
	// Liteswap header value for traffic routing (dev/test only).
	Liteswap string
	// If true, skip checking and updating IDE settings.
	SkipSettingsCheck bool
	// Environment version for serverless compute.
	EnvironmentVersion int
	// Base environment for serverless compute. Accepts an env.yaml path (leading "/"),
	// a "workspace-base-environments/..." resource ID, or a bare display name resolved
	// against the workspace base environments. Maps to compute.Environment.BaseEnvironment.
	BaseEnvironment string
	// If true, skip confirmation prompts for IDE extension install and IDE settings updates.
	AutoApprove bool
	// Id of the usage policy to use for the serverless SSH server job. Serverless only.
	UsagePolicyID string
	// Whether detached processes prevent idle shutdown of the SSH server. Bounded by --server-timeout.
	KeepDetachedProcesses bool
	// ExternalServerCheck makes the client wait for a server it did not start (an AIR interactive
	// run) instead of submitting one; an error means that server will never come up. The first
	// metadata under the connection name is accepted, so a name is reused only for a name read
	// back from a run that is still up and was started by the caller. Serverless only.
	// A non-empty status says what the wait is for: on a terminal it replaces the spinner text,
	// otherwise each new status is printed as a line. An empty status shows the default text once
	// a fetch finds no server.
	ExternalServerCheck func(ctx context.Context) (status string, err error)
	// Bounds the wait for an external server, including its run's wait for compute.
	ExternalServerTimeout time.Duration
	// The CLI version the external server runs, which names its metadata folder. Empty means this
	// CLI's version. A reconnect's server runs the version that submitted it, so it sets this.
	ServerVersion string
	// The external server was started by an earlier session, which stored the key pair the server
	// authorized: Run reads that scope and pair and creates neither, and telemetry counts the
	// attach as a reconnect. A first session leaves it unset and adopts the scope it just created.
	Reconnect bool
	// In proxy mode, the time until which startup steps that fail because the network is
	// unreachable are retried. Zero disables the retries. Not part of the ProxyCommand.
	StartupDeadline time.Time
}

// validateExternalServer replaces Validate's rules, which are for the job this client submits.
func (o *ClientOptions) validateExternalServer() error {
	if o.ClusterID != "" || o.ConnectionName == "" {
		return errors.New("an externally started SSH server needs a connection name and no cluster")
	}
	if !connectionNameRegex.MatchString(o.ConnectionName) {
		return fmt.Errorf("connection name %q must consist of letters, numbers, dashes, and underscores", o.ConnectionName)
	}
	if o.IDE != "" && o.IDE != vscode.VSCodeOption && o.IDE != vscode.CursorOption {
		return fmt.Errorf("invalid IDE value: %q, expected %q or %q", o.IDE, vscode.VSCodeOption, vscode.CursorOption)
	}
	if o.ExternalServerTimeout <= 0 {
		return errors.New("an externally started SSH server needs a positive ExternalServerTimeout")
	}
	return nil
}

func (o *ClientOptions) Validate() error {
	if o.Node < 0 {
		return fmt.Errorf("--node must not be negative, got %d", o.Node)
	}
	if o.ExternalServerCheck != nil {
		return o.validateExternalServer()
	}
	if !o.ProxyMode && o.ClusterID == "" && o.ConnectionName == "" {
		return errors.New("please provide --cluster flag with the cluster ID, or --name flag with the connection name (for serverless compute)")
	}
	if o.Accelerator != "" && o.ConnectionName == "" {
		return errors.New("--accelerator flag can only be used with serverless compute (--name flag)")
	}
	if o.UsagePolicyID != "" && o.ClusterID != "" {
		return errors.New("--usage-policy-id flag can only be used with serverless compute (--name flag)")
	}
	// The accelerator is interpolated into the ProxyCommand. Enforce
	// a safe shape; the backend validates available GPU types and environment versions,
	// so new GPU types need no CLI change.
	if o.Accelerator != "" && !acceleratorNameRegex.MatchString(o.Accelerator) {
		return fmt.Errorf("invalid accelerator value %q: expected a GPU type name such as GPU_1xA10 (1-64 characters after GPU_: letters, numbers, dashes and underscores)", o.Accelerator)
	}
	if o.AcceleratorPoolID != "" {
		if !o.IsServerlessMode() || o.Accelerator == "" {
			return errors.New("--accelerator-pool-id can only be used with serverless GPU compute (--name and --accelerator=GPU_<type>)")
		}
		if !acceleratorPoolIDRegex().MatchString(o.AcceleratorPoolID) {
			return fmt.Errorf("invalid --accelerator-pool-id value %q: must start with a letter or number and contain only letters, numbers, dots, dashes and underscores", o.AcceleratorPoolID)
		}
	}
	if o.ConnectionName != "" && !connectionNameRegex.MatchString(o.ConnectionName) {
		return fmt.Errorf("connection name %q must consist of letters, numbers, dashes, and underscores", o.ConnectionName)
	}
	if o.IDE != "" && o.IDE != vscode.VSCodeOption && o.IDE != vscode.CursorOption {
		return fmt.Errorf("invalid IDE value: %q, expected %q or %q", o.IDE, vscode.VSCodeOption, vscode.CursorOption)
	}
	// The folder is a path on the Linux compute, so check it with path, not filepath: on a
	// Windows client filepath.IsAbs rejects "/Workspace/...".
	if o.Folder != "" && !path.IsAbs(o.Folder) {
		return fmt.Errorf("--folder must be an absolute path on the remote compute, got %q", o.Folder)
	}
	// A remote command is passed to ssh verbatim and never changes directory, so --folder
	// would be silently ignored. With --ide the remote command is unused and the folder applies.
	if o.Folder != "" && len(o.AdditionalArgs) > 0 && o.IDE == "" {
		return errors.New("--folder cannot be used with a remote command; it applies to the interactive shell and --ide")
	}
	if o.EnvironmentVersion != 0 && o.EnvironmentVersion < minEnvironmentVersion {
		return fmt.Errorf("environment version must be >= %d, got %d", minEnvironmentVersion, o.EnvironmentVersion)
	}
	// base_environment and environment_version are mutually exclusive in the SDK,
	// and a custom base environment only applies to serverless compute.
	if o.BaseEnvironment != "" && o.EnvironmentVersion > 0 {
		return errors.New("--base-environment cannot be used together with --environment-version")
	}
	if o.BaseEnvironment != "" && o.ClusterID != "" {
		return errors.New("--base-environment can only be used with serverless compute")
	}
	if o.EnvironmentVersion > 0 && o.ClusterID != "" {
		return errors.New("--environment-version can only be used with serverless compute")
	}
	// A server started with fewer than one client slot rejects every connection with an
	// opaque websocket handshake failure, so catch it here instead.
	if o.MaxClients < 1 {
		return fmt.Errorf("--max-clients must be at least 1, got %d", o.MaxClients)
	}
	// The submitted job carries this as timeout_seconds, a whole number of seconds, and 0 means
	// "no timeout" in the Jobs API. So every value below one second - not just zero - truncates
	// to an unbounded run instead of the short-lived server that was asked for.
	if o.ServerTimeout < time.Second {
		return fmt.Errorf("--server-timeout must be at least 1s, got %s", o.ServerTimeout)
	}
	// The server only starts counting down the shutdown delay once the last client leaves, so a
	// delay longer than the server's lifetime can never elapse.
	if o.ShutdownDelay > o.ServerTimeout {
		return fmt.Errorf("--shutdown-delay (%s) cannot be longer than --server-timeout (%s)", o.ShutdownDelay, o.ServerTimeout)
	}
	return nil
}

// GenerateDefaultConnectionName creates a deterministic connection name from
// the workspace host, accelerator type, and environment. The name includes
// a hash so that different workspaces produce different names (avoiding SSH
// known_hosts conflicts). The environment is folded into the hash because a
// serverless server bakes in its environment at startup: distinct environments
// must map to distinct connection names so they don't reuse each other's server.
// An environmentVersion of 0 stands for the default of the compute type. A pool is hashed in only when set.
func GenerateDefaultConnectionName(host, accelerator, baseEnvironment string, environmentVersion int, acceleratorPoolID string) string {
	// The version is hashed even when it is the default, so bumping
	// DefaultCPUEnvironmentVersion or DefaultGPUEnvironmentVersion intentionally
	// moves users of that compute type to a new server.
	var hashInput string
	switch {
	case baseEnvironment != "":
		hashInput = host + "\x00" + baseEnvironment
	default:
		// The key keeps a version from hashing like a base environment
		// whose name is that number.
		version := cmp.Or(environmentVersion, defaultEnvironmentVersion(accelerator))
		hashInput = host + "\x00environment_version=" + strconv.Itoa(version)
	}
	if acceleratorPoolID != "" {
		hashInput += "\x00accelerator_pool_id=" + acceleratorPoolID
	}
	// Keep the original CPU and GPU names so reconnects find existing servers.
	var label string
	switch accelerator {
	case "":
		label = "cpu"
	case "GPU_1xA10":
		label = "gpu-1xa10"
	case "GPU_8xH100":
		label = "gpu-8xh100"
	default:
		// Hash the exact spelling and keep the user-prefixed secret scope short.
		h := sha256.Sum256([]byte(hashInput + "\x00" + accelerator))
		return "databricks-gpu-" + hex.EncodeToString(h[:8])
	}
	h := md5.Sum([]byte(hashInput))
	return "databricks-" + label + "-" + hex.EncodeToString(h[:4])
}

func (o *ClientOptions) IsServerlessMode() bool {
	return o.ClusterID == "" && o.ConnectionName != ""
}

// submittedEnvironmentVersion returns the serverless environment version the server job is
// submitted with, or 0 when it sets none: dedicated clusters have no environment, and a custom
// base environment carries its own version.
func (o *ClientOptions) submittedEnvironmentVersion() int {
	if !o.IsServerlessMode() || o.BaseEnvironment != "" {
		return 0
	}
	return cmp.Or(o.EnvironmentVersion, defaultEnvironmentVersion(o.Accelerator))
}

// defaultEnvironmentVersion returns the serverless environment version used when
// --environment-version is not set.
func defaultEnvironmentVersion(accelerator string) int {
	if accelerator != "" {
		return DefaultGPUEnvironmentVersion
	}
	return DefaultCPUEnvironmentVersion
}

// SessionIdentifier returns the unique identifier for the session.
// For dedicated clusters, this is the cluster ID. For serverless, this is the connection name.
func (o *ClientOptions) SessionIdentifier() string {
	if o.IsServerlessMode() {
		return o.ConnectionName
	}
	return o.ClusterID
}

// FormatMetadata formats the server metadata string for use in ProxyCommand.
// Returns empty string if userName is empty or serverPort is zero.
func FormatMetadata(userName string, serverPort int, clusterID string) string {
	if userName == "" || serverPort == 0 {
		return ""
	}
	if clusterID != "" {
		return fmt.Sprintf("%s,%d,%s", userName, serverPort, clusterID)
	}
	return fmt.Sprintf("%s,%d", userName, serverPort)
}

// ToProxyCommand generates the ProxyCommand string for SSH config.
// This method serializes the ClientOptions into a command-line invocation that will
// be parsed back into ClientOptions when the SSH ProxyCommand is executed.
func (o *ClientOptions) ToProxyCommand() (string, error) {
	executablePath, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("failed to get current executable path: %w", err)
	}

	var proxyCommand string
	if o.IsServerlessMode() {
		proxyCommand = fmt.Sprintf("%q ssh connect --proxy --name=%s --shutdown-delay=%s",
			executablePath, o.ConnectionName, o.ShutdownDelay.String())
		if o.Accelerator != "" {
			proxyCommand += " --accelerator=" + o.Accelerator
		}
		// Carried here so the pool survives IDE reconnects, which rerun the ProxyCommand.
		if o.AcceleratorPoolID != "" {
			proxyCommand += " --accelerator-pool-id=" + o.AcceleratorPoolID
		}
		if o.UsagePolicyID != "" {
			proxyCommand += " --usage-policy-id=" + o.UsagePolicyID
		}
	} else {
		proxyCommand = fmt.Sprintf("%q ssh connect --proxy --cluster=%s --auto-start-cluster=%t --shutdown-delay=%s",
			executablePath, o.ClusterID, o.AutoStartCluster, o.ShutdownDelay.String())
	}
	if o.KeepDetachedProcesses {
		proxyCommand += " --keep-detached-processes"
	}
	if o.Node > 0 {
		proxyCommand += " --node=" + strconv.Itoa(o.Node)
	}

	// Both of these are fixed when the server job is submitted, and for a host configured by
	// `ssh setup` the submitting invocation is always the ProxyCommand, so they have to be
	// carried here or the user's choice is lost. Zero means "not set": the receiving command
	// then applies its own flag default.
	if o.MaxClients > 0 {
		proxyCommand += " --max-clients=" + strconv.Itoa(o.MaxClients)
	}

	if o.ServerTimeout > 0 {
		proxyCommand += " --server-timeout=" + o.ServerTimeout.String()
	}

	if o.ServerMetadata != "" {
		proxyCommand += " --metadata=" + o.ServerMetadata
	}

	if o.HandoverTimeout > 0 {
		proxyCommand += " --handover-timeout=" + o.HandoverTimeout.String()
	}

	if o.Profile != "" {
		proxyCommand += " --profile=" + o.Profile
	}

	if o.Liteswap != "" {
		proxyCommand += " --liteswap=" + o.Liteswap
	}

	if o.EnvironmentVersion > 0 {
		proxyCommand += " --environment-version=" + strconv.Itoa(o.EnvironmentVersion)
	}

	if o.BaseEnvironment != "" {
		// Shell-quote the value: this command is persisted as an OpenSSH ProxyCommand
		// and executed via the shell, and base environments accept user-controlled
		// display names/paths that may contain spaces or shell metacharacters.
		// Single-quoting (unlike strconv.Quote's double quotes) prevents any expansion.
		proxyCommand += " --base-environment=" + shellSingleQuote(o.BaseEnvironment)
	}

	return proxyCommand, nil
}

// cancelOnSignal cancels ctx on the first signal from sigCh. In proxy mode a SIGHUP, which ssh
// sends its ProxyCommand on every exit, only goes to the debug log; any other signal prints
// "Received termination signal". It returns once ctx is done.
func cancelOnSignal(ctx context.Context, sigCh <-chan os.Signal, proxyMode bool, cancel context.CancelFunc) {
	select {
	case sig := <-sigCh:
		if proxyMode && sig == syscall.SIGHUP {
			// The ProxyCommand's stderr is the user's terminal. Other hangups (ssh killed,
			// terminal closed) can't be told apart, so they are quiet too.
			log.Debugf(ctx, "ProxyCommand received %s, cleaning up", sig)
		} else {
			cmdio.LogString(ctx, "Received termination signal, cleaning up...")
		}
		cancel()
	case <-ctx.Done():
	}
}

func Run(ctx context.Context, client *databricks.WorkspaceClient, opts ClientOptions) (retErr error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGHUP, syscall.SIGTERM)
	// Stopped before cancel runs, so after an in-process Attach returns, Ctrl-C ends the CLI
	// again during the caller's own cleanup.
	defer signal.Stop(sigCh)
	go cancelOnSignal(ctx, sigCh, opts.ProxyMode, cancel)

	// Report the outcome of every path below, so a failure is attributable to the step that
	// caused it. Registered before the first early return -- in particular before the IDE
	// preconditions, which fail fast on a permanent per-machine condition and are the failures
	// most worth measuring. Each failing step sets outcome.errorCategory; the returned error is
	// picked up here via the named return.
	outcome := connectOutcome{isReconnect: isReconnectAttach(opts)}
	// Whether a session started: the IDE launched or the ssh process started.
	sessionStarted := false
	collectLocalSSHClient := startLocalSSHClientProbe(ctx)
	defer func() {
		// Whoever started an external server needs to know if nobody connected, to stop it.
		if retErr != nil && !sessionStarted && opts.ExternalServerCheck != nil {
			retErr = notConnectedError{retErr}
		}
		outcome.err = retErr
		// A canceled context is the only trace a Ctrl-C leaves: exec.CommandContext kills the
		// child and reports *exec.ExitError, which does not wrap context.Canceled, so a step
		// that shells out cannot recognize the interruption itself. This defer is registered
		// after `defer cancel()` and so runs before it (LIFO), which means ctx is canceled
		// here only by the signal handler or the caller, never by Run's own cleanup.
		outcome.ctxErr = ctx.Err()
		outcome.localClient = collectLocalSSHClient()
		logSshTunnelEvent(ctx, opts, outcome)
	}()

	sessionID := opts.SessionIdentifier()
	if sessionID == "" {
		return errors.New("either --cluster or --name must be provided")
	}

	if !opts.ProxyMode {
		cmdio.LogString(ctx, fmt.Sprintf("Connecting to %s...", sessionID))
	}

	// An external server's caller ran these checks before it started the server.
	if opts.ExternalServerCheck == nil {
		if category, err := checkLocalPreconditions(ctx, client, opts); err != nil {
			outcome.errorCategory = category
			outcome.sshExtensionInstallFailure = sshExtensionInstallFailureOf(err)
			return err
		}
	}

	// A direct `connect --cluster` bypasses `ssh setup`, which is where the access mode is
	// normally validated, so validate it here too. Proxy mode is skipped because its
	// ProxyCommand was generated by `setup` (already validated), and re-checking would add a
	// Clusters.Get on every (re)connection. Serverless has no cluster to inspect.
	if !opts.ProxyMode && !opts.IsServerlessMode() {
		if err := ValidateClusterAccess(ctx, client, opts.ClusterID); err != nil {
			outcome.errorCategory = protos.SshTunnelErrorCategoryClusterAccessDenied
			return err
		}
	}

	// Only check cluster state for dedicated clusters
	if !opts.IsServerlessMode() {
		cmdio.LogString(ctx, "Checking cluster state...")
		// The first attempt waits for the cluster to start as long as it takes. A retry after an
		// offline failure ends at the startup deadline, like every retry.
		err := RetryWhileOffline(ctx, opts.StartupDeadline, func(ctx context.Context) error {
			return checkClusterState(ctx, client, opts.ClusterID, opts.AutoStartCluster)
		})
		if err != nil {
			outcome.errorCategory = protos.SshTunnelErrorCategoryClusterStartFailed
			return err
		}
	}

	var secretScopeName string
	err := RetryWhileOffline(ctx, opts.StartupDeadline, func(ctx context.Context) error {
		var err error
		// A reconnect's server authorized the pair its session stored, so the reconnect adopts the
		// scope and reads that pair: a scope or pair made here would be refused by the server.
		if reattachesExternalServer(opts) {
			secretScopeName, err = keys.ExistingKeysSecretScope(ctx, client, sessionID)
		} else {
			secretScopeName, err = keys.CreateKeysSecretScope(ctx, client, sessionID, opts.IsServerlessMode())
		}
		return err
	})
	if err != nil {
		outcome.errorCategory = protos.SshTunnelErrorCategorySecretScopeFailed
		if reattachesExternalServer(opts) {
			return fmt.Errorf("failed to read the session's secret scope: %w", err)
		}
		return fmt.Errorf("failed to create secret scope: %w", err)
	}

	var privateKeyBytes, publicKeyBytes []byte
	err = RetryWhileOffline(ctx, opts.StartupDeadline, func(ctx context.Context) error {
		var err error
		if reattachesExternalServer(opts) {
			privateKeyBytes, publicKeyBytes, err = keys.ExistingSSHKeyPairFromSecrets(ctx, client, secretScopeName, opts.ClientPrivateKeyName, opts.ClientPublicKeyName)
		} else {
			privateKeyBytes, publicKeyBytes, err = keys.CheckAndGenerateSSHKeyPairFromSecrets(ctx, client, secretScopeName, opts.ClientPrivateKeyName, opts.ClientPublicKeyName)
		}
		return err
	})
	if err != nil {
		outcome.errorCategory = protos.SshTunnelErrorCategoryKeyGenerationFailed
		if reattachesExternalServer(opts) {
			return fmt.Errorf("failed to read the session's SSH key pair from secrets: %w", err)
		}
		return fmt.Errorf("failed to get or generate SSH key pair from secrets: %w", err)
	}

	keyPath, err := keys.GetLocalSSHKeyPath(ctx, sessionID, opts.SSHKeysDir)
	if err != nil {
		outcome.errorCategory = protos.SshTunnelErrorCategoryKeyGenerationFailed
		return fmt.Errorf("failed to get local keys folder: %w", err)
	}

	err = keys.SaveSSHKeyPair(keyPath, privateKeyBytes, publicKeyBytes)
	if err != nil {
		outcome.errorCategory = protos.SshTunnelErrorCategoryKeyGenerationFailed
		return fmt.Errorf("failed to save SSH key pair locally: %w", err)
	}
	log.Infof(ctx, "Using SSH key: %s", keyPath)
	log.Infof(ctx, "Secrets scope: %s, key name: %s", secretScopeName, opts.ClientPublicKeyName)

	var userName string
	var serverPort int
	var clusterID string

	version := serverVersion(opts)

	if opts.ServerMetadata == "" {
		// An external server's caller uploaded the binaries before it started the server.
		if opts.ExternalServerCheck == nil {
			err := UploadTunnelReleasesWithProgress(ctx, client, version, opts.ReleasesDir, opts.StartupDeadline)
			if err != nil {
				outcome.errorCategory = protos.SshTunnelErrorCategoryBinaryUploadFailed
				outcome.binaryUploadStep, outcome.binaryUploadError = binaryUploadFailure(err)
				return err
			}
		}
		serverStartTime := time.Now()
		userName, serverPort, clusterID, err = ensureSSHServerIsRunning(ctx, client, version, secretScopeName, opts)
		if err != nil {
			switch {
			case errors.Is(err, errDriverProxyForbidden):
				outcome.errorCategory = protos.SshTunnelErrorCategoryDriverProxyForbidden
			case errors.Is(err, errServerEnvironmentMismatch):
				// Left as UNKNOWN on purpose: the server is up and reachable, the request just
				// conflicts with it, so an environment mismatch is not a server start timeout.
			default:
				outcome.errorCategory = protos.SshTunnelErrorCategoryServerStartTimeout
				if startErr, ok := errors.AsType[*serverStartError](err); ok {
					outcome.serverStartFailure = startErr.reason
				}
			}
			return fmt.Errorf("failed to ensure that ssh server is running: %w", err)
		}
		outcome.serverStartTimeMs = time.Since(serverStartTime).Milliseconds()
	} else {
		// The failures below are left to fall through to UNKNOWN on purpose: --metadata is a
		// hidden flag whose value we generated ourselves in ToProxyCommand, so a parse failure
		// here is a CLI bug rather than a per-environment blocker. Attributing them to
		// SERVER_START_TIMEOUT would pollute the bucket that tracks unreachable servers.
		// Metadata format: "<user_name>,<port>,<cluster_id>"
		metadata := strings.Split(opts.ServerMetadata, ",")
		if len(metadata) < 2 {
			return fmt.Errorf("invalid metadata: %s, expected format: <user_name>,<port>[,<cluster_id>]", opts.ServerMetadata)
		}
		userName = metadata[0]
		if userName == "" {
			return fmt.Errorf("remote user name is empty in the metadata: %s", opts.ServerMetadata)
		}
		serverPort, err = strconv.Atoi(metadata[1])
		if err != nil {
			return fmt.Errorf("cannot parse port from metadata: %s, %w", opts.ServerMetadata, err)
		}
		if len(metadata) >= 3 {
			clusterID = metadata[2]
		} else {
			clusterID = opts.ClusterID
		}
	}

	// For serverless mode, we need the cluster ID from metadata for Driver Proxy connections
	if opts.IsServerlessMode() && clusterID == "" {
		return errors.New("cluster ID is required for serverless connections but was not found in metadata")
	}

	log.Infof(ctx, "Remote user name: %s", userName)
	log.Infof(ctx, "Server port: %d", serverPort)
	if opts.IsServerlessMode() {
		log.Infof(ctx, "Cluster ID (from serverless job): %s", clusterID)
	}

	// Pin the running server's host key for this session name. In proxy mode this happens
	// before the tunnel carries a single byte, so it is in place well before the ssh client
	// that spawned us verifies the key during the key exchange.
	var knownHostsPath string
	err = RetryWhileOffline(ctx, opts.StartupDeadline, func(ctx context.Context) error {
		var err error
		knownHostsPath, err = pinServerHostKey(ctx, client, sessionID, secretScopeName, opts)
		return err
	})
	if err != nil {
		outcome.errorCategory = protos.SshTunnelErrorCategoryKeyGenerationFailed
		return err
	}

	// The node is picked, or checked against the session's node count, before ssh starts, so a
	// node out of range fails with the count rather than as a closed connection.
	if !opts.ProxyMode && (opts.Node > 0 || opts.ChooseNode != nil) {
		if category, err := pickNode(ctx, client, clusterID, serverPort, &opts); err != nil {
			outcome.errorCategory = category
			return err
		}
	}

	if !opts.ProxyMode {
		cmdio.LogString(ctx, "Connected!")
	}

	// The tunnel is up from here on. A later non-zero exit belongs to the SSH client or the
	// user's own remote command, so it is not counted as a connection failure.
	outcome.isSuccess = true

	if opts.ProxyMode {
		proxyErr := runSSHProxy(ctx, client, serverPort, clusterID, opts)
		// isSuccess stays true - the tunnel was established - so the category is what says
		// whether the session ran to completion or was cut short, and why. Without it a
		// mid-session drop is indistinguishable from a clean exit in telemetry.
		outcome.errorCategory = proxySessionEndCategory(proxyErr)
		return proxyErr
	} else if opts.IDE != "" {
		// Launching the IDE is runIDE's last step, so any error it returns means nobody connected.
		return runIDE(ctx, client, userName, keyPath, knownHostsPath, serverPort, clusterID, opts)
	} else {
		log.Infof(ctx, "Additional SSH arguments: %v", opts.AdditionalArgs)
		ran, err := spawnSSHClient(ctx, client, userName, keyPath, knownHostsPath, serverPort, clusterID, opts)
		sessionStarted = ran
		return err
	}
}

// sshExtensionInstallFailureOf returns why the Remote SSH extension install failed, or zero when
// err is not an install failure. Set only alongside an IDE_SSH_EXTENSION_INSTALL_FAILED category.
func sshExtensionInstallFailureOf(err error) protos.SshTunnelExtensionInstallFailure {
	if installErr, ok := errors.AsType[*vscode.InstallError](err); ok {
		return installErr.Reason
	}
	return ""
}

// checkLocalPreconditions returns the telemetry category of the check that failed.
func checkLocalPreconditions(ctx context.Context, client *databricks.WorkspaceClient, opts ClientOptions) (protos.SshTunnelErrorCategory, error) {
	// Skipped when reconnecting with --metadata (the ProxyCommand child): the server is already
	// running, so there is no compute left to spare, and every IDE reconnect would repeat the read.
	if opts.IsServerlessMode() && opts.ServerMetadata == "" {
		if err := checkPortForwardingToServerless(ctx, client); err != nil {
			return protos.SshTunnelErrorCategoryPortForwardingDisabled, err
		}
	}

	if opts.IDE != "" && !opts.ProxyMode {
		if err := vscode.CheckIDECommand(ctx, opts.IDE); err != nil {
			return ideCommandErrorCategory(err), err
		}
		if err := vscode.CheckIDESSHExtension(ctx, opts.IDE, opts.AutoApprove); err != nil {
			return sshExtensionErrorCategory(err), err
		}
	}

	// Checked before the run is submitted for the host of opts.Node (the session's, when the node
	// is still to pick), so a failure costs no compute; Run re-checks a node picked later.
	return checkIDESettings(ctx, opts)
}

// checkIDESettings checks and updates the IDE settings of the host the IDE window opens, and
// returns the telemetry category of a failure.
func checkIDESettings(ctx context.Context, opts ClientOptions) (protos.SshTunnelErrorCategory, error) {
	// Check and update IDE settings for serverless mode, where we must set up
	// desired server ports (or socket connection mode) for the connection to go through
	// (as the majority of the localhost ports on the remote side are blocked by iptable rules).
	// Plus the platform (always linux), and extensions (python and jupyter), to make the initial experience smoother.
	if opts.IDE != "" && opts.IsServerlessMode() && !opts.ProxyMode && !opts.SkipSettingsCheck {
		// Keyed by the host the IDE window opens, which is a node's own alias for a node other than 0.
		err := vscode.CheckAndUpdateSettings(ctx, opts.IDE, opts.hostAlias(), opts.AutoApprove)
		// A Ctrl-C at the settings prompt: the abandoned prompt still reads stdin, so asking again
		// below would wait for Enter.
		if err != nil && ctx.Err() != nil {
			return protos.SshTunnelErrorCategoryIDESettingsUpdateDeclined, ctx.Err()
		}
		if err != nil {
			cmdio.LogString(ctx, fmt.Sprintf("Failed to update IDE settings: %v", err))
			cmdio.LogString(ctx, vscode.GetManualInstructions(opts.IDE, opts.hostAlias()))
			cmdio.LogString(ctx, "Use --skip-settings-check to bypass IDE settings verification.")
			if opts.AutoApprove {
				return protos.SshTunnelErrorCategoryIDESettingsUpdateDeclined, fmt.Errorf("aborted: IDE settings need to be updated manually: %w", err)
			}
			shouldProceed, promptErr := cmdio.AskYesOrNo(ctx, "Do you want to proceed with the connection?")
			if promptErr != nil {
				return protos.SshTunnelErrorCategoryIDESettingsUpdateDeclined, fmt.Errorf("failed to prompt user: %w", promptErr)
			}
			if !shouldProceed {
				return protos.SshTunnelErrorCategoryIDESettingsUpdateDeclined, errors.New("aborted: IDE settings need to be updated manually, user declined to proceed")
			}
		}
	}
	return "", nil
}

// pinServerHostKey records the running server's host key as the entry ssh accepts for this
// session, and returns the path of the known_hosts file it wrote.
//
// The server publishes its host key to the session's secret scope when it starts and reuses
// it for every sshd it launches, which makes the scope the authority on the key. Reading it
// here replaces whatever was recorded for this session name before, so a key left by an
// earlier instance - or by the same name in another workspace, since a name is unique only
// within one - can no longer fail an otherwise valid connection.
func pinServerHostKey(ctx context.Context, client *databricks.WorkspaceClient, sessionID, secretScopeName string, opts ClientOptions) (string, error) {
	knownHostsPath, err := sshconfig.GetKnownHostsPath(ctx, sessionID, opts.KnownHostsDir)
	if err != nil {
		return "", err
	}

	publicKey, err := keys.GetSecret(ctx, client, secretScopeName, opts.ServerPublicKeyName)
	if err != nil {
		return "", fmt.Errorf("failed to read the SSH server host key: %w", err)
	}

	if err := sshconfig.PinHostKey(knownHostsPath, sessionID, publicKey); err != nil {
		return "", err
	}

	log.Infof(ctx, "Pinned the SSH server host key for %s in %s", sessionID, knownHostsPath)
	return knownHostsPath, nil
}

func runIDE(ctx context.Context, client *databricks.WorkspaceClient, userName, keyPath, knownHostsPath string, serverPort int, clusterID string, opts ClientOptions) error {
	connectionName := opts.hostAlias()
	if opts.SessionIdentifier() == "" {
		return errors.New("connection name is required for IDE integration")
	}

	// Open the workspace home folder unless --folder names another one.
	remotePath := opts.Folder
	if remotePath == "" {
		currentUser, err := client.CurrentUser.Me(ctx, iam.MeRequest{})
		if err != nil {
			return fmt.Errorf("failed to get current user: %w", err)
		}
		remotePath = "/Workspace/Users/" + currentUser.UserName + "/"
	}

	// Ensure SSH config entry exists
	configPath, err := sshconfig.GetMainConfigPath(ctx)
	if err != nil {
		return fmt.Errorf("failed to get SSH config path: %w", err)
	}

	err = ensureSSHConfigEntry(ctx, configPath, connectionName, userName, keyPath, knownHostsPath, serverPort, clusterID, opts)
	if err != nil {
		return fmt.Errorf("failed to ensure SSH config entry: %w", err)
	}

	return vscode.LaunchIDE(ctx, opts.IDE, connectionName, remotePath)
}

func ensureSSHConfigEntry(ctx context.Context, configPath, hostName, userName, keyPath, knownHostsPath string, serverPort int, clusterID string, opts ClientOptions) error {
	// Ensure the Include directive exists in the main SSH config
	err := sshconfig.EnsureIncludeDirective(ctx, configPath)
	if err != nil {
		return err
	}

	// Generate ProxyCommand with server metadata
	optsWithMetadata := opts
	optsWithMetadata.ServerMetadata = FormatMetadata(userName, serverPort, clusterID)

	proxyCommand, err := optsWithMetadata.ToProxyCommand()
	if err != nil {
		return fmt.Errorf("failed to generate ProxyCommand: %w", err)
	}

	// The host key is pinned under the session ID (see pinServerHostKey), so emit it as
	// HostKeyAlias to keep the key lookup matching the pinned entry (DECO-27882). The host alias
	// is the session ID too, except for a node other than 0, which serves the same key.
	hostConfig := sshconfig.GenerateHostConfig(hostName, userName, keyPath, knownHostsPath, opts.SessionIdentifier(), proxyCommand)

	_, err = sshconfig.CreateOrUpdateHostConfig(ctx, hostName, hostConfig, true)
	if err != nil {
		return err
	}

	log.Infof(ctx, "Updated SSH config entry for '%s'", hostName)
	return nil
}

// serverMetadata describes a running SSH server, combining the persisted workspace
// metadata with the user name validated live via Driver Proxy.
type serverMetadata struct {
	Port     int
	UserName string
	// ClusterID required for Driver Proxy connections. For serverless it comes from the persisted metadata.
	ClusterID string
	// UsagePolicyID the server was started with, used to decide whether a running server can be reused.
	UsagePolicyID string
	// KeepDetachedProcesses the server's run was submitted with, used the same way as UsagePolicyID.
	KeepDetachedProcesses bool
	// BaseEnvironment, EnvironmentVersion and Accelerator the serverless run was submitted with,
	// used to reject a connection that asks for a different environment than the running server has.
	BaseEnvironment    string
	EnvironmentVersion int
	Accelerator        string
	// EnvironmentRecorded reports whether the server recorded the three fields above. When it
	// did not, their empty values say nothing about the server's environment.
	EnvironmentRecorded bool
	// AcceleratorPoolID is the pool the serverless run was submitted with.
	AcceleratorPoolID string
	// AcceleratorPoolRecorded is false when AcceleratorPoolID can't be trusted: the run did not
	// confirm the requested pool, or the metadata predates the field.
	AcceleratorPoolRecorded bool
	// JobRunID is the run that started the server, when it was started with a pool.
	JobRunID int64
	// MaxClients, ShutdownDelay and ServerTimeout the server's run was submitted with, used to
	// warn a connection that asks for different ones that the running server keeps its own.
	MaxClients    int
	ShutdownDelay time.Duration
	ServerTimeout time.Duration
	// LifecycleRecorded reports whether the server recorded the three fields above. When it did
	// not, their zero values say nothing about the server's settings.
	LifecycleRecorded bool
}

// getServerMetadata retrieves the server metadata from the workspace and validates it via Driver Proxy.
// sessionID is the unique identifier for the session (cluster ID for dedicated clusters, connection name for serverless).
// For dedicated clusters, clusterID should be the same as sessionID.
// For serverless, clusterID is read from the workspace metadata.
func getServerMetadata(ctx context.Context, client *databricks.WorkspaceClient, sessionID, clusterID, version, liteswap string) (serverMetadata, error) {
	wsMetadata, err := sshWorkspace.GetWorkspaceMetadata(ctx, client, version, sessionID)
	if err != nil {
		return serverMetadata{}, errors.Join(errServerMetadata, err)
	}
	log.Debugf(ctx, "Workspace metadata: %+v", wsMetadata)

	// For serverless mode, the cluster ID comes from the metadata
	effectiveClusterID := clusterID
	if wsMetadata.ClusterID != "" {
		effectiveClusterID = wsMetadata.ClusterID
	}

	if effectiveClusterID == "" {
		return serverMetadata{}, errors.Join(errServerMetadata, errors.New("cluster ID not available in metadata"))
	}

	req, err := newDriverProxyRequest(ctx, client, effectiveClusterID, wsMetadata.Port, "metadata", liteswap)
	if err != nil {
		return serverMetadata{}, err
	}
	log.Debugf(ctx, "Metadata URL: %s", req.URL)
	httpClient := &http.Client{Transport: httptransport.WithoutReadRetries(client.Config.HTTPTransport)}
	resp, err := httpClient.Do(req)
	if err != nil {
		return serverMetadata{}, err
	}
	defer resp.Body.Close()

	bodyBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return serverMetadata{}, err
	}
	log.Debugf(ctx, "Metadata response: %s", string(bodyBytes))
	log.Debugf(ctx, "Metadata response status code: %d", resp.StatusCode)

	if resp.StatusCode != http.StatusOK {
		return serverMetadata{}, metadataResponseError(resp.StatusCode, bodyBytes)
	}

	return serverMetadata{
		Port:                    wsMetadata.Port,
		UserName:                string(bodyBytes),
		ClusterID:               effectiveClusterID,
		UsagePolicyID:           wsMetadata.UsagePolicyID,
		KeepDetachedProcesses:   wsMetadata.KeepDetachedProcesses,
		BaseEnvironment:         wsMetadata.BaseEnvironment,
		EnvironmentVersion:      wsMetadata.EnvironmentVersion,
		Accelerator:             wsMetadata.Accelerator,
		EnvironmentRecorded:     wsMetadata.EnvironmentRecorded,
		AcceleratorPoolID:       wsMetadata.AcceleratorPoolID,
		AcceleratorPoolRecorded: wsMetadata.AcceleratorPoolRecorded,
		JobRunID:                wsMetadata.JobRunID,
		MaxClients:              wsMetadata.MaxClients,
		ShutdownDelay:           wsMetadata.ShutdownDelay,
		ServerTimeout:           wsMetadata.ServerTimeout,
		LifecycleRecorded:       wsMetadata.LifecycleRecorded,
	}, nil
}

// metadataResponseError classifies a non-200 response from the server's /metadata endpoint. A 403
// is final and carries the driver proxy's own explanation; anything else is errServerMetadata,
// which callers treat as a server that is not running yet.
func metadataResponseError(statusCode int, body []byte) error {
	if statusCode != http.StatusForbidden {
		return errors.Join(errServerMetadata, fmt.Errorf("server is not ok, status code %d", statusCode))
	}
	// The driver proxy writes its error as a JSON string ("CODE: message") rather than the usual
	// {"error_code", "message"} object.
	var message string
	if json.Unmarshal(body, &message) != nil {
		message = string(body)
	}
	message = strings.TrimSpace(message)
	if message == "" {
		message = fmt.Sprintf("status code %d", statusCode)
	}
	return fmt.Errorf("%w: %s", errDriverProxyForbidden, message)
}

// checkPortForwardingToServerless refuses a serverless connection before any compute is started when
// the workspace setting that the driver proxy enforces for the tunnel is off. The proxy's gate
// (PortForwardingToServerlessGate in data-plane-router) also depends on an enforcement flag and a port
// allow-list that the CLI cannot see, and the setting is not readable through the public API in every
// environment. A read that fails therefore lets the connection go ahead, and the proxy's own 403
// (errDriverProxyForbidden) remains the backstop. The read goes through a client with retries turned
// off, so a throttled or unavailable settings service cannot hold up the connection for the SDK's
// retry budget.
func checkPortForwardingToServerless(ctx context.Context, client *databricks.WorkspaceClient) error {
	apiClient, err := newProbeAPIClient(client.Config)
	if err != nil {
		log.Debugf(ctx, "Could not build a client to read the %s setting, continuing: %v", portFwdServerlessSetting, err)
		return nil
	}
	setting, err := settingsv2.NewWorkspaceSettingsV2(apiClient).GetPublicWorkspaceSetting(ctx, settingsv2.GetPublicWorkspaceSettingRequest{
		Name: portFwdServerlessSetting,
	})
	if err != nil {
		log.Debugf(ctx, "Could not read the %s setting, continuing: %v", portFwdServerlessSetting, err)
		return nil
	}
	if setting.EffectiveBooleanVal != nil && !setting.EffectiveBooleanVal.Value {
		return errPortForwardingDisabled
	}
	return nil
}

// newDriverProxyRequest builds an authenticated GET request to one of the SSH server's
// HTTP endpoints behind the workspace driver proxy.
func newDriverProxyRequest(ctx context.Context, client *databricks.WorkspaceClient, clusterID string, port int, endpoint, liteswap string) (*http.Request, error) {
	workspaceID, err := auth.ResolveWorkspaceID(ctx, client)
	if err != nil {
		return nil, err
	}
	url := fmt.Sprintf("%s/driver-proxy-api/o/%s/%s/%d/%s", client.Config.Host, workspaceID, clusterID, port, endpoint)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	if liteswap != "" {
		req.Header.Set("x-databricks-traffic-id", "testenv://liteswap/"+liteswap)
	}
	if err := client.Config.Authenticate(req); err != nil {
		return nil, err
	}
	return req, nil
}

// fetchServerErrorLogs fetches recent warning/error log lines from the running SSH
// server's /logs endpoint. It is best-effort: any failure (including older server
// versions that don't serve /logs) yields an empty string.
func fetchServerErrorLogs(ctx context.Context, client *databricks.WorkspaceClient, clusterID string, serverPort int, liteswap string) string {
	req, err := newDriverProxyRequest(ctx, client, clusterID, serverPort, "logs", liteswap)
	if err != nil {
		log.Debugf(ctx, "Failed to build server logs request: %v", err)
		return ""
	}
	httpClient := &http.Client{Transport: httptransport.WithoutReadRetries(client.Config.HTTPTransport)}
	resp, err := httpClient.Do(req)
	if err != nil {
		log.Debugf(ctx, "Failed to fetch server logs: %v", err)
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		log.Debugf(ctx, "Server logs endpoint returned status %d", resp.StatusCode)
		return ""
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		log.Debugf(ctx, "Failed to read server logs response: %v", err)
		return ""
	}
	return strings.TrimSpace(string(body))
}

// Assemble the SubmitRun request that bootstraps the SSH server.
// Extracted from submitSSHTunnelJob so this logic can be unit tested.
func buildSSHServerSubmitRun(version, secretScopeName, jobNotebookPath, baseEnvironment string, opts ClientOptions) jobs.SubmitRun {
	sessionID := opts.SessionIdentifier()

	baseParams := map[string]string{
		"version":                 version,
		"secretScopeName":         secretScopeName,
		"authorizedKeySecretName": opts.ClientPublicKeyName,
		"shutdownDelay":           opts.ShutdownDelay.String(),
		// Recorded in the server's metadata.json so a reconnect can tell which lifetime the
		// running server was started with. The run's TimeoutSeconds enforces it.
		"serverTimeout": opts.ServerTimeout.String(),
		"maxClients":    strconv.Itoa(opts.MaxClients),
		"sessionId":     sessionID,
		"serverless":    strconv.FormatBool(opts.IsServerlessMode()),
		// Recorded in the server's metadata.json so reconnects can tell which usage policy
		// the running server was started under.
		"usagePolicyId": opts.UsagePolicyID,
		// The bootstrap only needs to know whether to hold the run open. How long it ends up
		// holding it is decided by the work itself, bounded by the run's own timeout.
		"keepDetachedProcesses": strconv.FormatBool(opts.KeepDetachedProcesses),
		// Recorded in the server's metadata.json so a reconnect can tell which environment the
		// running server has.
		"baseEnvironment":    baseEnvironment,
		"environmentVersion": "",
		"accelerator":        opts.Accelerator,
	}
	if v := opts.submittedEnvironmentVersion(); v > 0 {
		baseParams["environmentVersion"] = strconv.Itoa(v)
	}
	// Only set with a pool, so requests without one are unchanged. The Jobs API substitutes this
	// run's ID, so the server can read back the pool its run reports.
	if opts.AcceleratorPoolID != "" {
		baseParams["acceleratorPoolId"] = opts.AcceleratorPoolID
		baseParams["jobRunId"] = "{{job.run_id}}"
	}

	task := jobs.SubmitTask{
		TaskKey: sshServerTaskKey,
		NotebookTask: &jobs.NotebookTask{
			NotebookPath:   jobNotebookPath,
			BaseParameters: baseParams,
		},
		TimeoutSeconds: int(opts.ServerTimeout.Seconds()),
	}

	if opts.IsServerlessMode() {
		task.EnvironmentKey = serverlessEnvironmentKey
		if opts.Accelerator != "" {
			task.Compute = &jobs.Compute{
				HardwareAccelerator: compute.HardwareAcceleratorType(opts.Accelerator),
			}
		}
	} else {
		task.ExistingClusterId = opts.ClusterID
	}

	submitRequest := jobs.SubmitRun{
		RunName:        "ssh-server-bootstrap-" + sessionID,
		TimeoutSeconds: int(opts.ServerTimeout.Seconds()),
		Tasks:          []jobs.SubmitTask{task},
		BudgetPolicyId: opts.UsagePolicyID,
	}

	if opts.IsServerlessMode() {
		// base_environment and environment_version are mutually exclusive: a custom
		// base environment carries its own version, so we don't also set one.
		var spec compute.Environment
		if baseEnvironment != "" {
			spec.BaseEnvironment = baseEnvironment
		} else {
			spec.EnvironmentVersion = strconv.Itoa(opts.submittedEnvironmentVersion())
		}
		submitRequest.Environments = []jobs.JobEnvironment{
			{
				EnvironmentKey: serverlessEnvironmentKey,
				Spec:           &spec,
			},
		}
	}

	return submitRequest
}

// submitSSHTunnelJob submits the bootstrap job and waits for the SSH server task to start.
// It returns the job run ID (when known) so callers can fetch and surface the run's error
// details if the server never comes up.
// baseEnvironment is the value resolved by resolveBaseEnvironment, empty when none was requested.
func submitSSHTunnelJob(ctx context.Context, client *databricks.WorkspaceClient, version, secretScopeName, baseEnvironment string, opts ClientOptions) (int64, error) {
	sessionID := opts.SessionIdentifier()
	contentDir, err := sshWorkspace.GetWorkspaceContentDir(ctx, client, version, sessionID)
	if err != nil {
		return 0, &serverStartError{reason: protos.SshTunnelServerStartFailureSubmitFailed, err: fmt.Errorf("failed to get workspace content directory: %w", err)}
	}

	err = client.Workspace.MkdirsByPath(ctx, contentDir)
	if err != nil {
		return 0, &serverStartError{reason: protos.SshTunnelServerStartFailureSubmitFailed, err: fmt.Errorf("failed to create directory in the remote workspace: %w", err)}
	}

	jobNotebookPath := filepath.ToSlash(filepath.Join(contentDir, "ssh-server-bootstrap"))
	notebookContent := "# Databricks notebook source\n" + sshServerBootstrapScript
	encodedContent := base64.StdEncoding.EncodeToString([]byte(notebookContent))

	err = client.Workspace.Import(ctx, workspace.Import{
		Path:      jobNotebookPath,
		Format:    workspace.ImportFormatSource,
		Content:   encodedContent,
		Language:  workspace.LanguagePython,
		Overwrite: true,
	})
	if err != nil {
		return 0, &serverStartError{reason: protos.SshTunnelServerStartFailureSubmitFailed, err: fmt.Errorf("failed to create ssh-tunnel notebook: %w", err)}
	}

	log.Infof(ctx, "Submitting a job to start the ssh server...")
	if opts.IsServerlessMode() && opts.Accelerator != "" {
		log.Infof(ctx, "Using accelerator: %s", opts.Accelerator)
	}

	submitRequest := buildSSHServerSubmitRun(version, secretScopeName, jobNotebookPath, baseEnvironment, opts)

	runID, err := submitRun(ctx, client, submitRequest, opts.AcceleratorPoolID)
	if err != nil {
		return 0, &serverStartError{reason: protos.SshTunnelServerStartFailureSubmitFailed, err: fmt.Errorf("failed to submit job: %w", err)}
	}

	cmdio.LogString(ctx, fmt.Sprintf("Job submitted successfully with run ID: %d", runID))

	// The server records the requested pool, not the one the run got, so check the run before waiting on it.
	if opts.AcceleratorPoolID != "" {
		if err := verifyRunAcceleratorPool(ctx, client, runID, opts.AcceleratorPoolID); err != nil {
			return runID, &serverStartError{reason: protos.SshTunnelServerStartFailureSubmitFailed, err: err}
		}
	}

	// Return the run ID even on error so callers can fetch the run's failure details.
	return runID, waitForJobToStart(ctx, client, runID, opts)
}

// resolveBaseEnvironment maps the user-provided --base-environment value to a
// compute.Environment.BaseEnvironment string and validates it before the job is submitted.
// A leading "/" is an env.yaml path: it is passed through verbatim after checking that the
// file exists. Its CPU/GPU type can't be determined, so it isn't checked against the
// accelerator. A "workspace-base-environments/" prefix is a resource ID and is passed through
// verbatim after finding it in the workspace base environments listing, which, unlike Get,
// includes system environments. Anything else is treated as a display name and resolved to its
// resource ID via the workspace base environments listing. For resource IDs and display
// names, the environment's CPU/GPU type must match whether an accelerator is requested.
func resolveBaseEnvironment(ctx context.Context, client *databricks.WorkspaceClient, input, accelerator string) (string, error) {
	if strings.HasPrefix(input, "/") {
		if err := checkBaseEnvironmentPath(ctx, client, input); err != nil {
			return "", err
		}
		return input, nil
	}

	envs, err := client.Environments.ListWorkspaceBaseEnvironmentsAll(ctx, environments.ListWorkspaceBaseEnvironmentsRequest{})
	if err != nil {
		return "", fmt.Errorf("failed to list workspace base environments: %w", err)
	}

	if strings.HasPrefix(input, "workspace-base-environments/") {
		i := slices.IndexFunc(envs, func(e environments.WorkspaceBaseEnvironment) bool { return e.Name == input })
		if i < 0 {
			ids := make([]string, 0, len(envs))
			for _, e := range envs {
				ids = append(ids, e.Name)
			}
			return "", noBaseEnvironmentError("ID", input, ids)
		}
		if err := checkBaseEnvironmentType(input, envs[i].BaseEnvironmentType, accelerator); err != nil {
			return "", err
		}
		return input, nil
	}

	var matches []environments.WorkspaceBaseEnvironment
	for _, e := range envs {
		if e.DisplayName == input {
			matches = append(matches, e)
		}
	}
	switch len(matches) {
	case 0:
		names := make([]string, 0, len(envs))
		for _, e := range envs {
			names = append(names, e.DisplayName)
		}
		return "", noBaseEnvironmentError("display name", input, names)
	case 1:
		if err := checkBaseEnvironmentType(input, matches[0].BaseEnvironmentType, accelerator); err != nil {
			return "", err
		}
		return matches[0].Name, nil
	default:
		return "", fmt.Errorf("multiple workspace base environments found with display name %q", input)
	}
}

// noBaseEnvironmentError reports that no workspace base environment has the given kind of
// identifier ("ID" or "display name") equal to input, listing the available values of that kind.
func noBaseEnvironmentError(kind, input string, available []string) error {
	if len(available) == 0 {
		return fmt.Errorf("no workspace base environment found with %s %q; the workspace has no base environments", kind, input)
	}
	quoted := make([]string, 0, len(available))
	for _, a := range available {
		quoted = append(quoted, strconv.Quote(a))
	}
	slices.Sort(quoted)
	quoted = slices.Compact(quoted)
	return fmt.Errorf("no workspace base environment found with %s %q; available %ss: %s", kind, input, kind, strings.Join(quoted, ", "))
}

// checkBaseEnvironmentPath checks that the env.yaml file at path exists. Paths under
// /Volumes/ are checked with the Files API; any other path with the Workspace API, which
// must report a file rather than a directory, notebook or other object.
func checkBaseEnvironmentPath(ctx context.Context, client *databricks.WorkspaceClient, path string) error {
	if strings.HasPrefix(path, "/Volumes/") {
		_, err := client.Files.GetMetadata(ctx, files.GetMetadataRequest{FilePath: path})
		return baseEnvironmentPathError(path, err)
	}

	info, err := client.Workspace.GetStatusByPath(ctx, path)
	if err != nil {
		return baseEnvironmentPathError(path, err)
	}
	if info.ObjectType != workspace.ObjectTypeFile {
		return fmt.Errorf("base environment path %q is a %s, not an env.yaml file", path, strings.ToLower(string(info.ObjectType)))
	}
	return nil
}

// baseEnvironmentPathError wraps the error from looking up the env.yaml file at path.
func baseEnvironmentPathError(path string, err error) error {
	if errors.Is(err, apierr.ErrNotFound) {
		return fmt.Errorf("base environment file %q does not exist", path)
	}
	if err != nil {
		return fmt.Errorf("failed to check base environment file %q: %w", path, err)
	}
	return nil
}

// checkBaseEnvironmentType checks that a base environment of type t matches whether an
// accelerator is requested: GPU environments need --accelerator and CPU environments reject
// it. An empty type is treated as CPU, which is the API's documented default.
func checkBaseEnvironmentType(label string, t environments.BaseEnvironmentType, accelerator string) error {
	if t == environments.BaseEnvironmentTypeGpu && accelerator == "" {
		return fmt.Errorf("base environment %q is a GPU environment; pass --accelerator with a GPU type (for example --accelerator=GPU_1xA10) to use it", label)
	}
	if t != environments.BaseEnvironmentTypeGpu && accelerator != "" {
		return fmt.Errorf("base environment %q is a CPU environment and cannot be used with --accelerator=%s; remove --accelerator or choose a GPU base environment", label, accelerator)
	}
	return nil
}

// shellSingleQuote wraps s in single quotes for safe inclusion in a shell
// command, escaping any embedded single quotes.
func shellSingleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// buildRemoteShellArgs returns the ssh arguments that follow the hostname.
//
// For the interactive case (no remote command given), it forces PTY allocation
// and launches an interactive, non-login bash. bash is invoked explicitly because
// the default shell on Databricks compute images is /bin/sh; if bash is unavailable
// it falls back to $SHELL or /bin/sh so the connection never breaks. A login shell
// (-l) would re-source /etc/profile, which rebuilds PATH from scratch and drops the
// environment's bin directory that sshd forwards via SetEnv, so bare `python`/`pip`
// would resolve to the system interpreter instead of $DATABRICKS_VIRTUAL_ENV. Using
// -i avoids that reset; the server's ~/.bashrc snippet (see seedEnvActivation) then
// re-prepends the environment bin after /etc/bash.bashrc runs, so bare `python`/`pip`
// resolve to the environment interpreter. When wsHome is set, the shell first changes
// into wsHome (the --folder value or the user's workspace home folder); if that directory is missing the cd is
// ignored and the shell still launches from $HOME.
//
// For the non-interactive case (e.g. `databricks ssh connect ... -- ls -la`),
// the user's command is returned verbatim so behavior is unchanged.
//
// Note: this returns the remote command only. PTY allocation (-t) is added to
// the ssh options *before* the destination by the caller; -t placed after the
// host would be parsed as part of the remote command, not as ssh's flag.
func buildRemoteShellArgs(opts ClientOptions, wsHome string) []string {
	if len(opts.AdditionalArgs) > 0 {
		return opts.AdditionalArgs
	}
	cmd := `command -v bash >/dev/null 2>&1 && exec bash -i || exec "${SHELL:-/bin/sh}" -i`
	if wsHome != "" {
		cmd = "cd " + shellSingleQuote(wsHome) + " 2>/dev/null; " + cmd
	}
	return []string{cmd}
}

// buildSSHArgs assembles the argument list for the ssh client. Options come
// first, then the destination host, then the remote command (if any). PTY
// allocation (-t) for the interactive case is added before the host: ssh stops
// parsing options at the destination, so a -t placed after the host would be
// treated as part of the remote command rather than as ssh's force-PTY flag.
//
// Host key checking is strict rather than accept-new because the caller has already
// pinned the server's key in knownHostsPath (see pinServerHostKey), so there is nothing
// left to accept on trust.
func buildSSHArgs(userName, privateKeyPath, knownHostsPath, proxyCommand, hostName, wsHome string, opts ClientOptions) []string {
	sshArgs := []string{
		"-l", userName,
		"-i", privateKeyPath,
		"-o", "IdentitiesOnly=yes",
		"-o", "StrictHostKeyChecking=yes",
		"-o", "UserKnownHostsFile=" + knownHostsPath,
		// The key is pinned under the session (pinServerHostKey); the host name is a node's alias
		// on a multi-node session, where every node serves the same key.
		"-o", "HostKeyAlias=" + opts.SessionIdentifier(),
		"-o", "ConnectTimeout=360",
		"-o", "ServerAliveInterval=" + strconv.Itoa(sshconfig.ServerAliveIntervalSeconds),
		"-o", "ProxyCommand=" + proxyCommand,
	}
	if len(opts.AdditionalArgs) == 0 {
		sshArgs = append(sshArgs, "-t")
	}
	sshArgs = append(sshArgs, hostName)
	sshArgs = append(sshArgs, buildRemoteShellArgs(opts, wsHome)...)
	return sshArgs
}

// runSSHClient runs the local ssh client. It is a variable so tests can record the command
// spawnSSHClient builds instead of running a real ssh.
var runSSHClient = (*exec.Cmd).Run

// nodeInRange checks node against a known count; an unknown one (0) leaves it to the server.
func nodeInRange(node, nodeCount int) error {
	if nodeCount > 0 && node >= nodeCount {
		if nodeCount == 1 {
			return fmt.Errorf("node %d is not in this session, which has only node 0", node)
		}
		return fmt.Errorf("node %d is not in this session, which has nodes 0 to %d", node, nodeCount-1)
	}
	return nil
}

// pickNode sets opts.Node to the node resolveNode picks or checks. The IDE settings were checked
// for the host of opts.Node; a node picked now opens its own host, whose settings are checked here,
// before the IDE opens it. It returns the telemetry category of a failed settings check.
func pickNode(ctx context.Context, client *databricks.WorkspaceClient, clusterID string, serverPort int, opts *ClientOptions) (protos.SshTunnelErrorCategory, error) {
	node, err := resolveNode(ctx, client, clusterID, serverPort, *opts)
	if err != nil {
		return "", err
	}
	picked := node != opts.Node
	opts.Node = node
	if !picked {
		return "", nil
	}
	return checkIDESettings(ctx, *opts)
}

// resolveNode reads the session's node count, asks opts.ChooseNode for the node when there is
// more than one, and checks the node is in range. A server that doesn't answer leaves the node as
// it is, and the check to the server, which refuses an unknown node.
func resolveNode(ctx context.Context, client *databricks.WorkspaceClient, clusterID string, serverPort int, opts ClientOptions) (int, error) {
	caps, err := capabilitiesWhileOffline(ctx, client, clusterID, serverPort, opts)
	if err != nil {
		log.Debugf(ctx, "Failed to read the session's node count: %v", err)
	}
	if err != nil || caps.NodeCount == 0 {
		// Without the count there is nothing to pick from: say so, rather than connect to node 0
		// of a session whose other nodes the user never hears about.
		if opts.ChooseNode != nil {
			cmdio.LogString(ctx, "Couldn't read this session's node count; connecting to node 0. Pass --node to connect to another node.")
		}
		return opts.Node, nil
	}
	node := opts.Node
	if opts.ChooseNode != nil && caps.NodeCount > 1 {
		if node, err = opts.ChooseNode(ctx, caps.NodeCount); err != nil {
			return 0, err
		}
	}
	return node, nodeInRange(node, caps.NodeCount)
}

// hostAlias is the SSH host name of the connection: the session, or for a node other than 0 of a
// multi-node session, that node, so an IDE window per node gets its own host entry. Every node
// serves the same host key, pinned under the session (HostKeyAlias).
func (o *ClientOptions) hostAlias() string {
	if o.Node > 0 {
		return o.SessionIdentifier() + "-node-" + strconv.Itoa(o.Node)
	}
	return o.SessionIdentifier()
}

// spawnSSHClient runs ssh and reports whether it ran, with its error.
func spawnSSHClient(ctx context.Context, client *databricks.WorkspaceClient, userName, privateKeyPath, knownHostsPath string, serverPort int, clusterID string, opts ClientOptions) (bool, error) {
	// Create a copy with metadata for the ProxyCommand
	optsWithMetadata := opts
	optsWithMetadata.ServerMetadata = FormatMetadata(userName, serverPort, clusterID)

	proxyCommand, err := optsWithMetadata.ToProxyCommand()
	if err != nil {
		return false, fmt.Errorf("failed to generate ProxyCommand: %w", err)
	}

	hostName := opts.hostAlias()

	// For an interactive session (no remote command supplied), land the shell in
	// the --folder value, or else the user's workspace home folder
	// (/Workspace/Users/<email>), instead of the OS home. Only needed for an
	// interactive session; skip the lookup otherwise.
	var wsHome string
	if len(opts.AdditionalArgs) == 0 {
		if opts.Folder != "" {
			wsHome = opts.Folder
		} else if homeDir, err := sshWorkspace.GetWorkspaceHomeDir(ctx, client); err != nil {
			log.Warnf(ctx, "Failed to resolve workspace home directory: %v", err)
		} else {
			wsHome = homeDir
		}
	}

	sshArgs := buildSSHArgs(userName, privateKeyPath, knownHostsPath, proxyCommand, hostName, wsHome, opts)

	log.Debugf(ctx, "Launching SSH client: ssh %s", strings.Join(sshArgs, " "))
	sshCmd := exec.CommandContext(ctx, "ssh", sshArgs...)

	// For a server a caller started, a session counts as started only once its ProxyCommand opened
	// the tunnel, which the caller needs to know to stop a server nobody reached.
	var tunnelOpenedFile string
	if opts.ExternalServerCheck != nil {
		dir, err := os.MkdirTemp("", "databricks-ssh-tunnel-")
		if err != nil {
			return false, fmt.Errorf("failed to create a temporary directory: %w", err)
		}
		defer os.RemoveAll(dir)
		tunnelOpenedFile = filepath.Join(dir, "opened")
		sshCmd.Env = append(os.Environ(), tunnelOpenedFileEnvVar+"="+tunnelOpenedFile)
	}

	sshCmd.Stdin = os.Stdin
	sshCmd.Stdout = os.Stdout
	// Tee ssh's stderr so the user still sees it while we retain the tail to inspect after exit.
	// A host-key-verification failure is reported only on stderr, so we need a copy to detect it.
	stderrTail := &tailwriter.Writer{MaxBytes: hostKeyStderrTailBytes}
	sshCmd.Stderr = io.MultiWriter(os.Stderr, stderrTail)

	err = runSSHClient(sshCmd)
	// A process that ran has a ProcessState even when Wait reports ctx's error instead of the exit
	// status, which it does when ssh exits cleanly after a signal canceled ctx (a closed terminal
	// hangs up both). The error alone would then read as ssh never having run.
	ran := sshCmd.ProcessState != nil
	if tunnelOpenedFile != "" {
		_, statErr := os.Stat(tunnelOpenedFile)
		ran = statErr == nil
	}
	// ssh reserves exit code 255 for its own connection-level failures (a remote command's exit
	// code is passed through as-is, 0-254). The server keeps running after a failed connection
	// attempt, so its error (e.g. sshd missing from the container image) is only visible in its
	// own logs — fetch them from the /logs endpoint and show them instead of leaving the user
	// with ssh's opaque "Connection closed" message.
	if exitErr, ok := errors.AsType[*exec.ExitError](err); ok && exitErr.ExitCode() == 255 {
		if hint := hostKeyChangedHint(stderrTail.String(), hostName, knownHostsPath); hint != "" {
			cmdio.LogString(ctx, cmdio.Yellow(ctx, hint))
		} else if logs := fetchServerErrorLogs(ctx, client, clusterID, serverPort, opts.Liteswap); logs != "" {
			cmdio.LogString(ctx, cmdio.Yellow(ctx, "The SSH connection closed unexpectedly. Recent SSH server errors:"))
			cmdio.LogString(ctx, truncateTail(logs, maxRunFailureTraceBytes))
		} else {
			cmdio.LogString(ctx, cmdio.Yellow(ctx, "The SSH connection closed unexpectedly. If it dropped right after connecting, "+
				"the cluster's container image is likely missing an OpenSSH server: ensure 'openssh-server' "+
				"is installed (it provides /usr/sbin/sshd), then check the SSH server job run logs."))
		}
	}
	return ran, err
}

// tunnelOpenedFileEnvVar names a file the ProxyCommand creates once the server's first byte arrives. ssh passes its environment to the ProxyCommand, so the client that started ssh learns from
// the file whether a tunnel ever opened: ssh's own exit status can't tell a session that dropped
// from a ProxyCommand that never connected, which both exit 255.
const tunnelOpenedFileEnvVar = "DATABRICKS_SSH_TUNNEL_OPENED_FILE"

// tunnelOpenedWriter passes the server's bytes to ssh, and creates path before the first of them:
// the first byte back is the SSH server's banner, so a websocket that opened onto no sshd never
// counts as a session. If path can't be created, the bytes are not passed on either, so a session
// that runs is always one the caller counts.
type tunnelOpenedWriter struct {
	w      io.Writer
	path   string
	marked bool
}

func (t *tunnelOpenedWriter) Write(p []byte) (int, error) {
	if !t.marked && len(p) > 0 {
		if err := os.WriteFile(t.path, nil, 0o600); err != nil {
			return 0, fmt.Errorf("failed to record that the tunnel opened: %w", err)
		}
		t.marked = true
	}
	return t.w.Write(p)
}

// serverOutput is where the ProxyCommand writes the server's bytes: stdout, through a
// tunnelOpenedWriter when the client that started ssh named a file for it.
func serverOutput(ctx context.Context) io.Writer {
	path := env.Get(ctx, tunnelOpenedFileEnvVar)
	if path == "" {
		return os.Stdout
	}
	return &tunnelOpenedWriter{w: os.Stdout, path: path}
}

func runSSHProxy(ctx context.Context, client *databricks.WorkspaceClient, serverPort int, clusterID string, opts ClientOptions) error {
	// Retried while offline: a probe that never reached the server would leave the whole session
	// without resume, and the next network drop would end it. Any other failure to get an answer
	// reads as no resume support, because resume is an optimization.
	// Without an answer, a node out of range is left to the server, which refuses it.
	caps, err := capabilitiesWhileOffline(ctx, client, clusterID, serverPort, opts)
	if err != nil {
		log.Debugf(ctx, "Failed to query the server capabilities: %v", err)
	} else if err := nodeInRange(opts.Node, caps.NodeCount); err != nil {
		return err
	}
	resumable := caps.Resumable
	if !resumable {
		log.Infof(ctx, "The SSH server does not support session resume, a dropped connection will end the session")
	}
	// Nothing has been read from stdin before the initial dial completes, so redialing it is safe.
	createConn := retryInitialDialWhileOffline(opts.StartupDeadline, func(ctx context.Context, req proxy.DialRequest) (*websocket.Conn, error) {
		req.ResumeCapable = resumable
		return createWebsocketConnection(ctx, client, req, clusterID, serverPort, opts.Node, opts.Liteswap)
	})
	requestHandoverTick := func() <-chan time.Time {
		return time.After(opts.HandoverTimeout)
	}
	return proxy.RunClientProxy(ctx, os.Stdin, serverOutput(ctx), requestHandoverTick, opts.KeepaliveInterval, resumable, createConn)
}

// capabilitiesProbeTimeout caps the pre-connect capabilities probe. The endpoint returns a small,
// fixed response, so a slow probe should not delay a connection that can still run without resume.
// A var so tests can shorten it.
var capabilitiesProbeTimeout = 10 * time.Second

// capabilities are the optional parts of the tunnel protocol the session's SSH server speaks.
type capabilities struct {
	// Resumable says the server speaks the session resume protocol.
	Resumable bool
	// NodeCount is the session's node count. An answer without one is one node; no answer (an
	// older server, or one not serving yet) is an unknown count, 0.
	NodeCount int
}

// capabilitiesWhileOffline is serverCapabilities, retried while this machine is offline, so a probe
// that never reached the server doesn't decide the session.
func capabilitiesWhileOffline(ctx context.Context, client *databricks.WorkspaceClient, clusterID string, serverPort int, opts ClientOptions) (capabilities, error) {
	var caps capabilities
	err := RetryWhileOffline(ctx, opts.StartupDeadline, func(ctx context.Context) error {
		var err error
		caps, err = serverCapabilities(ctx, client, clusterID, serverPort, opts.Liteswap)
		return err
	})
	return caps, err
}

// serverCapabilities asks the running SSH server for its capabilities. The error is the failure
// to get an answer from the server.
func serverCapabilities(ctx context.Context, client *databricks.WorkspaceClient, clusterID string, serverPort int, liteswap string) (capabilities, error) {
	req, err := newDriverProxyRequest(ctx, client, clusterID, serverPort, "capabilities", liteswap)
	if err != nil {
		return capabilities{}, fmt.Errorf("failed to build the server capabilities request: %w", err)
	}
	// Bounded on its own: this probe runs before the tunnel is dialed, and resume is an
	// optimization, so a driver proxy that accepts the request and never answers must cost a
	// bounded wait rather than the whole connect path.
	httpClient := &http.Client{Transport: httptransport.WithoutReadRetries(client.Config.HTTPTransport), Timeout: capabilitiesProbeTimeout}
	resp, err := httpClient.Do(req)
	if err != nil {
		return capabilities{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		log.Debugf(ctx, "The server does not serve /capabilities (status %d)", resp.StatusCode)
		// An older server, or one that isn't serving yet: the node count is unknown.
		return capabilities{}, nil
	}
	var answer struct {
		ResumeVersion int `json:"resume_version"`
		NodeCount     int `json:"node_count"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&answer); err != nil {
		log.Debugf(ctx, "Failed to decode the server capabilities: %v", err)
		return capabilities{}, nil
	}
	return capabilities{
		Resumable: answer.ResumeVersion == proxy.ResumeProtocolVersion,
		NodeCount: max(answer.NodeCount, 1),
	}, nil
}

// accessModeUILabel maps a cluster's access mode to the name shown in the Databricks UI.
// The API enum (e.g. USER_ISOLATION) differs from the label the user picked when creating
// the cluster (e.g. "Standard"), so the error message uses the UI label to stay recognizable.
// A Dedicated cluster can be assigned to a single user or to a group; only the single-user
// form works with the SSH tunnel, so the two are distinguished by whether single_user_name is
// set. Legacy/auto/unknown modes fall back to their raw value.
func accessModeUILabel(mode compute.DataSecurityMode, singleUserName string) string {
	switch mode {
	case compute.DataSecurityModeSingleUser, compute.DataSecurityModeDataSecurityModeDedicated:
		if singleUserName == "" {
			return "Dedicated (group)"
		}
		return "Dedicated (single user)"
	case compute.DataSecurityModeUserIsolation, compute.DataSecurityModeDataSecurityModeStandard:
		return "Standard"
	case compute.DataSecurityModeNone:
		return "No isolation"
	default:
		return string(mode)
	}
}

// ValidateClusterAccess ensures the cluster is a dedicated single-user cluster.
// The SSH tunnel runs as a job that attaches as a single user, so the cluster must be in
// Dedicated access mode and assigned to one user (single_user_name set), not a group. We fail
// early with an actionable message rather than letting the connection fail later.
func ValidateClusterAccess(ctx context.Context, client *databricks.WorkspaceClient, clusterID string) error {
	clusterInfo, err := client.Clusters.Get(ctx, compute.GetClusterRequest{ClusterId: clusterID})
	if err != nil {
		return fmt.Errorf("failed to get cluster information for cluster ID '%s': %w", clusterID, err)
	}
	// SINGLE_USER is the legacy alias for the newer DATA_SECURITY_MODE_DEDICATED enum; the API
	// may return either for a dedicated cluster, so accept both.
	isDedicated := clusterInfo.DataSecurityMode == compute.DataSecurityModeSingleUser ||
		clusterInfo.DataSecurityMode == compute.DataSecurityModeDataSecurityModeDedicated
	if !isDedicated || clusterInfo.SingleUserName == "" {
		return fmt.Errorf("cluster '%s' must be a dedicated single-user cluster. Current access mode: %s. Please reconfigure it to Dedicated (single user) access mode", clusterID, accessModeUILabel(clusterInfo.DataSecurityMode, clusterInfo.SingleUserName))
	}
	return nil
}

func checkClusterState(ctx context.Context, client *databricks.WorkspaceClient, clusterID string, autoStart bool) error {
	sp := cmdio.NewSpinner(ctx, cmdio.WithElapsedTime())
	defer sp.Close()
	if autoStart {
		sp.Update("Waiting for compute to start...")
		err := client.Clusters.EnsureClusterIsRunning(ctx, clusterID)
		if err != nil {
			return fmt.Errorf("failed to ensure that the cluster is running: %w", canceledWait(ctx, err))
		}
	} else {
		sp.Update("Checking cluster state...")
		cluster, err := client.Clusters.GetByClusterId(ctx, clusterID)
		if err != nil {
			return fmt.Errorf("failed to get cluster info: %w", err)
		}
		if cluster.State != compute.StateRunning {
			return fmt.Errorf("cluster %s is not running, current state: %s. Use --auto-start-cluster to start it automatically", clusterID, cluster.State)
		}
	}
	return nil
}

// waitForJobToStart polls the task status until the SSH server task is in RUNNING state or terminates.
// Returns an error if the task fails to start or if polling times out.
func waitForJobToStart(ctx context.Context, client *databricks.WorkspaceClient, runID int64, opts ClientOptions) error {
	waitingMessage := "Waiting for compute to start..."
	if opts.Accelerator != "" {
		// GPU capacity is acquired on demand and the wait varies a lot by accelerator
		// type; without this notice users assume a long PENDING wait means the service
		// is down. Latencies differ enough between types that a single message would be
		// misleading, so phrase the heads-up per accelerator with a generic fallback.
		notice, ok := acceleratorProvisioningNotice[opts.Accelerator]
		if !ok {
			notice = fmt.Sprintf("Provisioning %s compute. This can take several minutes and may take longer when capacity is constrained.", opts.Accelerator)
		}
		cmdio.LogString(ctx, notice)
		waitingMessage = fmt.Sprintf("Provisioning %s compute...", opts.Accelerator)
	}

	sp := cmdio.NewSpinner(ctx, cmdio.WithElapsedTime())
	defer sp.Close()
	sp.Update(waitingMessage)
	var prevState jobs.RunLifecycleStateV2State

	// reason is set before each halt. A poll that is not halted ends in a timeout.
	var reason protos.SshTunnelServerStartFailure
	_, err := retries.Poll(ctx, opts.TaskStartupTimeout, func() (*jobs.RunTask, *retries.Err) {
		reason = protos.SshTunnelServerStartFailureRunStatusFailed
		run, err := client.Jobs.GetRun(ctx, jobs.GetRunRequest{
			RunId: runID,
		})
		if err != nil {
			return nil, retries.Halt(fmt.Errorf("failed to get job run status: %w", err))
		}

		// Find the SSH server task
		var sshTask *jobs.RunTask
		for i := range run.Tasks {
			if run.Tasks[i].TaskKey == sshServerTaskKey {
				sshTask = &run.Tasks[i]
				break
			}
		}

		if sshTask == nil {
			return nil, retries.Halt(fmt.Errorf("SSH server task '%s' not found in job run", sshServerTaskKey))
		}

		if sshTask.Status == nil {
			return nil, retries.Halt(errors.New("task status is nil"))
		}

		currentState := sshTask.Status.State

		// Update spinner if state changed
		if currentState != prevState {
			sp.Update(fmt.Sprintf("%s (task: %s)", waitingMessage, currentState))
			prevState = currentState
		}

		// Check if task is running
		if currentState == jobs.RunLifecycleStateV2StateRunning {
			return sshTask, nil
		}

		// Check for terminal failure states. Surface the run's actual error (e.g. a notebook
		// traceback or "Could not reach driver") instead of a generic message.
		if currentState == jobs.RunLifecycleStateV2StateTerminated {
			reason = protos.SshTunnelServerStartFailureRunFailedBeforeStart
			return nil, retries.Halt(fmt.Errorf("ssh server bootstrap job failed:\n%s", describeRunFailure(ctx, client, runID)))
		}

		// Continue polling for other states
		return nil, retries.Continues(fmt.Sprintf("waiting for task to start (current state: %s)", currentState))
	})
	if err == nil {
		return nil
	}
	if _, ok := errors.AsType[*retries.ErrTimedOut](err); ok {
		reason = protos.SshTunnelServerStartFailureTaskStartTimeout
	}
	return &serverStartError{reason: reason, err: canceledWait(ctx, err)}
}

// canceledWait returns the cancellation of ctx for an SDK waiter that it ended, such as on Ctrl+C: the waiter reports
// that as a timeout, which would exit as a failure a retry may fix. Any other error, such as the failure of the job
// with its log link, is kept.
func canceledWait(ctx context.Context, err error) error {
	if _, timedOut := errors.AsType[*retries.ErrTimedOut](err); timedOut && errors.Is(ctx.Err(), context.Canceled) {
		return context.Cause(ctx)
	}
	return err
}

// maxRunFailureTraceBytes bounds how much of a failed run's error trace we print to the
// terminal; the full output is always available via the run page URL.
const maxRunFailureTraceBytes = 2000

// describeRunFailure fetches a failed bootstrap run's error details and formats them for the
// terminal. It is best-effort: any API error is folded into the returned text rather than
// propagated, so callers can always embed the result in their own error.
func describeRunFailure(ctx context.Context, client *databricks.WorkspaceClient, runID int64) string {
	if runID == 0 {
		return "  (no job run ID available)"
	}

	run, err := client.Jobs.GetRun(ctx, jobs.GetRunRequest{RunId: runID})
	if err != nil {
		return fmt.Sprintf("  could not fetch job run %d: %v", runID, err)
	}

	var b strings.Builder

	// Locate the SSH server task to read its termination reason and per-task run output.
	var sshTask *jobs.RunTask
	for i := range run.Tasks {
		if run.Tasks[i].TaskKey == sshServerTaskKey {
			sshTask = &run.Tasks[i]
			break
		}
	}

	if sshTask != nil && sshTask.Status != nil && sshTask.Status.TerminationDetails != nil {
		if msg := strings.TrimSpace(sshTask.Status.TerminationDetails.Message); msg != "" {
			fmt.Fprintf(&b, "  %s\n", msg)
		}
	}

	// The notebook error/traceback carries the real cause (e.g. a Python exception).
	outputRunID := runID
	if sshTask != nil && sshTask.RunId != 0 {
		outputRunID = sshTask.RunId
	}
	if output, err := client.Jobs.GetRunOutput(ctx, jobs.GetRunOutputRequest{RunId: outputRunID}); err == nil && output != nil {
		e := strings.TrimSpace(output.Error)
		trace := strings.TrimSpace(output.ErrorTrace)
		// Notebook tracebacks end with the same message as Error; skip Error then so the
		// server-log tail the bootstrap embeds in the message isn't printed twice.
		if e != "" && !strings.Contains(trace, e) {
			fmt.Fprintf(&b, "  %s\n", truncateTail(e, maxRunFailureTraceBytes))
		}
		if trace != "" {
			fmt.Fprintf(&b, "%s\n", truncateTail(trace, maxRunFailureTraceBytes))
		}
	}

	if run.RunPageUrl != "" {
		fmt.Fprintf(&b, "  See the full job logs: %s", run.RunPageUrl)
	}

	if b.Len() == 0 {
		return fmt.Sprintf("  job run %d failed; see run details in the workspace", runID)
	}
	return strings.TrimRight(b.String(), "\n")
}

// cancelSSHServerRun cancels the bootstrap run this connection submitted once no client can reach
// its server. Best effort: the server also shuts itself down after its no-client delay, so a
// failure here must not hide the error that made the connection give up.
func cancelSSHServerRun(ctx context.Context, client *databricks.WorkspaceClient, runID int64) {
	if _, err := client.Jobs.CancelRun(ctx, jobs.CancelRun{RunId: runID}); err != nil {
		log.Debugf(ctx, "Failed to cancel the ssh server job run %d: %v", runID, err)
	}
}

// runFailureIfTerminated reports whether the bootstrap run has reached a terminal state (so the
// SSH server will never come up), returning a formatted failure description when it has.
func runFailureIfTerminated(ctx context.Context, client *databricks.WorkspaceClient, runID int64) (string, bool) {
	if runID == 0 {
		return "", false
	}
	run, err := client.Jobs.GetRun(ctx, jobs.GetRunRequest{RunId: runID})
	if err != nil {
		return "", false
	}
	for i := range run.Tasks {
		if run.Tasks[i].TaskKey != sshServerTaskKey {
			continue
		}
		if run.Tasks[i].Status != nil && run.Tasks[i].Status.State == jobs.RunLifecycleStateV2StateTerminated {
			return describeRunFailure(ctx, client, runID), true
		}
		return "", false
	}
	return "", false
}

// truncateTail returns the last maxBytes of s, marking the cut when truncated.
func truncateTail(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	return "  ...\n" + s[len(s)-maxBytes:]
}

// hostKeyStderrTailBytes bounds how much of ssh's stderr we retain to detect a host-key failure.
// The host-key warning block ssh prints is well under this, so the tail always captures it.
const hostKeyStderrTailBytes = 4096

// hostKeyChangedHint returns advice when ssh's stderr shows a host-key-verification failure,
// or "" if the failure was something else. The CLI pins the key the workspace published for
// this session into knownHostsFile immediately before connecting, so the entry ssh rejected
// is not a leftover from an earlier session: the server that answered is presenting a
// different key than the one the workspace recorded for it.
func hostKeyChangedHint(stderr, hostName, knownHostsFile string) string {
	// "Host key verification failed." is OpenSSH's fixed message for this case; matching it is the
	// only signal ssh gives (the "don't branch on err.Error()" rule is about Go errors, not the
	// output of an external program).
	if !strings.Contains(stderr, "Host key verification failed") {
		return ""
	}
	return "The SSH server answering for " + hostName + " presented a host key that does not match the one " +
		"the workspace published for it.\nThe CLI refreshed that key in " + knownHostsFile +
		" just before connecting, so this is not a stale local entry: the tunnel reached a server " +
		"the workspace does not know about"
}

func usagePolicyMatches(storedPolicy, requestedPolicy string) bool {
	return requestedPolicy == "" || storedPolicy == requestedPolicy
}

// keepDetachedMatches reports whether a running server holds its run open for detached
// processes when this connection asked it to. The mode is fixed when the run is submitted, so
// asking for it needs a server that has it; a connection that does not ask takes whatever is
// already running.
func keepDetachedMatches(stored, requested bool) bool {
	return !requested || stored
}

// errServerEnvironmentMismatch reports that the server running for this session cannot be
// shown to have the environment or accelerator the connection asked for: it was started with
// a different one, or it did not record its own. Both are fixed when the server job is
// submitted, so the running server cannot honor the request.
var errServerEnvironmentMismatch = errors.New("the running SSH server cannot serve the requested environment")

// serverStartError tags a failure to get the SSH server running with the step that failed.
// Only telemetry reads the reason; the message is the wrapped error's, unchanged.
type serverStartError struct {
	reason protos.SshTunnelServerStartFailure
	err    error
}

func (e *serverStartError) Error() string { return e.err.Error() }
func (e *serverStartError) Unwrap() error { return e.err }

// isLookupFailure reports whether a non-nil error from getServerMetadata means the lookup itself
// failed (a network, auth or API error, a lookup that never reached the workspace, or one cut off
// at the deadline) rather than that no server is running yet.
func isLookupFailure(err error) bool {
	return !errors.Is(err, errServerMetadata) || isOffline(err) || errors.Is(err, context.DeadlineExceeded)
}

// isServerReadFailure reports whether a non-nil error from getServerMetadata means the server's
// state could not be read. Besides isLookupFailure, that is a workspace API error, such as an auth
// failure or a not found current user, which getServerMetadata reports as errServerMetadata: only
// a missing metadata file means that no server is up yet. Only the reported step uses this;
// whether to submit a server is still decided by isLookupFailure.
func isServerReadFailure(err error) bool {
	if isLookupFailure(err) {
		return true
	}
	if _, missing := errors.AsType[*sshWorkspace.MetadataNotFoundError](err); missing {
		return false
	}
	_, isAPIError := errors.AsType[*apierr.APIError](err)
	return isAPIError
}

// environmentRequest is one environment flag set on the connection, checked against the
// running server's metadata.
type environmentRequest struct {
	flag  string
	value string
	// wanted describes what the flag asks for, running what the server recorded.
	wanted  string
	running string
	matches bool
}

// checkServerEnvironment returns errServerEnvironmentMismatch when the connection asks for a
// base environment, environment version or accelerator that the running server was not
// started with, or that cannot be verified because the server did not record its environment.
// A flag that is not set accepts whatever is running.
func checkServerEnvironment(meta serverMetadata, connectionName, requestedBaseEnvironment string, requestedEnvironmentVersion int, requestedAccelerator string) error {
	var requests []environmentRequest
	if requestedBaseEnvironment != "" {
		requests = append(requests, environmentRequest{
			flag:    "--base-environment",
			value:   requestedBaseEnvironment,
			wanted:  fmt.Sprintf("base environment %q", requestedBaseEnvironment),
			running: describeServerEnvironment(meta),
			matches: meta.BaseEnvironment == requestedBaseEnvironment,
		})
	}
	if requestedEnvironmentVersion > 0 {
		value := strconv.Itoa(requestedEnvironmentVersion)
		requests = append(requests, environmentRequest{
			flag:    "--environment-version",
			value:   value,
			wanted:  "environment version " + value,
			running: describeServerEnvironment(meta),
			matches: meta.BaseEnvironment == "" && meta.EnvironmentVersion == requestedEnvironmentVersion,
		})
	}
	if requestedAccelerator != "" {
		requests = append(requests, environmentRequest{
			flag:    "--accelerator",
			value:   requestedAccelerator,
			wanted:  fmt.Sprintf("accelerator %q", requestedAccelerator),
			running: describeServerAccelerator(meta.Accelerator),
			matches: meta.Accelerator == requestedAccelerator,
		})
	}

	for _, r := range requests {
		var problem string
		switch {
		case !meta.EnvironmentRecorded:
			// Metadata from before the environment was recorded: an empty value there can't
			// be told apart from, say, CPU, so compatibility can't be verified.
			problem = fmt.Sprintf("did not record its environment, so it cannot be verified that it has the %s that %s=%s requests",
				r.wanted, r.flag, r.value)
		case !r.matches:
			problem = fmt.Sprintf("was started with %s, but %s=%s was requested, and a server keeps its environment for its lifetime",
				r.running, r.flag, r.value)
		default:
			continue
		}
		return fmt.Errorf("%w: the server for connection %q %s. Connect with a different --name to start a server with %s, or connect "+
			"without %s to use the running server. The running server shuts down --shutdown-delay after its last client disconnects",
			errServerEnvironmentMismatch, connectionName, problem, r.wanted, r.flag)
	}
	return nil
}

// describeServerSettingsMismatch returns the warning for a connection that reuses a running server
// whose --max-clients, --shutdown-delay or --server-timeout differs from one the connection set, or
// "" when none does. These settings are fixed when the server starts, so the running server keeps
// its own. A server that did not record them can't be compared, so every flag the connection set
// is listed as unverified.
func describeServerSettingsMismatch(meta serverMetadata, opts ClientOptions) string {
	subject := fmt.Sprintf("connection %q", opts.ConnectionName)
	hint := "To use the requested settings, connect with a different --name, or reconnect after the running server shuts down"
	if !opts.IsServerlessMode() {
		// A cluster has one server, so a different --name does not start another one.
		subject = fmt.Sprintf("cluster %q", opts.ClusterID)
		hint = "To use the requested settings, reconnect after the running server shuts down"
	}

	if !meta.LifecycleRecorded {
		var lines []string
		if opts.MaxClientsSet {
			lines = append(lines, fmt.Sprintf("  --max-clients: requested %d", opts.MaxClients))
		}
		if opts.ShutdownDelaySet {
			lines = append(lines, fmt.Sprintf("  --shutdown-delay: requested %s", opts.ShutdownDelay))
		}
		if opts.ServerTimeoutSet {
			lines = append(lines, fmt.Sprintf("  --server-timeout: requested %s", opts.ServerTimeout))
		}
		if len(lines) == 0 {
			return ""
		}
		header := fmt.Sprintf("Warning: the SSH server already running for %s did not record the settings it was started with, so these can't be checked against it:", subject)
		return header + "\n" + strings.Join(lines, "\n") + "\n" + hint + "."
	}

	var lines []string
	if opts.MaxClientsSet && opts.MaxClients != meta.MaxClients {
		lines = append(lines, fmt.Sprintf("  --max-clients: running %d, requested %d", meta.MaxClients, opts.MaxClients))
	}
	if opts.ShutdownDelaySet && opts.ShutdownDelay != meta.ShutdownDelay {
		lines = append(lines, fmt.Sprintf("  --shutdown-delay: running %s, requested %s", meta.ShutdownDelay, opts.ShutdownDelay))
	}
	if opts.ServerTimeoutSet && opts.ServerTimeout != meta.ServerTimeout {
		lines = append(lines, fmt.Sprintf("  --server-timeout: running %s, requested %s", meta.ServerTimeout, opts.ServerTimeout))
	}
	if len(lines) == 0 {
		return ""
	}

	hint += fmt.Sprintf(", %s after its last client disconnects", meta.ShutdownDelay)
	if meta.KeepDetachedProcesses {
		hint += " and its detached processes exit"
	}
	hint += "."

	header := fmt.Sprintf("Warning: the SSH server already running for %s was started with other settings, and keeps them for its lifetime:", subject)
	return header + "\n" + strings.Join(lines, "\n") + "\n" + hint
}

// describeServerEnvironment names the environment a running server records in its metadata.
func describeServerEnvironment(meta serverMetadata) string {
	switch {
	case meta.BaseEnvironment != "":
		return fmt.Sprintf("base environment %q", meta.BaseEnvironment)
	case meta.EnvironmentVersion > 0:
		return fmt.Sprintf("environment version %d", meta.EnvironmentVersion)
	default:
		return "no base environment or environment version"
	}
}

// describeServerAccelerator names the accelerator a running server records in its metadata.
func describeServerAccelerator(accelerator string) string {
	if accelerator == "" {
		return "no accelerator (CPU)"
	}
	return fmt.Sprintf("accelerator %q", accelerator)
}

// needNewServerFor reports whether the connection must start a new server. running reports
// whether meta describes a server running for this session. baseEnvironment is the value
// resolved by resolveBaseEnvironment, empty when none was requested.
//
// A new server is started when none is running, or when the running one was started under a
// different usage policy or without keeping detached processes. Both are fixed at submission,
// so we can't retarget the existing server; the new server overwrites metadata.json, and its
// bootstrap terminates the running server on the cluster before starting (see cleanup() in
// ssh-server-bootstrap.py), which ends the previous run. The new server is submitted with the
// requested environment, so a server being replaced anyway is not checked for one.
//
// Unlike those, an environment mismatch alone does not replace the running server: other
// clients may be connected to it, and the request is better served by a different connection
// name. It returns errServerEnvironmentMismatch instead.
func needNewServerFor(meta serverMetadata, running bool, baseEnvironment string, opts ClientOptions) (bool, error) {
	if !running ||
		!usagePolicyMatches(meta.UsagePolicyID, opts.UsagePolicyID) ||
		!keepDetachedMatches(meta.KeepDetachedProcesses, opts.KeepDetachedProcesses) {
		return true, nil
	}
	if opts.IsServerlessMode() {
		if err := checkServerEnvironment(meta, opts.ConnectionName, baseEnvironment, opts.EnvironmentVersion, opts.Accelerator); err != nil {
			return false, err
		}
		if err := checkServerAcceleratorPool(meta, opts.ConnectionName, opts.AcceleratorPoolID); err != nil {
			return false, err
		}
	}
	return false, nil
}

func ensureSSHServerIsRunning(ctx context.Context, client *databricks.WorkspaceClient, version, secretScopeName string, opts ClientOptions) (string, int, string, error) {
	sessionID := opts.SessionIdentifier()
	// For dedicated clusters, use clusterID; for serverless, it will be read from metadata
	clusterID := opts.ClusterID

	// TODO (v.chen): the only planned check is a Jobs GetRun; an external run id could reuse
	// waitForSubmittedServer and runFailureIfTerminated instead of a callback and a second wait.
	if opts.ExternalServerCheck != nil {
		fetch := func(ctx context.Context) (serverMetadata, error) {
			return getServerMetadata(ctx, client, sessionID, clusterID, version, opts.Liteswap)
		}
		// The wait can last as long as the run waits for compute, so show that time passes.
		sp := cmdio.NewSpinner(ctx, cmdio.WithElapsedTime())
		meta, err := waitForExternalServer(ctx, fetch, opts.ExternalServerCheck, waitStatusUpdater(ctx, sp.Update), opts.ExternalServerTimeout, serverMetadataPollInterval)
		sp.Close()
		if err != nil {
			return "", 0, "", err
		}
		return meta.UserName, meta.Port, meta.ClusterID, nil
	}

	// Resolved up front so the reuse check below compares the same canonical value the server
	// recorded when it was submitted.
	var baseEnvironment string
	if opts.IsServerlessMode() && opts.BaseEnvironment != "" {
		err := RetryWhileOffline(ctx, opts.StartupDeadline, func(ctx context.Context) error {
			var err error
			baseEnvironment, err = resolveBaseEnvironment(ctx, client, opts.BaseEnvironment, opts.Accelerator)
			return err
		})
		if err != nil {
			return "", 0, "", &serverStartError{reason: protos.SshTunnelServerStartFailureBaseEnvironmentFailed, err: err}
		}
	}

	// Retried while offline so that a lookup that never reached the workspace does not read as
	// "no server running" and submit a new one. Nothing after the submit below is retried: a
	// retry there could start a second server.
	var meta serverMetadata
	err := RetryWhileOffline(ctx, opts.StartupDeadline, func(ctx context.Context) error {
		var err error
		meta, err = getServerMetadata(ctx, client, sessionID, clusterID, version, opts.Liteswap)
		return err
	})
	// This includes errDriverProxyForbidden: a new server would be refused the same way. A lookup
	// that is still offline once the retries end, or that a retry ended at the deadline, says
	// nothing about the server either, so it does not submit one.
	if err != nil && isLookupFailure(err) {
		return "", 0, "", &serverStartError{reason: protos.SshTunnelServerStartFailureLookupFailed, err: err}
	}

	needNewServer, err := needNewServerFor(meta, err == nil, baseEnvironment, opts)
	if err != nil {
		return "", 0, "", err
	}
	if needNewServer {
		cmdio.LogString(ctx, "Starting SSH server...")

		runID, submitErr := submitSSHTunnelJob(ctx, client, version, secretScopeName, baseEnvironment, opts)
		if submitErr != nil {
			return "", 0, "", fmt.Errorf("failed to submit and start ssh server job: %w", submitErr)
		}

		sp := cmdio.NewSpinner(ctx, cmdio.WithElapsedTime())
		defer sp.Close()
		sp.Update(externalServerWaitStatus)
		lookup := func() (serverMetadata, error) {
			return getServerMetadata(ctx, client, sessionID, clusterID, version, opts.Liteswap)
		}
		meta, err = waitForSubmittedServer(ctx, client, runID, baseEnvironment, opts, lookup)
		if err != nil {
			return "", 0, "", err
		}
	} else if msg := describeServerSettingsMismatch(meta, opts); msg != "" {
		// Only a reused server keeps other settings: a new one is submitted with the requested ones.
		cmdio.LogString(ctx, cmdio.Yellow(ctx, msg))
	}

	return meta.UserName, meta.Port, meta.ClusterID, nil
}

// waitForSubmittedServer polls lookup until the server submitted as runID publishes metadata
// that the connection accepts, or until the run fails or serverMetadataTimeout passes.
// baseEnvironment is the value resolved by resolveBaseEnvironment, empty when none was requested.
func waitForSubmittedServer(ctx context.Context, client *databricks.WorkspaceClient, runID int64, baseEnvironment string, opts ClientOptions, lookup func() (serverMetadata, error)) (serverMetadata, error) {
	maxRetries := int(serverMetadataTimeout / serverMetadataPollInterval)
	for retries := range maxRetries {
		if ctx.Err() != nil {
			// A cancellation is the user giving up and is reported as such. A deadline means the
			// server was still not ready when the connection ran out of time.
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return serverMetadata{}, &serverStartError{reason: protos.SshTunnelServerStartFailureServerNotReady, err: ctx.Err()}
			}
			return serverMetadata{}, ctx.Err()
		}
		meta, err := lookup()
		lookupErr := err
		if errors.Is(err, errDriverProxyForbidden) {
			cancelSSHServerRun(ctx, client, runID)
			return serverMetadata{}, err
		}
		// Accept only once metadata reflects the requested usage policy, so we don't latch
		// onto a server a previous connection started under a different policy before our new
		// server has overwritten metadata.json.
		if err == nil && !usagePolicyMatches(meta.UsagePolicyID, opts.UsagePolicyID) {
			err = fmt.Errorf("found a running SSH server with usage policy %q, waiting for the one with %q", meta.UsagePolicyID, opts.UsagePolicyID)
		}
		if err == nil && !keepDetachedMatches(meta.KeepDetachedProcesses, opts.KeepDetachedProcesses) {
			err = errors.New("found a running SSH server that does not keep detached processes, waiting for the one that does")
		}
		// The same goes for the environment: metadata.json can still describe a server another
		// connection started with a different environment. Treated as stale rather than as
		// errServerEnvironmentMismatch, since the server just submitted will replace it.
		if err == nil && opts.IsServerlessMode() && checkServerEnvironment(meta, opts.ConnectionName, baseEnvironment, opts.EnvironmentVersion, opts.Accelerator) != nil {
			err = errors.New("found a running SSH server with a different environment, waiting for the one just submitted")
		}
		if err == nil && opts.IsServerlessMode() && checkServerAcceleratorPool(meta, opts.ConnectionName, opts.AcceleratorPoolID) != nil {
			// The server this connect submitted could not confirm its pool, and waiting won't change that.
			if runID != 0 && meta.JobRunID == runID {
				return serverMetadata{}, &serverStartError{
					reason: protos.SshTunnelServerStartFailureRunFailedAfterStart,
					err:    fmt.Errorf("the ssh server started by run %d could not confirm --accelerator-pool-id %q, %s", runID, opts.AcceleratorPoolID, cancelUnverifiedRun(ctx, client, runID)),
				}
			}
			err = errors.New("found a running SSH server with a different accelerator pool, waiting for the one just submitted")
		}
		if err == nil {
			cmdio.LogString(ctx, "Health check successful, starting ssh WebSocket connection...")
			return meta, nil
		}
		// The metadata never appears if the bootstrap job dies after reaching RUNNING.
		// Surface the job's actual error instead of waiting out the full timeout with a
		// generic "metadata.json doesn't exist" message.
		if failure, terminated := runFailureIfTerminated(ctx, client, runID); terminated {
			return serverMetadata{}, &serverStartError{
				reason: protos.SshTunnelServerStartFailureRunFailedAfterStart,
				err:    fmt.Errorf("ssh server bootstrap job failed:\n%s", failure),
			}
		}
		if retries < maxRetries-1 {
			time.Sleep(serverMetadataPollInterval)
		} else {
			// A last lookup that could not read the server's state says nothing about whether
			// the server is up, so it is not reported as a server that never became ready.
			reason := protos.SshTunnelServerStartFailureServerNotReady
			if lookupErr != nil && isServerReadFailure(lookupErr) {
				reason = protos.SshTunnelServerStartFailureLookupFailed
			}
			return serverMetadata{}, &serverStartError{
				reason: reason,
				err:    fmt.Errorf("failed to start the ssh server: %w\n%s", err, describeRunFailure(ctx, client, runID)),
			}
		}
	}
	return serverMetadata{}, errors.New("failed to start the ssh server")
}

// isReconnectAttach reports whether Run attaches to a server a session already started, rather
// than starting the first one: a proxy reconnect passes the server's metadata, and an air ssh
// --run reconnect sets Reconnect.
func isReconnectAttach(opts ClientOptions) bool {
	return opts.ServerMetadata != "" || opts.Reconnect
}

// reattachesExternalServer reports whether Run reconnects to a server a caller's earlier session
// started, as `air ssh --run` does, and so reads that session's scope and key pair.
func reattachesExternalServer(opts ClientOptions) bool {
	return opts.ExternalServerCheck != nil && opts.Reconnect
}

// serverVersion is the CLI version whose folder holds the server's metadata: the one the external
// server runs, which for a reconnect can differ from this CLI's.
func serverVersion(opts ClientOptions) string {
	if opts.ServerVersion != "" {
		return opts.ServerVersion
	}
	return build.GetInfo().Version
}

// connectOutcome is the observed result of a connection attempt, collected by Run for telemetry.
type connectOutcome struct {
	// isSuccess reports whether the tunnel was established. It stays true when the SSH client
	// itself later exits non-zero, since by then the tunnel was up.
	isSuccess         bool
	isReconnect       bool
	serverStartTimeMs int64
	// errorCategory is set at the failure site. Empty means the failure was not attributed.
	errorCategory protos.SshTunnelErrorCategory
	// sshExtensionInstallFailure is why the Remote SSH extension install command failed, set
	// alongside an IDE_SSH_EXTENSION_INSTALL_FAILED errorCategory.
	sshExtensionInstallFailure protos.SshTunnelExtensionInstallFailure
	// binaryUploadStep and binaryUploadError are which upload step failed and the class of its
	// error, set alongside a BINARY_UPLOAD_FAILED errorCategory.
	binaryUploadStep  protos.SshTunnelBinaryUploadStep
	binaryUploadError protos.SshTunnelBinaryUploadError
	// serverStartFailure is the step of getting the SSH server running that failed, set
	// alongside a SERVER_START_TIMEOUT errorCategory.
	serverStartFailure protos.SshTunnelServerStartFailure
	err                error
	// ctxErr is the connect context's error when the outcome is logged. Tracked apart from err
	// because a step that shells out reports a killed child as *exec.ExitError, which carries no
	// trace of the cancellation. Only a cancellation counts as the user giving up: a deadline
	// would be a timeout, so category() matches the cause rather than testing for non-nil.
	ctxErr error
	// localClient is what the local ssh client on PATH reported about itself.
	localClient openssh.Client
}

// startLocalSSHClientProbe probes the local ssh client in the background and returns a function
// that collects the result. Starting early means the probe has usually finished by the time the
// command ends; collecting waits for the rest only briefly, so a hanging ssh does not hold up a
// connect that fails at once, and the telemetry leaves out what the probe had not read. The
// probe runs under ctx, so a Ctrl-C stops it too. It is a package-level var so tests can stub
// the probe.
var startLocalSSHClientProbe = func(ctx context.Context) func() openssh.Client {
	return openssh.Start(ctx).Collect
}

// ideCommandErrorCategory tells a broken IDE command override apart from a command missing on
// PATH: the first points at whatever set the override, the second at the user's machine.
func ideCommandErrorCategory(err error) protos.SshTunnelErrorCategory {
	if errors.Is(err, vscode.ErrIDECommandOverrideInvalid) {
		return protos.SshTunnelErrorCategoryIDECommandOverrideInvalid
	}
	return protos.SshTunnelErrorCategoryIDECommandNotOnPath
}

// sshExtensionErrorCategory attributes a Remote SSH extension check failure to the outcome that
// caused it. The four are kept apart because they imply different fixes, and because only the
// first two can occur under --auto-approve, which the IDE button always passes -- so a shift
// between them and the consent outcomes distinguishes button traffic from direct CLI use.
func sshExtensionErrorCategory(err error) protos.SshTunnelErrorCategory {
	switch {
	case errors.Is(err, vscode.ErrSSHExtensionListFailed):
		return protos.SshTunnelErrorCategoryIDESSHExtensionListFailed
	case errors.Is(err, vscode.ErrSSHExtensionInstallFailed):
		return protos.SshTunnelErrorCategoryIDESSHExtensionInstallFailed
	case errors.Is(err, vscode.ErrSSHExtensionInstallDeclined):
		return protos.SshTunnelErrorCategoryIDESSHExtensionInstallDeclined
	case errors.Is(err, vscode.ErrSSHExtensionInstallUnavailable):
		return protos.SshTunnelErrorCategoryIDESSHExtensionInstallUnavailable
	}
	// CheckIDESSHExtension wraps a sentinel on every failure path, so this is only reachable if
	// a new one is added without a category. UNKNOWN keeps it countable; see category() below.
	return protos.SshTunnelErrorCategoryUnknown
}

// category returns the error category to report. Once the tunnel is up nothing that follows is a
// connection failure, so an established session reports only how it ended, and only the proxy can
// say that. For a connection attempt, an interruption means the user gave up, whichever call
// happened to observe it first, so it wins over the category recorded at the failure site; an
// unattributed attempt is reported as UNKNOWN so that it stays countable.
func (o connectOutcome) category() protos.SshTunnelErrorCategory {
	if o.err == nil {
		return protos.SshTunnelErrorCategoryUnspecified
	}
	if o.isSuccess {
		// proxySessionEndCategory is the only thing that sets a category this late, so an empty
		// one means the session simply ended: an interruption, an ordinary exit, or a non-zero
		// exit from the ssh client or the user's own remote command. None is a tunnel failure.
		if o.errorCategory != "" {
			return o.errorCategory
		}
		return protos.SshTunnelErrorCategoryUnspecified
	}
	// A Ctrl-C at a prompt, such as the node picker, ends only the prompt: ctx stays live.
	if errors.Is(o.ctxErr, context.Canceled) || errors.Is(o.err, context.Canceled) || errors.Is(o.err, cmdio.ErrCtrlC) {
		return protos.SshTunnelErrorCategoryUserAborted
	}
	if o.errorCategory == "" {
		return protos.SshTunnelErrorCategoryUnknown
	}
	return o.errorCategory
}

// proxySessionEndCategory attributes how a proxy-mode session ended. A dropped websocket is
// checked first on purpose: a drop that lands during a handover surfaces from either the
// receiving loop or the handover goroutine, whichever the errgroup records first, and it
// should be counted as a drop in both cases. HANDOVER_FAILED is then only the handover's own
// failures. An unrecognized error is left unattributed - normalizeProxyError already maps a
// clean finish and a user interrupt to nil.
func proxySessionEndCategory(err error) protos.SshTunnelErrorCategory {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, proxy.ErrWebsocketDropped):
		return protos.SshTunnelErrorCategoryWebsocketDropped
	case errors.Is(err, proxy.ErrHandoverFailed):
		return protos.SshTunnelErrorCategoryHandoverFailed
	case errors.Is(err, proxy.ErrConnectFailed):
		return protos.SshTunnelErrorCategoryWebsocketConnectFailed
	default:
		return ""
	}
}

func logSshTunnelEvent(ctx context.Context, opts ClientOptions, outcome connectOutcome) {
	telemetry.Log(ctx, protos.DatabricksCliLog{
		SshTunnelEvent: buildSshTunnelEvent(opts, outcome),
	})
}

// buildSshTunnelEvent maps the connection options and outcome onto the telemetry
// event. It is separated from logSshTunnelEvent so the field mapping can be unit tested.
func buildSshTunnelEvent(opts ClientOptions, outcome connectOutcome) *protos.SshTunnelEvent {
	computeType := protos.SshTunnelComputeTypeDedicated
	if opts.IsServerlessMode() {
		computeType = protos.SshTunnelComputeTypeServerless
	}

	var clientMode protos.SshTunnelClientMode
	switch {
	case opts.ProxyMode:
		clientMode = protos.SshTunnelClientModeProxy
	case opts.IDE != "":
		clientMode = protos.SshTunnelClientModeIDE
	default:
		clientMode = protos.SshTunnelClientModeSSH
	}

	// The install reason is reported only with its own category: an install the user
	// interrupted reports USER_ABORTED, and the killed child's output explains nothing.
	category := outcome.category()
	var installFailure protos.SshTunnelExtensionInstallFailure
	if category == protos.SshTunnelErrorCategoryIDESSHExtensionInstallFailed {
		installFailure = outcome.sshExtensionInstallFailure
	}
	// Likewise for the upload failure: an upload the user interrupted reports USER_ABORTED.
	var uploadStep protos.SshTunnelBinaryUploadStep
	var uploadError protos.SshTunnelBinaryUploadError
	if category == protos.SshTunnelErrorCategoryBinaryUploadFailed {
		uploadStep = outcome.binaryUploadStep
		uploadError = outcome.binaryUploadError
	}
	// Likewise for the server start step: an interrupted start reports USER_ABORTED.
	var serverStartFailure protos.SshTunnelServerStartFailure
	if category == protos.SshTunnelErrorCategoryServerStartTimeout {
		serverStartFailure = outcome.serverStartFailure
	}

	return &protos.SshTunnelEvent{
		ComputeType:        computeType,
		AcceleratorType:    opts.Accelerator,
		IdeType:            opts.IDE,
		ClientMode:         clientMode,
		IsReconnect:        outcome.isReconnect,
		AutoStartCluster:   opts.AutoStartCluster,
		ServerStartTimeMs:  outcome.serverStartTimeMs,
		IsSuccess:          outcome.isSuccess,
		HasBaseEnvironment: opts.BaseEnvironment != "",
		EnvironmentVersion: opts.submittedEnvironmentVersion(),
		HasUsagePolicy:     opts.UsagePolicyID != "",
		// The connect side can only report that the knob was asked for. Whether any detached
		// process was there to keep is reported by the server, at teardown.
		KeepDetachedRequested:      opts.KeepDetachedProcesses,
		ErrorCategory:              category,
		SshExtensionInstallFailure: installFailure,
		BinaryUploadStep:           uploadStep,
		BinaryUploadError:          uploadError,
		ServerStartFailure:         serverStartFailure,
		LocalSshClient:             outcome.localClient.Telemetry(),
	}
}

// externalServerWaitStatus is the wait's text when its check has no status of its own, and the
// text of `ssh connect`'s wait for a server it submitted.
const externalServerWaitStatus = "Waiting for the SSH server to start..."

// waitStatusUpdater shows each new wait status on the spinner, which shows only the elapsed time
// until there is one. A non-interactive stderr (agents, CI, pipes) gets no spinner, so
// there each new status is printed as one line instead, as `air run --watch` does.
func waitStatusUpdater(ctx context.Context, spinnerUpdate func(string)) func(string) {
	// TODO(CNXT-2892): pin the non-terminal lines in an acceptance test once libs/testserver
	// models the ai-training config check and a pending run with a status message.
	interactive := cmdio.GetInteractiveMode(ctx) != cmdio.InteractiveModeNone
	var last string
	return func(status string) {
		if status == last {
			return
		}
		last = status
		if interactive {
			spinnerUpdate(status)
		} else {
			cmdio.LogProgress(ctx, status)
		}
	}
}

// waitForExternalServer polls fetch until the server's metadata appears. As after a submit, every
// fetch error but errDriverProxyForbidden is retried. Each check's status, or the default text when
// it has none, goes to update.
func waitForExternalServer(ctx context.Context, fetch func(context.Context) (serverMetadata, error), check func(context.Context) (string, error), update func(string), timeout, interval time.Duration) (serverMetadata, error) {
	// check and fetch run under the deadline too, so a call that hangs can't hold the wait past it.
	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var lastErr error
	// The check's last status, which says what the wait was for if it times out.
	var lastStatus string
	for waitCtx.Err() == nil {
		status, err := check(waitCtx)
		if err != nil {
			if waitCtx.Err() != nil {
				break
			}
			return serverMetadata{}, fmt.Errorf("the SSH server will not start: %w", err)
		}
		// The check's own status says what the wait is for as soon as it is known. The default text
		// waits for a fetch that found no server, so a server that is already up prints nothing.
		if status != "" {
			update(status)
		}
		lastStatus = status
		meta, err := fetch(waitCtx)
		if err == nil || errors.Is(err, errDriverProxyForbidden) {
			return meta, err
		}
		if status == "" {
			update(externalServerWaitStatus)
		}
		// A fetch cut off by the deadline says nothing about the server; keep an earlier cause.
		if waitCtx.Err() == nil || lastErr == nil {
			lastErr = err
		}
		select {
		case <-waitCtx.Done():
		case <-time.After(interval):
		}
	}
	if ctx.Err() != nil {
		return serverMetadata{}, ctx.Err()
	}
	if lastErr == nil {
		lastErr = context.DeadlineExceeded
	}
	if lastStatus != "" {
		// A status ends in "..." on screen, which would land mid-sentence here.
		return serverMetadata{}, fmt.Errorf("the SSH server did not start within %s (last status: %s): %w", timeout, strings.TrimSuffix(lastStatus, "..."), lastErr)
	}
	return serverMetadata{}, fmt.Errorf("the SSH server did not start within %s: %w", timeout, lastErr)
}

// notConnectedError marks a failure before the IDE launched or ssh started.
type notConnectedError struct{ error }

func (e notConnectedError) Unwrap() error { return e.error }

// NotConnected marks err as a failure before a session started, for an external server's caller.
func NotConnected(err error) error {
	return notConnectedError{err}
}

// IsNotConnected reports whether err ended an external-server connection before a session started.
func IsNotConnected(err error) bool {
	_, ok := errors.AsType[notConnectedError](err)
	return ok
}

// CheckExternalServerPreconditions runs, and logs, Run's local checks before the caller's server starts.
//
//deadcode:allow called through libs/ssh/cmd.CheckAttach by `air ssh` in cmd/air
func CheckExternalServerPreconditions(ctx context.Context, client *databricks.WorkspaceClient, opts ClientOptions) error {
	category, err := checkLocalPreconditions(ctx, client, opts)
	if err == nil && opts.IDE == "" {
		if _, lookErr := exec.LookPath("ssh"); lookErr != nil {
			err = fmt.Errorf("the ssh client was not found on PATH: %w", lookErr)
		}
	}
	if err != nil {
		LogExternalServerFailure(ctx, opts, category, err)
	}
	return err
}

// LogExternalServerFailure logs a prepare step's failure under the category Run gives that step.
// TODO (v.chen): give external-server events their own categories: an ended run reads as
// SERVER_START_TIMEOUT, a missing ssh has none, and the start time includes compute queueing.
func LogExternalServerFailure(ctx context.Context, opts ClientOptions, category protos.SshTunnelErrorCategory, err error) {
	logSshTunnelEvent(ctx, opts, connectOutcome{
		isReconnect:                isReconnectAttach(opts),
		errorCategory:              category,
		sshExtensionInstallFailure: sshExtensionInstallFailureOf(err),
		err:                        err,
		ctxErr:                     ctx.Err(),
	})
}
