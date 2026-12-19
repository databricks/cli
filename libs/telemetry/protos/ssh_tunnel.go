package protos

type SshTunnelComputeType string

const (
	SshTunnelComputeTypeUnspecified SshTunnelComputeType = "TYPE_UNSPECIFIED"
	SshTunnelComputeTypeDedicated   SshTunnelComputeType = "DEDICATED"
	SshTunnelComputeTypeServerless  SshTunnelComputeType = "SERVERLESS"
)

type SshTunnelClientMode string

const (
	SshTunnelClientModeUnspecified SshTunnelClientMode = "TYPE_UNSPECIFIED"
	SshTunnelClientModeSSH         SshTunnelClientMode = "SSH_CLIENT"
	SshTunnelClientModeProxy       SshTunnelClientMode = "PROXY"
	SshTunnelClientModeIDE         SshTunnelClientMode = "IDE"
)

// SshTunnelErrorCategory is a coarse classification of why a connection attempt failed.
// The categories name the distinct early-return sites of the connect flow so a failure can
// be attributed without logging the error text, which carries cluster names, paths and user
// names.
//
// It also classifies how an established session ended, for the ends the CLI can attribute
// (the WEBSOCKET_* and HANDOVER_* categories). Those rows carry is_success = true, because
// the tunnel was established: use is_success to separate a failed connection attempt from a
// session that connected and was later cut short, and this field for the cause of either.
//
// IDE_SSH_EXTENSION_MISSING was retired in favor of the four IDE_SSH_EXTENSION_* categories
// below: it reported all four outcomes as one, and they call for different fixes. Rows written
// before the split still carry it, so a query spanning that release has to accept both.
type SshTunnelErrorCategory string

const (
	SshTunnelErrorCategoryUnspecified SshTunnelErrorCategory = "TYPE_UNSPECIFIED"

	// The IDE's shell command ("code"/"cursor") is not on PATH. A permanent per-machine
	// condition rather than a transient failure, so it is distinguished from the rest.
	SshTunnelErrorCategoryIDECommandNotOnPath SshTunnelErrorCategory = "IDE_COMMAND_NOT_ON_PATH"

	// The IDE command override (DATABRICKS_SSH_IDE_COMMAND, set by the VS Code extension) names
	// a command that can't be run. Distinct from IDE_COMMAND_NOT_ON_PATH because it points at
	// whatever set the override rather than at the user's PATH.
	SshTunnelErrorCategoryIDECommandOverrideInvalid SshTunnelErrorCategory = "IDE_COMMAND_OVERRIDE_INVALID"

	// The IDE's installed-extension list could not be read, so whether the Remote SSH
	// extension was present is unknown. Distinct from the install failures below because it
	// says nothing about the extension itself, only that the check could not run.
	SshTunnelErrorCategoryIDESSHExtensionListFailed SshTunnelErrorCategory = "IDE_SSH_EXTENSION_LIST_FAILED"

	// The Remote SSH extension was missing or too old, an install was attempted, and the IDE
	// rejected it. Points at the marketplace or a policy that forbids the install rather than
	// at anything the user chose: an install the user interrupted lands in USER_ABORTED.
	// SshTunnelEvent.SshExtensionInstallFailure says why the install command failed.
	SshTunnelErrorCategoryIDESSHExtensionInstallFailed SshTunnelErrorCategory = "IDE_SSH_EXTENSION_INSTALL_FAILED"

	// The user was asked to install the Remote SSH extension and declined. Unreachable with
	// --auto-approve, so absent from IDE-button traffic.
	SshTunnelErrorCategoryIDESSHExtensionInstallDeclined SshTunnelErrorCategory = "IDE_SSH_EXTENSION_INSTALL_DECLINED"

	// The Remote SSH extension was missing or too old and consent could not be obtained: no
	// --auto-approve and no usable prompt. Also unreachable with --auto-approve.
	SshTunnelErrorCategoryIDESSHExtensionInstallUnavailable SshTunnelErrorCategory = "IDE_SSH_EXTENSION_INSTALL_UNAVAILABLE"

	// IDE settings had to be updated for serverless but the update failed and the user
	// declined to continue (or --auto-approve turned the failure into an abort).
	SshTunnelErrorCategoryIDESettingsUpdateDeclined SshTunnelErrorCategory = "IDE_SETTINGS_UPDATE_DECLINED"

	// The cluster is not a dedicated single-user cluster, or it could not be inspected.
	SshTunnelErrorCategoryClusterAccessDenied SshTunnelErrorCategory = "CLUSTER_ACCESS_DENIED"

	// The cluster was not running and could not be started.
	SshTunnelErrorCategoryClusterStartFailed SshTunnelErrorCategory = "CLUSTER_START_FAILED"

	// Creating or reading the secret scope holding the SSH keys failed.
	SshTunnelErrorCategorySecretScopeFailed SshTunnelErrorCategory = "SECRET_SCOPE_FAILED"

	// Generating or persisting the local SSH key pair failed.
	SshTunnelErrorCategoryKeyGenerationFailed SshTunnelErrorCategory = "KEY_GENERATION_FAILED"

	// Uploading the SSH tunnel binaries to the workspace failed. SshTunnelEvent.BinaryUploadStep
	// says which step failed and SshTunnelEvent.BinaryUploadError what kind of error it hit.
	SshTunnelErrorCategoryBinaryUploadFailed SshTunnelErrorCategory = "BINARY_UPLOAD_FAILED"

	// The SSH server never became reachable: the bootstrap job failed to start, died, or
	// its metadata never appeared before the timeout. SshTunnelEvent.ServerStartFailure says
	// which step failed.
	SshTunnelErrorCategoryServerStartTimeout SshTunnelErrorCategory = "SERVER_START_TIMEOUT"

	// An administrator turned off port forwarding to serverless compute
	// (port_fwd_serverless_enabled), read from the setting before any compute was started.
	SshTunnelErrorCategoryPortForwardingDisabled SshTunnelErrorCategory = "PORT_FORWARDING_DISABLED"

	// The driver proxy refused a request to the SSH server with a 403, for a server that was
	// already running or for one that this connection started. Usually port forwarding to
	// serverless compute is off where the CLI cannot read that setting, but the 403 is not
	// specific to it, so this names what happened rather than the likely cause.
	SshTunnelErrorCategoryDriverProxyForbidden SshTunnelErrorCategory = "DRIVER_PROXY_FORBIDDEN"

	// The user interrupted the connection (Ctrl-C or a termination signal). Takes precedence
	// over the category of whichever step observed the interruption, including steps that shell
	// out to the IDE and see only a killed child process.
	SshTunnelErrorCategoryUserAborted SshTunnelErrorCategory = "USER_ABORTED"

	// The proxy could not establish its websocket to the SSH server at all. Distinguished
	// from WEBSOCKET_DROPPED so "never connected" is not counted as a mid-session drop.
	SshTunnelErrorCategoryWebsocketConnectFailed SshTunnelErrorCategory = "WEBSOCKET_CONNECT_FAILED"

	// An established proxy websocket stopped carrying traffic mid-session, ending the SSH
	// session with it. Typically a TCP reset from somewhere on the path between the client
	// and the workspace; the CLI cannot yet resume from it, so every occurrence is a
	// user-visible dropped session.
	SshTunnelErrorCategoryWebsocketDropped SshTunnelErrorCategory = "WEBSOCKET_DROPPED"

	// The periodic auth handover failed in a way that ended the session. A handover that
	// only failed to dial its replacement is not reported here: the session continues on
	// its existing connection.
	SshTunnelErrorCategoryHandoverFailed SshTunnelErrorCategory = "HANDOVER_FAILED"

	// A failure that does not correspond to any of the categories above. The connect path
	// attributes every per-environment blocker, so a rise here points at a CLI bug (or a new
	// failure mode that needs its own category) rather than a user's setup.
	SshTunnelErrorCategoryUnknown SshTunnelErrorCategory = "UNKNOWN"
)

// SshTunnelExtensionInstallFailure is why the command installing the Remote SSH extension failed:
// it could not be started, or the IDE exited non-zero, classified from the IDE CLI's output. Only the reason is recorded: the output itself names
// paths, proxies and hosts. Set only on IDE_SSH_EXTENSION_INSTALL_FAILED events.
type SshTunnelExtensionInstallFailure string

const (
	// The marketplace returned no extension with this ID ("Extension '<id>' not found."). Either
	// the IDE's marketplace doesn't carry it (a fork on Open VSX) or the query came back empty.
	SshTunnelExtensionInstallFailureNotFound SshTunnelExtensionInstallFailure = "EXTENSION_NOT_FOUND"

	// The IDE has no marketplace configured ("Marketplace is not enabled").
	SshTunnelExtensionInstallFailureMarketplaceDisabled SshTunnelExtensionInstallFailure = "MARKETPLACE_DISABLED"

	// An allowed-extensions setting or policy forbids it ("This extension cannot be installed because ...").
	SshTunnelExtensionInstallFailureNotAllowed SshTunnelExtensionInstallFailure = "NOT_ALLOWED"

	// No version of the extension supports this IDE version or platform.
	SshTunnelExtensionInstallFailureIncompatible SshTunnelExtensionInstallFailure = "INCOMPATIBLE"

	// TLS verification failed, typically a TLS-inspecting corporate proxy.
	SshTunnelExtensionInstallFailureTLSCertificate SshTunnelExtensionInstallFailure = "TLS_CERTIFICATE"

	// The marketplace could not be reached (DNS, refused, reset, timeout).
	SshTunnelExtensionInstallFailureNetwork SshTunnelExtensionInstallFailure = "NETWORK"

	// The IDE could not write its extensions directory (EACCES/EPERM).
	SshTunnelExtensionInstallFailurePermissionDenied SshTunnelExtensionInstallFailure = "PERMISSION_DENIED"

	// The install command could not be started at all (not an exit status from the IDE).
	SshTunnelExtensionInstallFailureNotStarted SshTunnelExtensionInstallFailure = "NOT_STARTED"

	// The IDE exited non-zero with output matching none of the above.
	SshTunnelExtensionInstallFailureOther SshTunnelExtensionInstallFailure = "OTHER"
)

// SshTunnelBinaryUploadStep is the step of the binary upload that failed. Set only on
// BINARY_UPLOAD_FAILED events.
type SshTunnelBinaryUploadStep string

const (
	// Resolving the user's home folder in the workspace, which the binaries are uploaded under.
	SshTunnelBinaryUploadStepWorkspaceDir SshTunnelBinaryUploadStep = "WORKSPACE_DIR"

	// Building the HTTP/1.1 upload client or the workspace files client.
	SshTunnelBinaryUploadStepClientSetup SshTunnelBinaryUploadStep = "CLIENT_SETUP"

	// Checking whether the binary is already in the workspace.
	SshTunnelBinaryUploadStepStat SshTunnelBinaryUploadStep = "STAT"

	// Creating the workspace folder for the release.
	SshTunnelBinaryUploadStepMkdir SshTunnelBinaryUploadStep = "MKDIR"

	// Getting the release archive: from GitHub, then PyPI, or from --releases-dir.
	SshTunnelBinaryUploadStepDownload SshTunnelBinaryUploadStep = "DOWNLOAD"

	// Uploading the archive to the workspace (workspace-files import-file).
	SshTunnelBinaryUploadStepUpload SshTunnelBinaryUploadStep = "UPLOAD"
)

// SshTunnelBinaryUploadError is a coarse class of the error the failed binary upload step hit.
// Only the class is recorded: the error text names paths, users and hosts. Set only on
// BINARY_UPLOAD_FAILED events.
//
// A DOWNLOAD failure can carry both the GitHub and the PyPI error. The class then describes the
// GitHub error, unless only the PyPI one matches a class; DIGEST_MISMATCH wins over both.
type SshTunnelBinaryUploadError string

const (
	// The workspace refused to create another object in the folder
	// (MAX_CHILD_NODE_SIZE_EXCEEDED). The API reports it as a 403, but it is a storage limit
	// rather than a missing permission.
	SshTunnelBinaryUploadErrorChildNodeLimit SshTunnelBinaryUploadError = "CHILD_NODE_LIMIT"

	// The API answered 401 or 403, or the workspace denied access to the path.
	SshTunnelBinaryUploadErrorPermissionDenied SshTunnelBinaryUploadError = "PERMISSION_DENIED"

	// A downloaded archive, from GitHub or PyPI, held a binary whose SHA-256 digest is not the one
	// this CLI carries for its release.
	SshTunnelBinaryUploadErrorDigestMismatch SshTunnelBinaryUploadError = "DIGEST_MISMATCH"

	// The API, or something on the way to it, answered 413.
	SshTunnelBinaryUploadErrorRequestTooLarge SshTunnelBinaryUploadError = "REQUEST_TOO_LARGE"

	// The API answered with a 5xx status.
	SshTunnelBinaryUploadErrorServerError SshTunnelBinaryUploadError = "SERVER_ERROR"

	// The API answered with any other error status.
	SshTunnelBinaryUploadErrorHTTPError SshTunnelBinaryUploadError = "HTTP_ERROR"

	// TLS certificate verification failed, typically a TLS-inspecting corporate proxy.
	SshTunnelBinaryUploadErrorTLS SshTunnelBinaryUploadError = "TLS"

	// The HTTP proxy refused the CONNECT, for example with 407 or 403.
	SshTunnelBinaryUploadErrorProxyRefused SshTunnelBinaryUploadError = "PROXY_REFUSED"

	// The host could not be reached: DNS, dial, or a proxy that could not reach it. Reported once
	// the CLI stopped retrying.
	SshTunnelBinaryUploadErrorNetwork SshTunnelBinaryUploadError = "NETWORK"

	// The connection was reset, or an HTTP/2 stream was reset, typically by a network
	// intermediary enforcing a request-body size limit.
	SshTunnelBinaryUploadErrorConnectionReset SshTunnelBinaryUploadError = "CONNECTION_RESET"

	// A deadline passed or a network operation timed out.
	SshTunnelBinaryUploadErrorTimeout SshTunnelBinaryUploadError = "TIMEOUT"

	// None of the above, for example an HTTP status from GitHub or PyPI, or a missing archive in
	// --releases-dir.
	SshTunnelBinaryUploadErrorOther SshTunnelBinaryUploadError = "OTHER"
)

// SshTunnelServerStartFailure is the step of getting the SSH server running that failed. It tells
// compute that was slow to start or had no capacity apart from a bootstrap run that died and from
// a server that ran but never answered. Set only on SERVER_START_TIMEOUT events.
type SshTunnelServerStartFailure string

const (
	// The --base-environment value could not be resolved or validated.
	SshTunnelServerStartFailureBaseEnvironmentFailed SshTunnelServerStartFailure = "BASE_ENVIRONMENT_FAILED"

	// Looking up the server failed in a way that says nothing about whether one is running
	// (offline, a deadline, or an unexpected error such as an auth error). Either the lookup for
	// an already running server failed, so no new one was submitted, or the last lookup after
	// a submit failed when the wait for the new server ended.
	SshTunnelServerStartFailureLookupFailed SshTunnelServerStartFailure = "LOOKUP_FAILED"

	// Preparing the workspace content directory, uploading the bootstrap notebook or submitting
	// the bootstrap job failed.
	SshTunnelServerStartFailureSubmitFailed SshTunnelServerStartFailure = "SUBMIT_FAILED"

	// The status of the submitted bootstrap run could not be read.
	SshTunnelServerStartFailureRunStatusFailed SshTunnelServerStartFailure = "RUN_STATUS_FAILED"

	// The bootstrap task did not reach RUNNING within the task startup timeout: compute was slow
	// to provision or had no capacity.
	SshTunnelServerStartFailureTaskStartTimeout SshTunnelServerStartFailure = "TASK_START_TIMEOUT"

	// The bootstrap run terminated before its task reached RUNNING.
	SshTunnelServerStartFailureRunFailedBeforeStart SshTunnelServerStartFailure = "RUN_FAILED_BEFORE_START"

	// The bootstrap run terminated after its task reached RUNNING, before the server answered.
	SshTunnelServerStartFailureRunFailedAfterStart SshTunnelServerStartFailure = "RUN_FAILED_AFTER_START"

	// The bootstrap task was running, but the server published no acceptable metadata or did
	// not pass its health check before the timeout.
	SshTunnelServerStartFailureServerNotReady SshTunnelServerStartFailure = "SERVER_NOT_READY"
)

// SshTunnelEvent is emitted when a user establishes an SSH tunnel connection
// via the Databricks CLI.
//
// Every bool below is populated on every event, so none of them carry
// omitempty: a genuine false must stay distinguishable from an older CLI that
// did not report the field. Events sent before CLI v1.14.0 omitted false
// entirely and land in the table as NULL, so queries spanning that cutover must
// count NULL as false (e.g. a failed connection is `is_success IS NULL` for
// pre-v1.14.0 rows and `is_success = false` after).
type SshTunnelEvent struct {
	// Type of compute: dedicated cluster or serverless.
	ComputeType SshTunnelComputeType `json:"compute_type,omitempty"`

	// GPU accelerator type for serverless compute.
	AcceleratorType string `json:"accelerator_type,omitempty"`

	// IDE that initiated the connection (e.g., "vscode", "cursor").
	IdeType string `json:"ide_type,omitempty"`

	// How the client is used: SSH client, proxy mode, or IDE mode.
	ClientMode SshTunnelClientMode `json:"client_mode,omitempty"`

	// Whether this is a reconnection to an existing session.
	IsReconnect bool `json:"is_reconnect"`

	// Whether the cluster was auto-started by the CLI.
	AutoStartCluster bool `json:"auto_start_cluster"`

	// Whether a custom base environment was set via --base-environment.
	// Only the presence is recorded: the flag value can be an env.yaml path
	// or display name carrying PII, so the value itself is not logged.
	HasBaseEnvironment bool `json:"has_base_environment"`

	// Time in milliseconds spent starting the SSH server.
	// Zero if server was already running.
	ServerStartTimeMs int64 `json:"server_start_time_ms"`

	// Whether the connection was successful.
	IsSuccess bool `json:"is_success"`

	// Serverless environment version the SSH server job is submitted with: the
	// --environment-version value or the CLI default. Unset for dedicated clusters and
	// for a custom base environment, which carries its own version.
	EnvironmentVersion int `json:"environment_version,omitempty"`

	// Whether a serverless usage policy was set via --usage-policy-id.
	// Only the presence is recorded, not the policy ID itself.
	HasUsagePolicy bool `json:"has_usage_policy"`

	// Whether the connection asked for detached processes (tmux, setsid, nohup) to
	// outlive the server via --keep-detached-processes. Only the request is recorded, not
	// the duration. Whether any such process actually existed at teardown is reported
	// separately by the server, in SshTunnelTeardownEvent.
	KeepDetachedRequested bool `json:"keep_detached_requested"`

	// Why the connection attempt failed, how an established session ended, or
	// TYPE_UNSPECIFIED when neither applies. Deliberately without omitempty: the field is
	// what identifies a failure's cause, so an empty value must not be silently dropped into
	// an indistinguishable NULL. Every failed connection attempt sets a category, falling
	// back to UNKNOWN; an established session sets one only for the ends the CLI can
	// attribute, since the ssh client and the user's own remote command also exit non-zero
	// here and neither is a tunnel failure.
	ErrorCategory SshTunnelErrorCategory `json:"error_category"`

	// Why the command installing the Remote SSH extension failed. Set only when ErrorCategory is
	// IDE_SSH_EXTENSION_INSTALL_FAILED, so omitempty: an absent value means "not an install
	// failure". Every such event sets a value, falling back to OTHER.
	SshExtensionInstallFailure SshTunnelExtensionInstallFailure `json:"ssh_extension_install_failure,omitempty"`

	// Which step of the binary upload failed, and the class of the error it hit. Set only when
	// ErrorCategory is BINARY_UPLOAD_FAILED, so omitempty: an absent value means "not an upload
	// failure". Every such event sets both, and the class falls back to OTHER.
	BinaryUploadStep  SshTunnelBinaryUploadStep  `json:"binary_upload_step,omitempty"`
	BinaryUploadError SshTunnelBinaryUploadError `json:"binary_upload_error,omitempty"`

	// Which step of getting the SSH server running failed. Set only when ErrorCategory is
	// SERVER_START_TIMEOUT, so omitempty: an absent value means "not a server start failure".
	ServerStartFailure SshTunnelServerStartFailure `json:"server_start_failure,omitempty"`

	// The local ssh client on PATH, probed when the event is logged. Omitted when nothing
	// could be learned about it.
	LocalSshClient *SshLocalClient `json:"local_ssh_client,omitempty"`
}
