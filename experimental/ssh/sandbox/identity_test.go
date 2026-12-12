package sandbox_test

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/pem"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"

	"github.com/databricks/cli/experimental/ssh/sandbox"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/ssh/keys"
	"github.com/databricks/cli/libs/ssh/sshconfig"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/ssh"
)

func TestLocalIdentityConcurrentCreationAndIsolation(t *testing.T) {
	ctx := env.WithUserHomeDir(t.Context(), t.TempDir())
	const count = 12
	identities := make([]*sandbox.Identity, count)
	failures := make([]error, count)
	var group sync.WaitGroup
	for i := range count {
		group.Go(func() {
			identities[i], failures[i] = sandbox.LocalIdentity(ctx, "https://workspace.test/123", "caller", "sandboxes/test")
		})
	}
	group.Wait()
	for i := range count {
		require.NoError(t, failures[i])
		require.NotNil(t, identities[i])
		assert.Equal(t, identities[0], identities[i])
	}
	first := identities[0]
	assert.Equal(t, "id_rsa", filepath.Base(first.KeyPath))
	private, err := os.ReadFile(first.KeyPath)
	require.NoError(t, err)
	parsed, err := ssh.ParseRawPrivateKey(private)
	require.NoError(t, err)
	rsaKey, ok := parsed.(*rsa.PrivateKey)
	require.True(t, ok, "client private key must be RSA")
	assert.Equal(t, 4096, rsaKey.N.BitLen())
	public, _, _, _, err := ssh.ParseAuthorizedKey(first.PublicKey)
	require.NoError(t, err)
	signer, err := ssh.NewSignerFromKey(rsaKey)
	require.NoError(t, err)
	assert.Equal(t, signer.PublicKey().Marshal(), public.Marshal())
	reused, err := sandbox.LocalIdentity(ctx, "https://workspace.test/123", "caller", "sandboxes/test")
	require.NoError(t, err)
	assert.Equal(t, first, reused)
	for _, scope := range []struct{ workspace, caller, name string }{
		{"https://other.test/123", "caller", "sandboxes/test"},
		{"https://workspace.test/123", "other", "sandboxes/test"},
		{"https://workspace.test/123", "caller", "sandboxes/other"},
	} {
		other, err := sandbox.LocalIdentity(ctx, scope.workspace, scope.caller, scope.name)
		require.NoError(t, err)
		assert.NotEqual(t, first.KeyPath, other.KeyPath)
		assert.NotEqual(t, first.PublicKey, other.PublicKey)
	}
	if runtime.GOOS != "windows" {
		stat, err := os.Stat(first.KeyPath)
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o600), stat.Mode().Perm())
		stat, err = os.Stat(filepath.Dir(first.KeyPath))
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o700), stat.Mode().Perm())
	}
	require.NoError(t, first.PinHostKey(first.PublicKey))
	content, err := os.ReadFile(first.KnownHostsPath)
	require.NoError(t, err)
	assert.Equal(t, first.HostKeyAlias+" "+string(first.PublicKey), string(content))
	require.NoError(t, os.WriteFile(first.KeyPath, []byte("invalid key"), 0o600))
	_, err = sandbox.LocalIdentity(ctx, "https://workspace.test/123", "caller", "sandboxes/test")
	require.ErrorContains(t, err, "parse local SSH key")
}

func TestLocalIdentityMigratesEd25519WithoutReplacingKeysOrPins(t *testing.T) {
	ctx := env.WithUserHomeDir(t.Context(), t.TempDir())
	legacyScope := fmt.Sprintf("sandbox-%x", sha256.Sum256([]byte("https://workspace.test/123\x00caller\x00sandboxes/test")))
	directory, err := keys.GetLocalSSHKeyPath(ctx, legacyScope, "")
	require.NoError(t, err)
	public, private, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	encoded, err := ssh.MarshalPrivateKey(private, "")
	require.NoError(t, err)
	legacyPrivate := pem.EncodeToMemory(encoded)
	legacyPublic, err := ssh.NewPublicKey(public)
	require.NoError(t, err)
	legacyKeyPath := filepath.Join(directory, "id_ed25519")
	require.NoError(t, keys.SaveSSHKeyPair(legacyKeyPath, legacyPrivate, ssh.MarshalAuthorizedKey(legacyPublic)))
	legacyPinPath, err := sshconfig.GetKnownHostsPath(ctx, legacyScope, "")
	require.NoError(t, err)
	require.NoError(t, sshconfig.PinHostKey(legacyPinPath, legacyScope, ssh.MarshalAuthorizedKey(legacyPublic)))
	legacyPin, err := os.ReadFile(legacyPinPath)
	require.NoError(t, err)

	identity, err := sandbox.LocalIdentity(ctx, "https://workspace.test/123", "caller", "sandboxes/test")
	require.NoError(t, err)
	assert.NotEqual(t, directory, filepath.Dir(identity.KeyPath))
	assert.NotEqual(t, legacyPinPath, identity.KnownHostsPath)
	assert.NotEqual(t, legacyScope, identity.HostKeyAlias)
	assert.Contains(t, string(identity.PublicKey), "ssh-rsa ")
	require.NoError(t, identity.PinHostKey(identity.PublicKey))
	contents, err := os.ReadFile(legacyKeyPath)
	require.NoError(t, err)
	assert.Equal(t, legacyPrivate, contents)
	contents, err = os.ReadFile(legacyPinPath)
	require.NoError(t, err)
	assert.Equal(t, legacyPin, contents)
}
