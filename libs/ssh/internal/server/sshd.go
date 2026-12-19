package server

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/ssh/internal/agentlauncher"
	"github.com/databricks/cli/libs/ssh/keys"
	"github.com/databricks/databricks-sdk-go"
)

// clientAliveIntervalSeconds is how often sshd asks the client to confirm it is still there. It
// drives the keepalive from the server end of the tunnel; sshconfig.ServerAliveIntervalSeconds
// documents why an SSH keepalive is what keeps the leg past the driver proxy from being reaped.
// Configuring it here covers clients the CLI does not configure — a hand-written ProxyCommand host
// block, or an IDE that supplies its own ssh options — where nothing sets ServerAliveInterval.
// The two intervals are deliberately independent: neither package imports the other, and each end
// keeps its own leg warm, so they need not track a single shared value.
//
// It also brings in ClientAliveCountMax (OpenSSH default 3), so sshd reclaims a session whose
// client has gone away after ~90s instead of holding it open until the server's shutdown delay.
const clientAliveIntervalSeconds = 30

// sshdPath is the sshd binary the tunnel server runs.
const sshdPath = "/usr/sbin/sshd"

// kexFallback is the classical key exchange left for clients that offer none of the
// post-quantum hybrids. It uses the NIST curve P-384 rather than X25519.
const kexFallback = "ecdh-sha2-nistp384"

// approvedKexAlgorithms is every key exchange the tunnel's sshd may offer: the post-quantum
// hybrids (sntrup761x25519 since OpenSSH 8.5, mlkem768x25519 since OpenSSH 9.9) and kexFallback.
// restrictKeyExchange writes the ones the installed sshd supports, so an algorithm outside this
// list is never offered, whatever the image's OpenSSH enables.
var approvedKexAlgorithms = []string{
	"mlkem768x25519-sha256",
	"sntrup761x25519-sha512",
	"sntrup761x25519-sha512@openssh.com",
	kexFallback,
}

func prepareSSHDConfig(ctx context.Context, client *databricks.WorkspaceClient, opts ServerOptions) (string, error) {
	// The client derives the same names to read the host key it pins.
	secretNames := keys.SessionSecretNames(opts.SessionID, opts.Serverless)
	clientPublicKey, err := keys.GetAuthorizedKey(ctx, client, opts.SecretScopeName, opts.AuthorizedKeySecretName, secretNames.ClientPrivateKey)
	if err != nil {
		return "", fmt.Errorf("failed to get client public key: %w", err)
	}

	homeDir, err := env.UserHomeDir(ctx)
	if err != nil {
		return "", fmt.Errorf("failed to get home directory: %w", err)
	}
	sshDir := path.Join(homeDir, opts.ConfigDir)

	err = os.RemoveAll(sshDir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("failed to remove existing SSH directory: %w", err)
	}

	err = os.MkdirAll(sshDir, 0o700)
	if err != nil {
		return "", fmt.Errorf("failed to create SSH directory: %w", err)
	}

	privateKeyBytes, publicKeyBytes, err := keys.CheckAndGenerateSSHKeyPairFromSecrets(ctx, client, opts.SecretScopeName, secretNames.ServerPrivateKey, secretNames.ServerPublicKey)
	if err != nil {
		return "", fmt.Errorf("failed to get SSH key pair from secrets: %w", err)
	}

	keyPath := filepath.Join(sshDir, "keys", "server-private-key")
	if err := keys.SaveSSHKeyPair(keyPath, privateKeyBytes, publicKeyBytes); err != nil {
		return "", fmt.Errorf("failed to save SSH key pair: %w", err)
	}

	sshdConfig := filepath.Join(sshDir, "sshd_config")
	authKeysPath := filepath.Join(sshDir, "authorized_keys")
	if err := os.WriteFile(authKeysPath, clientPublicKey, 0o600); err != nil {
		return "", err
	}

	setEnv := sshdSetEnv(os.Environ(), homeDir, opts)
	if err := os.WriteFile(sshdConfig, []byte(sshdConfigContent(keyPath, authKeysPath, setEnv)), 0o600); err != nil {
		return "", err
	}

	if err := os.MkdirAll("/run/sshd", 0o755); err != nil {
		// On shared clusters this will fail, but there it's not needed, as we execute it as a non-root user
		// TODO: fail if this happens on dedicated clusters
		log.Warn(ctx, "Failed to create /run/sshd directory, SSHD may not work properly")
	}

	return sshdConfig, nil
}

// sshdConfigContent assembles the configuration the tunnel's sshd runs with.
func sshdConfigContent(hostKeyPath, authorizedKeysPath, setEnv string) string {
	return "PubkeyAuthentication yes\n" +
		"PasswordAuthentication no\n" +
		"ChallengeResponseAuthentication no\n" +
		"ClientAliveInterval " + strconv.Itoa(clientAliveIntervalSeconds) + "\n" +
		"Subsystem sftp internal-sftp\n" +
		"HostKey " + hostKeyPath + "\n" +
		"AuthorizedKeysFile " + authorizedKeysPath + "\n" +
		setEnv + "\n"
}

// sshdSetEnv returns the SetEnv directive that seeds every session's environment.
func sshdSetEnv(environ []string, homeDir string, opts ServerOptions) string {
	// Set all available env vars, wrapping values in quotes, escaping quotes, and stripping newlines
	var setEnvBuf strings.Builder
	setEnvBuf.WriteString("SetEnv")
	for _, env := range environ {
		parts := strings.SplitN(env, "=", 2)
		if len(parts) == 2 {
			value := parts[1]
			// sshd applies SetEnv before any shell starts, so this puts the agent
			// launchers (see installAgentLaunchers) on PATH for every session:
			// interactive or not, IDE or terminal, bash or sh, with no startup file
			// involved. Appended (not prepended) so the launchers never shadow a real
			// binary of the same name earlier on PATH.
			if parts[0] == "PATH" {
				value += ":" + path.Join(homeDir, agentlauncher.BinDir)
			}
			fmt.Fprintf(&setEnvBuf, ` %s="%s"`, parts[0], escapeEnvValue(value))
		}
	}
	setEnvBuf.WriteString(" DATABRICKS_CLI_UPSTREAM=databricks_ssh_tunnel")
	setEnvBuf.WriteString(" DATABRICKS_CLI_UPSTREAM_VERSION=" + opts.Version)
	setEnvBuf.WriteString(" DATABRICKS_SDK_UPSTREAM=databricks_ssh_tunnel")
	setEnvBuf.WriteString(" DATABRICKS_SDK_UPSTREAM_VERSION=" + opts.Version)
	setEnvBuf.WriteString(" GIT_CONFIG_GLOBAL=/Workspace/.proc/self/git/config")
	setEnvBuf.WriteString(" ENABLE_DATABRICKS_CLI=true")
	setEnvBuf.WriteString(" PYTHONPYCACHEPREFIX=/tmp/pycache")
	if opts.Serverless {
		setEnvBuf.WriteString(" DATABRICKS_JUPYTER_SERVERLESS=true")
	}
	return setEnvBuf.String()
}

// restrictKeyExchange adds a KexAlgorithms directive to the sshd configuration at configPath,
// which must not set one yet. It names the approved algorithms the installed sshd supports and
// fails if kexFallback is not among them. The list comes from the installed sshd rather than
// being fixed, because sshd refuses a config that names an algorithm its binary doesn't support
// and the OpenSSH version differs between images.
func restrictKeyExchange(ctx context.Context, configPath string) error {
	content, err := os.ReadFile(configPath)
	if err != nil {
		return err
	}
	supported, err := sshdKexAlgorithms(ctx, sshdPath, configPath)
	if err != nil {
		return err
	}
	kex, err := allowedKexAlgorithms(supported)
	if err != nil {
		return err
	}
	// sshd keeps the first KexAlgorithms it reads, so the directive goes first.
	content = append([]byte("KexAlgorithms "+strings.Join(kex, ",")+"\n"), content...)
	return os.WriteFile(configPath, content, 0o600)
}

// sshdKexAlgorithms returns the key exchange algorithms the sshd binary at sshd offers with the
// configuration at configPath, as reported by sshd -T. Without a KexAlgorithms directive these are the binary's
// defaults, which include every post-quantum hybrid the binary has. Errors leave out sshd -T's
// standard output: it prints every SetEnv value, and those carry the server's environment.
// sshd -T prints keywords in lowercase before OpenSSH 10.4 and capitalized from 10.4, so the
// keyword is matched without regard to case. See
// https://github.com/openssh/openssh-portable/commit/f2b815e42d9fd654cb457cd7e7d1cb751f1a5a33.
func sshdKexAlgorithms(ctx context.Context, sshd, configPath string) ([]string, error) {
	output, err := exec.CommandContext(ctx, sshd, "-T", "-f", configPath).Output()
	if err != nil {
		if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
			return nil, fmt.Errorf("failed to read the key exchange algorithms of %s: %w: %s", sshd, err, exitErr.Stderr)
		}
		return nil, fmt.Errorf("failed to read the key exchange algorithms of %s: %w", sshd, err)
	}
	for line := range strings.SplitSeq(string(output), "\n") {
		keyword, value, ok := strings.Cut(line, " ")
		if ok && strings.EqualFold(keyword, "kexalgorithms") {
			return strings.Split(strings.TrimSpace(value), ","), nil
		}
	}
	return nil, fmt.Errorf("%s -T did not report its key exchange algorithms", sshd)
}

// allowedKexAlgorithms returns the algorithms of supported that are in approvedKexAlgorithms, in
// supported's order. It fails if kexFallback is not supported, so clients without the
// post-quantum hybrids can never end up with a weaker algorithm.
func allowedKexAlgorithms(supported []string) ([]string, error) {
	var kex []string
	for _, algorithm := range supported {
		if slices.Contains(approvedKexAlgorithms, algorithm) {
			kex = append(kex, algorithm)
		}
	}
	if !slices.Contains(kex, kexFallback) {
		return nil, fmt.Errorf("%s does not support the %s key exchange, supported: %s", sshdPath, kexFallback, strings.Join(supported, ","))
	}
	return kex, nil
}

func createSSHDProcess(ctx context.Context, configPath string) *exec.Cmd {
	return exec.CommandContext(ctx, sshdPath, "-f", configPath, "-i")
}

// escapeEnvValue escapes a value for use in sshd SetEnv directive.
// It strips newlines and escapes backslashes and quotes.
func escapeEnvValue(val string) string {
	val = strings.ReplaceAll(val, "\r", "")
	val = strings.ReplaceAll(val, "\n", "")
	val = strings.ReplaceAll(val, "\\", "\\\\")
	val = strings.ReplaceAll(val, "\"", "\\\"")
	return val
}
