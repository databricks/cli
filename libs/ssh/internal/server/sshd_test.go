package server

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/ssh/keys"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/service/workspace"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/ssh"
)

func TestEscapeEnvValue(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{
			name:     "simple value",
			input:    "hello",
			expected: "hello",
		},
		{
			name:     "value with quotes",
			input:    `say "hello"`,
			expected: `say \"hello\"`,
		},
		{
			name:     "value with newline",
			input:    "line1\nline2",
			expected: "line1line2",
		},
		{
			name:     "value with carriage return",
			input:    "line1\rline2",
			expected: "line1line2",
		},
		{
			name:     "value with CRLF",
			input:    "line1\r\nline2",
			expected: "line1line2",
		},
		{
			name:     "value with quotes and newlines",
			input:    "say \"hello\"\nworld",
			expected: `say \"hello\"world`,
		},
		{
			name:     "empty value",
			input:    "",
			expected: "",
		},
		{
			name:     "only newlines",
			input:    "\n\r\n",
			expected: "",
		},
		{
			name:     "backslashes",
			input:    `foo\bar\`,
			expected: `foo\\bar\\`,
		},
		{
			name:     "backslash before quote",
			input:    `foo\"bar`,
			expected: `foo\\\"bar`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := escapeEnvValue(tt.input)
			assert.Equal(t, tt.expected, result)
		})
	}
}

func TestSSHDConfigSetsClientAliveInterval(t *testing.T) {
	config := sshdConfigContent("/keys/server-private-key", "/keys/authorized_keys", `SetEnv FOO="bar"`)

	// This is the half of the keepalive that reaches clients the CLI never configures, so sshd has
	// to drive it: without ClientAliveInterval sshd sends nothing on an idle session.
	assert.Contains(t, config, "\nClientAliveInterval "+strconv.Itoa(clientAliveIntervalSeconds)+"\n")

	// The interval has to fire well inside the ~8 minute reap window, and ClientAliveCountMax
	// (OpenSSH default 3) intervals have to outlast the longest legitimate pause on a healthy
	// tunnel — the up to 30s a handover can hold the sending loop. The 30 below is
	// proxy.proxyHandoverInitTimeout's current value; it is unexported, so it can't be referenced.
	assert.Less(t, clientAliveIntervalSeconds, 8*60)
	assert.Greater(t, 3*clientAliveIntervalSeconds, 30)
}

func TestAllowedKexAlgorithms(t *testing.T) {
	tests := []struct {
		name      string
		supported []string
		expected  []string
	}{
		{
			name: "OpenSSH 9.6 defaults",
			supported: []string{
				"sntrup761x25519-sha512@openssh.com", "curve25519-sha256", "curve25519-sha256@libssh.org",
				"ecdh-sha2-nistp256", "ecdh-sha2-nistp384", "ecdh-sha2-nistp521",
				"diffie-hellman-group-exchange-sha256", "diffie-hellman-group16-sha512",
				"diffie-hellman-group18-sha512", "diffie-hellman-group14-sha256",
			},
			expected: []string{"sntrup761x25519-sha512@openssh.com", "ecdh-sha2-nistp384"},
		},
		{
			name: "OpenSSH 9.9 defaults",
			supported: []string{
				"mlkem768x25519-sha256", "sntrup761x25519-sha512", "sntrup761x25519-sha512@openssh.com",
				"curve25519-sha256", "curve25519-sha256@libssh.org", "ecdh-sha2-nistp256",
				"ecdh-sha2-nistp384", "ecdh-sha2-nistp521", "diffie-hellman-group-exchange-sha256",
			},
			expected: []string{"mlkem768x25519-sha256", "sntrup761x25519-sha512", "sntrup761x25519-sha512@openssh.com", "ecdh-sha2-nistp384"},
		},
		{
			// An algorithm the allowlist doesn't name is left out, even when it shares a prefix
			// with an approved one.
			name:      "unknown algorithms",
			supported: []string{"mlkem768nistp256-sha256", "sntrup761x25519-sha256", "ecdh-sha2-nistp384", "vendor-kex@example.test"},
			expected:  []string{"ecdh-sha2-nistp384"},
		},
		{
			name:      "keeps sshd's order",
			supported: []string{"ecdh-sha2-nistp384", "sntrup761x25519-sha512@openssh.com"},
			expected:  []string{"ecdh-sha2-nistp384", "sntrup761x25519-sha512@openssh.com"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			kex, err := allowedKexAlgorithms(tt.supported)
			require.NoError(t, err)
			assert.Equal(t, tt.expected, kex)
		})
	}
}

func TestAllowedKexAlgorithmsRequiresFallback(t *testing.T) {
	_, err := allowedKexAlgorithms([]string{"sntrup761x25519-sha512@openssh.com", "curve25519-sha256", "ecdh-sha2-nistp256"})
	require.ErrorContains(t, err, "/usr/sbin/sshd does not support the ecdh-sha2-nistp384 key exchange, supported: sntrup761x25519-sha512@openssh.com,curve25519-sha256,ecdh-sha2-nistp256")
}

func TestRestrictKeyExchangeWithInstalledSSHD(t *testing.T) {
	// The tunnel server only runs on Linux compute, where it starts /usr/sbin/sshd.
	if runtime.GOOS != "linux" {
		t.Skip("the SSH tunnel server only runs on Linux")
	}
	if _, err := os.Stat(sshdPath); err != nil {
		t.Skip("requires openssh-server")
	}

	dir := t.TempDir()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	block, err := ssh.MarshalPrivateKey(private, "")
	require.NoError(t, err)
	hostKeyPath := filepath.Join(dir, "host-key")
	require.NoError(t, os.WriteFile(hostKeyPath, pem.EncodeToMemory(block), 0o600))

	configPath := filepath.Join(dir, "sshd_config")
	config := sshdConfigContent(hostKeyPath, filepath.Join(dir, "authorized_keys"), `SetEnv FOO="bar"`)
	require.NoError(t, os.WriteFile(configPath, []byte(config), 0o600))

	supported, err := sshdKexAlgorithms(t.Context(), sshdPath, configPath)
	require.NoError(t, err)
	expected, err := allowedKexAlgorithms(supported)
	require.NoError(t, err)

	require.NoError(t, restrictKeyExchange(t.Context(), configPath))

	content, err := os.ReadFile(configPath)
	require.NoError(t, err)
	assert.Equal(t, "KexAlgorithms "+strings.Join(expected, ",")+"\n"+config, string(content))

	// sshd -T prints the effective configuration, so this checks what the installed sshd
	// actually offers, not just the directive's text.
	kex, err := sshdKexAlgorithms(t.Context(), sshdPath, configPath)
	require.NoError(t, err)
	assert.Equal(t, expected, kex)
}

func TestSSHDKexAlgorithmsReadsEitherKeywordCase(t *testing.T) {
	// The tunnel server only runs on Linux compute; the fake sshd is a shell script.
	if runtime.GOOS != "linux" {
		t.Skip("the SSH tunnel server only runs on Linux")
	}

	// Lines as sshd -T prints them: OpenSSH 10.3p1 in lowercase, 10.6p2 capitalized (since 10.4).
	kex := "mlkem768x25519-sha256,sntrup761x25519-sha512,ecdh-sha2-nistp384"
	tests := []struct {
		name   string
		output string
	}{
		{name: "10.3p1", output: "port 22\nkexalgorithms " + kex + "\n"},
		{name: "10.6p2", output: "Port 22\nKexAlgorithms " + kex + "\n"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			fakeSSHD := filepath.Join(dir, "sshd")
			script := "#!/bin/sh\nprintf '" + tc.output + "'\n"
			require.NoError(t, os.WriteFile(fakeSSHD, []byte(script), 0o700))

			supported, err := sshdKexAlgorithms(t.Context(), fakeSSHD, filepath.Join(dir, "sshd_config"))
			require.NoError(t, err)
			assert.Equal(t, strings.Split(kex, ","), supported)
		})
	}
}

func TestSSHDKexAlgorithmsErrorLeavesOutSetEnv(t *testing.T) {
	// The tunnel server only runs on Linux compute; the fake sshd is a shell script.
	if runtime.GOOS != "linux" {
		t.Skip("the SSH tunnel server only runs on Linux")
	}

	// The fake sshd prints its effective configuration, SetEnv values included, to standard
	// output before it fails, as sshd -T can.
	dir := t.TempDir()
	fakeSSHD := filepath.Join(dir, "sshd")
	script := "#!/bin/sh\necho 'setenv SECRET_TOKEN=abc123'\necho 'kexalgorithms ecdh-sha2-nistp384'\necho 'fatal: test failure' >&2\nexit 1\n"
	require.NoError(t, os.WriteFile(fakeSSHD, []byte(script), 0o700))

	_, err := sshdKexAlgorithms(t.Context(), fakeSSHD, filepath.Join(dir, "sshd_config"))
	require.ErrorContains(t, err, "fatal: test failure")
	assert.NotContains(t, err.Error(), "abc123")
}

func TestSSHDSetEnvAppendsAgentLaunchersToPath(t *testing.T) {
	environ := []string{"PATH=/usr/bin:/bin", "FOO=bar"}

	for _, opts := range []ServerOptions{{Serverless: true}, {}} {
		setEnv := sshdSetEnv(environ, "/home/spark", opts)
		assert.Contains(t, setEnv, ` PATH="/usr/bin:/bin:/home/spark/.agent-shim/bin"`, "serverless=%v", opts.Serverless)
		assert.Contains(t, setEnv, ` FOO="bar"`, "serverless=%v", opts.Serverless)
	}
}

// testKeysScope is the keys scope of the fake workspace's user.
const testKeysScope = "tester@databricks.test-ssh-tunnel-keys"

// prepareSSHDConfigWithClientKey runs prepareSSHDConfig for the serverless session "session"
// with home as the home directory, against a fake workspace whose keys scope holds
// clientPublicKey, returning the workspace client, the SSH config directory it targets and the
// error.
func prepareSSHDConfigWithClientKey(t *testing.T, home, clientPublicKey string) (*databricks.WorkspaceClient, string, error) {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)
	client, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "testtoken"})
	require.NoError(t, err)

	ctx := t.Context()
	require.NoError(t, client.Secrets.CreateScope(ctx, workspace.CreateScope{Scope: testKeysScope}))
	require.NoError(t, client.Secrets.PutSecret(ctx, workspace.PutSecret{Scope: testKeysScope, Key: "client-public-key-conn-session", StringValue: clientPublicKey}))

	t.Setenv(env.HomeEnvVar(), home)
	opts := ServerOptions{
		SessionID:               "session",
		Serverless:              true,
		ConfigDir:               ".ssh-tunnel-user-keys",
		SecretScopeName:         testKeysScope,
		AuthorizedKeySecretName: "client-public-key-conn-session",
	}
	_, err = prepareSSHDConfig(ctx, client, opts)
	return client, filepath.Join(home, opts.ConfigDir), err
}

func TestPrepareSSHDConfigWritesCanonicalAuthorizedKey(t *testing.T) {
	// prepareSSHDConfig also creates /run/sshd, which on Windows would land in the drive root.
	// The tunnel server only runs on Linux compute.
	if runtime.GOOS == "windows" {
		t.Skip("the SSH tunnel server only runs on Linux")
	}
	public, _, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	sshKey, err := ssh.NewPublicKey(public)
	require.NoError(t, err)
	canonical := string(ssh.MarshalAuthorizedKey(sshKey))

	_, sshDir, err := prepareSSHDConfigWithClientKey(t, t.TempDir(), strings.TrimSuffix(canonical, "\n")+" user@laptop.test\n")
	require.NoError(t, err)

	content, err := os.ReadFile(filepath.Join(sshDir, "authorized_keys"))
	require.NoError(t, err)
	assert.Equal(t, canonical, string(content))
}

// The scope holds the keys of all of the user's sessions, so the server keeps its host key
// under names of its own session, which the client derives the same way to pin the key.
func TestPrepareSSHDConfigStoresHostKeyUnderSessionSecretNames(t *testing.T) {
	// See TestPrepareSSHDConfigWritesCanonicalAuthorizedKey.
	if runtime.GOOS == "windows" {
		t.Skip("the SSH tunnel server only runs on Linux")
	}
	public, _, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	sshKey, err := ssh.NewPublicKey(public)
	require.NoError(t, err)

	client, sshDir, err := prepareSSHDConfigWithClientKey(t, t.TempDir(), string(ssh.MarshalAuthorizedKey(sshKey)))
	require.NoError(t, err)

	secrets, err := client.Secrets.ListSecretsAll(t.Context(), workspace.ListSecretsRequest{Scope: testKeysScope})
	require.NoError(t, err)
	var names []string
	for _, secret := range secrets {
		names = append(names, secret.Key)
	}
	assert.ElementsMatch(t, []string{"client-public-key-conn-session", "server-private-key-conn-session", "server-public-key-conn-session"}, names)

	// sshd serves the key the server published.
	published, err := keys.GetSecret(t.Context(), client, testKeysScope, "server-public-key-conn-session")
	require.NoError(t, err)
	onDisk, err := os.ReadFile(filepath.Join(sshDir, "keys", "server-private-key.pub"))
	require.NoError(t, err)
	assert.Equal(t, string(published), string(onDisk))
}

// A server of a CLI version before the per-user keys scope can run on the same cluster, with
// its sshd files in a directory of its own that it rewrites with the keys of another scope.
// Starting a server must leave that directory as it is.
func TestPrepareSSHDConfigLeavesOtherConfigDirAlone(t *testing.T) {
	// See TestPrepareSSHDConfigWritesCanonicalAuthorizedKey.
	if runtime.GOOS == "windows" {
		t.Skip("the SSH tunnel server only runs on Linux")
	}
	public, _, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	sshKey, err := ssh.NewPublicKey(public)
	require.NoError(t, err)

	home := t.TempDir()
	otherAuthorizedKeys := filepath.Join(home, ".ssh-tunnel", "authorized_keys")
	require.NoError(t, os.MkdirAll(filepath.Dir(otherAuthorizedKeys), 0o700))
	require.NoError(t, os.WriteFile(otherAuthorizedKeys, []byte("other-key\n"), 0o600))

	_, sshDir, err := prepareSSHDConfigWithClientKey(t, home, string(ssh.MarshalAuthorizedKey(sshKey)))
	require.NoError(t, err)
	require.FileExists(t, filepath.Join(sshDir, "authorized_keys"))

	content, err := os.ReadFile(otherAuthorizedKeys)
	require.NoError(t, err)
	assert.Equal(t, "other-key\n", string(content))
}

func TestPrepareSSHDConfigRejectsUnexpectedKeyFormat(t *testing.T) {
	public, _, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	sshKey, err := ssh.NewPublicKey(public)
	require.NoError(t, err)

	// TestCanonicalAuthorizedKey covers each rejection reason; this checks the wiring.
	_, sshDir, err := prepareSSHDConfigWithClientKey(t, t.TempDir(), `command="echo marker" `+string(ssh.MarshalAuthorizedKey(sshKey)))
	require.ErrorContains(t, err, `secret "client-public-key-conn-session" of secret scope "`+testKeysScope+`" is not in the expected format because it sets authorized_keys options`)
	// The advice deletes only this session's client keys: the scope holds those of all sessions.
	require.ErrorContains(t, err, "'databricks secrets delete-secret "+testKeysScope+" client-public-key-conn-session' and "+
		"'databricks secrets delete-secret "+testKeysScope+" client-private-key-conn-session'")
	assert.NotContains(t, err.Error(), "delete-scope")
	// The secret's contents are not echoed in the error.
	assert.NotContains(t, err.Error(), "marker")
	// The key is validated before anything is written, so no authorized_keys (or sshd config)
	// is left on disk.
	assert.NoDirExists(t, sshDir)
}
