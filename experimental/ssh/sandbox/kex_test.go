package sandbox_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"runtime"
	"testing"

	"github.com/databricks/cli/experimental/ssh/sandbox"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/shellquote"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNativeSandboxSSHKeyExchange(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("sandbox sshd runs on Linux")
	}
	for _, binary := range []string{"ssh", "ssh-keygen", "python3"} {
		if _, err := exec.LookPath(binary); err != nil {
			t.Skipf("key exchange test requires %s", binary)
		}
	}
	if _, err := os.Stat("/usr/sbin/sshd"); err != nil {
		t.Skip("key exchange test requires openssh-server")
	}
	actualHome, err := env.UserHomeDir(t.Context())
	require.NoError(t, err)
	home, err := os.MkdirTemp(actualHome, ".sandbox-ssh-test-") //nolint:usetesting // sshd StrictModes rejects authorized_keys under the shared temporary directory.
	require.NoError(t, err)
	t.Cleanup(func() { os.RemoveAll(home) })
	identity, err := sandbox.LocalIdentity(env.WithUserHomeDir(t.Context(), home), "https://workspace.test", "caller", "sandboxes/kex")
	require.NoError(t, err)
	script, err := os.ReadFile("setup.py")
	require.NoError(t, err)
	request, err := json.Marshal(map[string]string{"public_key": string(identity.PublicKey)})
	require.NoError(t, err)
	setup := exec.CommandContext(t.Context(), "python3", "-c", string(script), string(request))
	setup.Env = append(os.Environ(), "HOME="+home)
	output, err := setup.CombinedOutput()
	require.NoError(t, err, string(output))
	var remote struct {
		Config, SSHD, User string
		HostKey            string `json:"host_key"`
	}
	require.NoError(t, json.Unmarshal(output, &remote))
	require.NoError(t, identity.PinHostKey([]byte(remote.HostKey)))
	t.Setenv("TZ", "UTC")
	options := []string{
		"-F", "/dev/null", "-vv", "-i", identity.KeyPath,
		"-o", "IdentitiesOnly=yes", "-o", "StrictHostKeyChecking=yes",
		"-o", "UserKnownHostsFile=" + identity.KnownHostsPath,
		"-o", "HostKeyAlias=" + identity.HostKeyAlias,
		"-o", "ProxyCommand=" + shellquote.BashArg(remote.SSHD) + " -i -e -f " + shellquote.BashArg(remote.Config),
	}
	for _, test := range []struct {
		name      string
		algorithm string
		allowed   bool
	}{
		{name: "default", allowed: true},
		{name: "P-384", algorithm: "ecdh-sha2-nistp384", allowed: true},
		{name: "Curve25519", algorithm: "curve25519-sha256"},
		{name: "P-256", algorithm: "ecdh-sha2-nistp256"},
		{name: "P-521", algorithm: "ecdh-sha2-nistp521"},
		{name: "DH", algorithm: "diffie-hellman-group14-sha256"},
	} {
		t.Run(test.name, func(t *testing.T) {
			args := append([]string{}, options...)
			if test.algorithm != "" {
				args = append(args, "-o", "KexAlgorithms="+test.algorithm)
			}
			command := exec.CommandContext(t.Context(), "ssh", append(args, remote.User+"@"+identity.HostKeyAlias, "true")...)
			output, err := command.CombinedOutput()
			if test.allowed {
				require.NoError(t, err, string(output))
				assert.Regexp(t, `kex: algorithm: (mlkem\S*|sntrup\S*|ecdh-sha2-nistp384)\r?\n`, string(output))
				if test.algorithm != "" {
					assert.Contains(t, string(output), "kex: algorithm: "+test.algorithm)
				}
			} else {
				require.Error(t, err, string(output))
				assert.Contains(t, string(output), "no matching key exchange method found")
			}
		})
	}
}
