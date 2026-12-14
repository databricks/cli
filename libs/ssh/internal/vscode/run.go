package vscode

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/ssh/internal/tailwriter"
	"github.com/databricks/cli/libs/telemetry/protos"
	"golang.org/x/mod/semver"
)

// Options as they can be set via --ide flag.
const (
	VSCodeOption = "vscode"
	CursorOption = "cursor"
)

type ideDescriptor struct {
	Option                 string
	Command                string
	Name                   string
	InstallURL             string
	AppName                string
	SSHExtensionID         string
	SSHExtensionName       string
	MinSSHExtensionVersion string
	// DefaultExtensions are seeded into the remote IDE's
	// "remote.SSH.defaultExtensions" setting so they auto-install on the remote.
	DefaultExtensions []string
	// IncompatibleExtensions are removed from "remote.SSH.defaultExtensions" if
	// present. Used to heal settings written by older CLI builds that seeded
	// extensions which hang this IDE's remote auto-install.
	IncompatibleExtensions []string
	// LaunchArgs are extra flags passed to the IDE command before "--remote"
	// when opening the remote window.
	LaunchArgs []string
}

var vsCodeIDE = ideDescriptor{
	Option:           VSCodeOption,
	Command:          "code",
	Name:             "VS Code",
	InstallURL:       "https://code.visualstudio.com/",
	AppName:          "Code",
	SSHExtensionID:   "ms-vscode-remote.remote-ssh",
	SSHExtensionName: "Remote - SSH",
	// Earlier versions might work too, 0.120.0 is a safe not-too-old pick
	MinSSHExtensionVersion: "0.120.0",
	DefaultExtensions:      []string{pythonExtension, jupyterExtension, databricksExtension},
}

var cursorIDE = ideDescriptor{
	Option:           CursorOption,
	Command:          "cursor",
	Name:             "Cursor",
	InstallURL:       "https://cursor.com/",
	AppName:          "Cursor",
	SSHExtensionID:   "anysphere.remote-ssh",
	SSHExtensionName: "Remote - SSH",
	// Earlier versions don't support remote.SSH.serverPickPortsFromRange option
	MinSSHExtensionVersion: "1.0.32",
	// Cursor's marketplace silently remaps ms-python.python -> anysphere.python
	// (and Pylance -> anysphere.cursorpyright), which forms a circular dependency
	// and hangs the remote auto-install indefinitely. Cursor ships its own Python
	// stack anyway, so we only seed the Databricks extension here and let the user
	// (or that extension) pull in Python/Jupyter as needed. See DECO-27339.
	DefaultExtensions: []string{databricksExtension},
	// Heal settings written by older CLI builds: these are the extensions that
	// trigger the Cursor remap hang, so strip them from defaultExtensions if a
	// prior `ssh connect --ide cursor` left them behind. See DECO-27339.
	IncompatibleExtensions: []string{pythonExtension, jupyterExtension},
	// Cursor 3.x defaults new windows to the "Agents Window", which swallows the
	// "--remote" request and never opens the remote editor. --classic forces a
	// classic editor window so the remote workspace actually opens. See DECO-27339.
	LaunchArgs: []string{"--classic"},
}

// IDECommandEnv overrides the IDE command with an absolute path. The VS Code extension sets it
// to the running editor's own CLI, so connecting doesn't depend on the command being on PATH. It
// replaces the command of whichever IDE --ide selects, so it must point at that IDE's CLI.
const IDECommandEnv = "DATABRICKS_SSH_IDE_COMMAND"

// ErrIDECommandOverrideInvalid is returned when the IDECommandEnv override can't be run. It is
// kept apart from a command missing on PATH because it points at whatever set the variable
// rather than at the user's PATH.
var ErrIDECommandOverrideInvalid = errors.New("IDE command override is not runnable")

func getIDE(option string) ideDescriptor {
	if option == CursorOption {
		return cursorIDE
	}
	return vsCodeIDE
}

// ideCommand returns the command to run the IDE CLI with: the IDECommandEnv override if set,
// otherwise the IDE's command name to look up on PATH.
func ideCommand(ctx context.Context, ide ideDescriptor) string {
	if command := env.Get(ctx, IDECommandEnv); command != "" {
		return command
	}
	return ide.Command
}

// CheckIDECommand verifies the IDE CLI command is available.
func CheckIDECommand(ctx context.Context, option string) error {
	ide := getIDE(option)

	if command := env.Get(ctx, IDECommandEnv); command != "" {
		if !filepath.IsAbs(command) {
			return fmt.Errorf("%w: %s must be an absolute path, got %q", ErrIDECommandOverrideInvalid, IDECommandEnv, command)
		}
		if _, err := exec.LookPath(command); err != nil {
			return fmt.Errorf("%w: %s command %s from %s: %w", ErrIDECommandOverrideInvalid, ide.Name, command, IDECommandEnv, err)
		}
		return nil
	}

	if _, err := exec.LookPath(ide.Command); err == nil {
		return nil
	}
	return fmt.Errorf(
		"%q command not found on PATH. To fix this:\n"+
			"1. Install %s from %s\n"+
			"2. Open the Command Palette (Cmd+Shift+P / Ctrl+Shift+P) and run \"Shell Command: Install '%s' command\"\n"+
			"3. Restart your terminal",
		ide.Command, ide.Name, ide.InstallURL, ide.Command,
	)
}

// parseExtensionVersion finds the version of the given extension in the output
// of "<command> --list-extensions --show-versions" (one "name@version" per line).
func parseExtensionVersion(output, extensionID string) (string, bool) {
	for line := range strings.SplitSeq(output, "\n") {
		name, version, ok := strings.Cut(strings.TrimSpace(line), "@")
		if ok && name == extensionID {
			return version, true
		}
	}
	return "", false
}

func isExtensionVersionAtLeast(version, minVersion string) bool {
	v := "v" + version
	return semver.IsValid(v) && semver.Compare(v, "v"+minVersion) >= 0
}

// The ways CheckIDESSHExtension can fail. Callers match these with errors.Is to attribute a
// failure without matching on message text. They are separate because they call for different
// fixes: a list failure means the check never ran, an install failure points at the marketplace
// or a policy blocking it, and the two consent outcomes cannot happen under --auto-approve.
var (
	ErrSSHExtensionListFailed         = errors.New("could not list installed extensions")
	ErrSSHExtensionInstallFailed      = errors.New("could not install the Remote SSH extension")
	ErrSSHExtensionInstallDeclined    = errors.New("install of the Remote SSH extension declined")
	ErrSSHExtensionInstallUnavailable = errors.New("cannot prompt to install the Remote SSH extension")
)

// consentError renders only the message written for the user while still matching its sentinel
// via errors.Is. The two exec failures wrap theirs with %w instead: their message ends in the
// underlying error, so the sentinel reads as a natural prefix. A consent message is a full
// sentence that already states the problem, and prefixing it would lead with an internal tag
// and then restate what follows.
type consentError struct {
	msg      string
	sentinel error
}

func (e *consentError) Error() string { return e.msg }

func (e *consentError) Unwrap() error { return e.sentinel }

// consentErrorf formats a user-facing message and tags it with sentinel.
func consentErrorf(sentinel error, format string, args ...any) error {
	return &consentError{msg: fmt.Sprintf(format, args...), sentinel: sentinel}
}

// InstallError is returned when the command installing the Remote SSH extension failed: it
// could not be started, or the IDE exited non-zero. It matches ErrSSHExtensionInstallFailed
// and carries a coarse reason for telemetry. Its message is the same as a plain wrap of the
// sentinel and the exec error, so the reason never reaches the user.
type InstallError struct {
	IDEName string
	Reason  protos.SshTunnelExtensionInstallFailure
	Err     error
}

func (e *InstallError) Error() string {
	return fmt.Sprintf("%s in %s: %s", ErrSSHExtensionInstallFailed, e.IDEName, e.Err)
}

func (e *InstallError) Unwrap() []error { return []error{ErrSSHExtensionInstallFailed, e.Err} }

// installFailureNeedles maps text the IDE CLI prints on a failed install to the reason it
// indicates. The order matters: the first match wins, so the specific cases come before the
// generic ones (a TLS-inspecting proxy can also reset connections, and the certificate is the
// cause). The extension-not-found message is matched separately because it names the extension.
//
// The messages come from VS Code's extension management, which Cursor shares:
//   - https://github.com/microsoft/vscode/blob/1.150.0/src/vs/platform/extensionManagement/common/extensionManagementCLI.ts
//   - https://github.com/microsoft/vscode/blob/1.150.0/src/vs/platform/extensionManagement/common/abstractExtensionManagementService.ts
//
// The error codes are Node's:
//   - https://nodejs.org/api/tls.html#x509-certificate-error-codes
//   - https://nodejs.org/api/errors.html#common-system-errors
var installFailureNeedles = []struct {
	reason  protos.SshTunnelExtensionInstallFailure
	needles []string
}{
	{protos.SshTunnelExtensionInstallFailureMarketplaceDisabled, []string{"Marketplace is not enabled"}},
	{protos.SshTunnelExtensionInstallFailureNotAllowed, []string{"cannot be installed because"}},
	{protos.SshTunnelExtensionInstallFailureIncompatible, []string{
		"is not compatible with the current version of",
		"is not available in",
	}},
	{protos.SshTunnelExtensionInstallFailureTLSCertificate, []string{
		"UNABLE_TO_GET_ISSUER_CERT_LOCALLY",
		"UNABLE_TO_VERIFY_LEAF_SIGNATURE",
		"SELF_SIGNED_CERT_IN_CHAIN",
		"DEPTH_ZERO_SELF_SIGNED_CERT",
		"CERT_HAS_EXPIRED",
		"unable to get local issuer certificate",
		"self signed certificate",
		"self-signed certificate",
	}},
	{protos.SshTunnelExtensionInstallFailureNetwork, []string{
		"ENOTFOUND",
		"EAI_AGAIN",
		"ETIMEDOUT",
		"ECONNREFUSED",
		"ECONNRESET",
		"ENETUNREACH",
		"EHOSTUNREACH",
		"socket hang up",
		"XHR failed",
		"XHR timeout",
	}},
	{protos.SshTunnelExtensionInstallFailurePermissionDenied, []string{"EACCES", "EPERM"}},
}

// installOutputTailBytes bounds how much of each install output stream is kept for
// classifyInstallFailure. The IDE prints why the install failed as it exits, so the tail holds
// it, and the bound keeps a chatty or stuck install from growing memory without limit.
const installOutputTailBytes = 16 * 1024

// classifyInstallFailure says why the command installing extensionID failed, from the error it
// returned and the tail of the output it printed.
//
// Matching on text is deliberate here. The output comes from an external process that has no
// typed errors and exits 1 for every failure, so its text is the only signal there is. The
// result feeds only telemetry, never control flow or what the user is told, so a miss costs no
// more than an OTHER. VS Code localizes its own messages but not Node's error codes, so with a
// non-English display language the marketplace, policy and compatibility cases fall through to
// OTHER while the TLS, network and permission cases are still recognized.
func classifyInstallFailure(runErr error, output, extensionID string) protos.SshTunnelExtensionInstallFailure {
	if _, ok := errors.AsType[*exec.ExitError](runErr); !ok {
		return protos.SshTunnelExtensionInstallFailureNotStarted
	}
	if strings.Contains(output, "Extension '"+extensionID+"' not found") {
		return protos.SshTunnelExtensionInstallFailureNotFound
	}
	for _, entry := range installFailureNeedles {
		for _, needle := range entry.needles {
			if strings.Contains(output, needle) {
				return entry.reason
			}
		}
	}
	return protos.SshTunnelExtensionInstallFailureOther
}

// CheckIDESSHExtension verifies that the required Remote SSH extension is installed
// with a compatible version, and offers to install/update it if not.
// When autoApprove is true, the extension is installed without asking.
//
// Every returned error wraps one of the Err* sentinels above.
func CheckIDESSHExtension(ctx context.Context, option string, autoApprove bool) error {
	ide := getIDE(option)

	command := ideCommand(ctx, ide)

	out, err := exec.CommandContext(ctx, command, "--list-extensions", "--show-versions").Output()
	if err != nil {
		return fmt.Errorf("%w in %s: %w", ErrSSHExtensionListFailed, ide.Name, err)
	}

	version, found := parseExtensionVersion(string(out), ide.SSHExtensionID)
	if found && isExtensionVersionAtLeast(version, ide.MinSSHExtensionVersion) {
		return nil
	}

	var msg string
	if !found {
		msg = fmt.Sprintf("Required extension %q is not installed in %s.", ide.SSHExtensionName, ide.Name)
	} else {
		msg = fmt.Sprintf("Extension %q version %s is installed, but version >= %s is required.",
			ide.SSHExtensionName, version, ide.MinSSHExtensionVersion)
	}

	if !autoApprove {
		if !cmdio.IsPromptSupported(ctx) {
			return consentErrorf(ErrSSHExtensionInstallUnavailable,
				"%s Install it with: %s --install-extension %s, or pass --auto-approve",
				msg, command, ide.SSHExtensionID)
		}

		// Cancelable, so a Ctrl-C that cancels ctx ends the prompt instead of leaving it to Enter.
		ans, err := cmdio.AskCancelable(ctx, msg+" Would you like to install it? [y/N]", "")
		if err != nil {
			return fmt.Errorf("%w: %w", ErrSSHExtensionInstallUnavailable, err)
		}
		if ans = strings.ToLower(strings.TrimSpace(ans)); ans != "y" && ans != "yes" {
			return consentErrorf(ErrSSHExtensionInstallDeclined,
				"%s Install it with: %s --install-extension %s",
				msg, command, ide.SSHExtensionID)
		}
	} else {
		cmdio.LogString(ctx, msg+" Installing automatically (--auto-approve).")
	}

	cmdio.LogString(ctx, fmt.Sprintf("Installing %q...", ide.SSHExtensionName))
	installCmd := exec.CommandContext(ctx, command, "--install-extension", ide.SSHExtensionID, "--force")
	// The user keeps seeing the IDE's output as it is printed; the tail of it is kept to classify
	// a failure. One tail per stream: os/exec copies each from its own goroutine.
	stdoutTail := &tailwriter.Writer{MaxBytes: installOutputTailBytes}
	stderrTail := &tailwriter.Writer{MaxBytes: installOutputTailBytes}
	installCmd.Stdout = io.MultiWriter(os.Stdout, stdoutTail)
	installCmd.Stderr = io.MultiWriter(os.Stderr, stderrTail)
	if err := installCmd.Run(); err != nil {
		reason := classifyInstallFailure(err, stdoutTail.String()+stderrTail.String(), ide.SSHExtensionID)
		log.Debugf(ctx, "Install of the Remote SSH extension in %s failed, reason: %s", ide.Name, reason)
		return &InstallError{IDEName: ide.Name, Reason: reason, Err: err}
	}
	return nil
}

// remoteLaunchArgs builds the arguments that open a remote window on the tunnel
// host at remotePath.
//
// The remote authority is the SSH host alias alone, without a "<user>@" prefix.
// The host config the CLI writes for the connection already carries a User
// directive (see sshconfig.GenerateHostConfig), and on serverless the remote OS
// user is a fresh per-instance name (spark-<uuid>), so including it would give
// every connect a different authority. VS Code keys the "previously opened
// folders" it lists under a host by URI, so a per-connect authority added a
// duplicate row to the Remote Explorer on every `ssh connect --ide`.
func remoteLaunchArgs(ide ideDescriptor, connectionName, remotePath string) []string {
	// Format: ssh-remote+<connection_name> <remote_path>
	remoteURI := "ssh-remote+" + connectionName
	return append(append([]string{}, ide.LaunchArgs...), "--remote", remoteURI, remotePath)
}

// LaunchIDE launches the IDE with a remote SSH connection using special "ssh-remote" URI format.
func LaunchIDE(ctx context.Context, ideOption, connectionName, remotePath string) error {
	ide := getIDE(ideOption)
	args := remoteLaunchArgs(ide, connectionName, remotePath)

	log.Infof(ctx, "Launching %s with args: %v", ideOption, args)

	ideCmd := exec.CommandContext(ctx, ideCommand(ctx, ide), args...)
	ideCmd.Stdout = os.Stdout
	ideCmd.Stderr = os.Stderr

	return ideCmd.Run()
}
