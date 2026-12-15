package sandbox_test

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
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
	assert.Contains(t, first.HostKeyAlias, "sandbox-ecdsa-p384-")
	assert.Equal(t, "id_ecdsa", filepath.Base(first.KeyPath))
	private, err := os.ReadFile(first.KeyPath)
	require.NoError(t, err)
	parsed, err := ssh.ParseRawPrivateKey(private)
	require.NoError(t, err)
	ecdsaKey, ok := parsed.(*ecdsa.PrivateKey)
	require.True(t, ok, "client private key must be ECDSA")
	assert.Equal(t, elliptic.P384(), ecdsaKey.Curve)
	assert.Equal(t, 384, ecdsaKey.Curve.Params().BitSize)
	public, _, _, _, err := ssh.ParseAuthorizedKey(first.PublicKey)
	require.NoError(t, err)
	assert.Equal(t, ssh.KeyAlgoECDSA384, public.Type())
	signer, err := ssh.NewSignerFromKey(ecdsaKey)
	require.NoError(t, err)
	assert.Equal(t, signer.PublicKey().Marshal(), public.Marshal())
	reused, err := sandbox.LocalIdentity(ctx, "https://workspace.test/123", "caller", "sandboxes/test")
	require.NoError(t, err)
	assert.Equal(t, first, reused)
	reusedPrivate, err := os.ReadFile(reused.KeyPath)
	require.NoError(t, err)
	assert.Equal(t, private, reusedPrivate)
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

func TestLocalIdentityMigratesLegacyKeysWithoutReplacingKeysOrPins(test *testing.T) {
	ctx := env.WithUserHomeDir(test.Context(), test.TempDir())
	_, legacyPrivate, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(test, err)
	encoded, err := ssh.MarshalPrivateKey(legacyPrivate, "")
	require.NoError(test, err)
	legacySigner, err := ssh.NewSignerFromKey(legacyPrivate)
	require.NoError(test, err)
	rsaPrivate, err := rsa.GenerateKey(rand.Reader, 4096)
	require.NoError(test, err)
	rsaPublicKey, err := ssh.NewPublicKey(&rsaPrivate.PublicKey)
	require.NoError(test, err)
	rsaPublic := ssh.MarshalAuthorizedKey(rsaPublicKey)
	preserved := map[string][]byte{}
	for _, previous := range []struct {
		prefix   string
		filename string
		private  []byte
		public   []byte
	}{
		{
			prefix:   "sandbox-",
			filename: "id_ed25519",
			private:  pem.EncodeToMemory(encoded),
			public:   ssh.MarshalAuthorizedKey(legacySigner.PublicKey()),
		},
		{
			prefix:   "sandbox-rsa-",
			filename: "id_rsa",
			private: pem.EncodeToMemory(&pem.Block{
				Type:  "RSA PRIVATE KEY",
				Bytes: x509.MarshalPKCS1PrivateKey(rsaPrivate),
			}),
			public: rsaPublic,
		},
	} {
		scope := fmt.Sprintf("%s%x", previous.prefix, sha256.Sum256([]byte("https://workspace.test/123\x00caller\x00sandboxes/test")))
		directory, err := keys.GetLocalSSHKeyPath(ctx, scope, "")
		require.NoError(test, err)
		keyPath := filepath.Join(directory, previous.filename)
		require.NoError(test, keys.SaveSSHKeyPair(keyPath, previous.private, previous.public))
		pinPath, err := sshconfig.GetKnownHostsPath(ctx, scope, "")
		require.NoError(test, err)
		require.NoError(test, sshconfig.PinHostKey(pinPath, scope, previous.public))
		pin, err := os.ReadFile(pinPath)
		require.NoError(test, err)
		preserved[keyPath] = previous.private
		preserved[keyPath+".pub"] = previous.public
		preserved[pinPath] = pin
	}
	identity, err := sandbox.LocalIdentity(ctx, "https://workspace.test/123", "caller", "sandboxes/test")
	require.NoError(test, err)
	reused, err := sandbox.LocalIdentity(ctx, "https://workspace.test/123", "caller", "sandboxes/test")
	require.NoError(test, err)
	assert.Equal(test, identity, reused)
	assert.Contains(test, string(identity.PublicKey), "ecdsa-sha2-nistp384 ")
	require.NoError(test, identity.PinHostKey(identity.PublicKey))
	for filename, expected := range preserved {
		assert.NotEqual(test, filepath.Dir(filename), filepath.Dir(identity.KeyPath))
		assert.NotEqual(test, filename, identity.KnownHostsPath)
		contents, err := os.ReadFile(filename)
		require.NoError(test, err)
		assert.Equal(test, expected, contents, filename)
	}
	require.ErrorContains(test, identity.PinHostKey(ssh.MarshalAuthorizedKey(legacySigner.PublicKey())), "requires an ECDSA P-384 host key")
	require.ErrorContains(test, identity.PinHostKey(rsaPublic), "requires an ECDSA P-384 host key")
	require.ErrorContains(test, identity.PinHostKey([]byte("invalid key")), "parse sandbox SSH host key")
}

func TestLocalIdentityAndHostPinRejectOtherCurves(test *testing.T) {
	for _, curve := range []elliptic.Curve{elliptic.P256(), elliptic.P521()} {
		test.Run(curve.Params().Name, func(test *testing.T) {
			ctx := env.WithUserHomeDir(test.Context(), test.TempDir())
			identity, err := sandbox.LocalIdentity(ctx, "https://workspace.test", "caller", "sandboxes/test")
			require.NoError(test, err)
			private, err := ecdsa.GenerateKey(curve, rand.Reader)
			require.NoError(test, err)
			encoded, err := ssh.MarshalPrivateKey(private, "")
			require.NoError(test, err)
			signer, err := ssh.NewSignerFromKey(private)
			require.NoError(test, err)
			require.ErrorContains(test, identity.PinHostKey(ssh.MarshalAuthorizedKey(signer.PublicKey())), "requires an ECDSA P-384 host key")
			require.NoFileExists(test, identity.KnownHostsPath)
			require.NoError(test, os.WriteFile(identity.KeyPath, pem.EncodeToMemory(encoded), 0o600))
			_, err = sandbox.LocalIdentity(ctx, "https://workspace.test", "caller", "sandboxes/test")
			require.ErrorContains(test, err, "requires an ECDSA P-384 local key")
		})
	}
}
