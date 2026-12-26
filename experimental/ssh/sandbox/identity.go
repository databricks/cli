package sandbox

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/databricks/cli/libs/ssh/keys"
	"github.com/databricks/cli/libs/ssh/sshconfig"
	"golang.org/x/crypto/ssh"
)

// Identity contains only paths and public material; private keys remain local.
type Identity struct {
	KeyPath            string
	KnownHostsPath     string
	HostKeyAlias       string
	PublicKey          []byte
	legacyHostKeyAlias string
}

// LocalIdentity creates a reusable key scoped to the workspace, caller and sandbox.
func LocalIdentity(ctx context.Context, workspace, caller, name string) (*Identity, error) {
	// Separate P-384 identities and host pins from existing Ed25519 installations.
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(workspace+"\x00"+caller+"\x00"+name)))
	scope := "sandbox-ecdsa-p384-" + digest
	directory, err := keys.GetLocalSSHKeyPath(ctx, scope, "")
	if err != nil {
		return nil, err
	}
	keyPath := filepath.Join(directory, "id_ecdsa")
	if _, err := os.Stat(directory); errors.Is(err, fs.ErrNotExist) {
		if err := createLocalKey(directory); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}
	private, err := os.ReadFile(keyPath)
	if err != nil {
		return nil, fmt.Errorf("read local SSH key: %w", err)
	}
	signer, err := ssh.ParsePrivateKey(private)
	if err != nil {
		return nil, fmt.Errorf("parse local SSH key: %w", err)
	}
	if signer.PublicKey().Type() != ssh.KeyAlgoECDSA384 {
		return nil, errors.New("sandbox SSH requires an ECDSA P-384 local key")
	}
	if err := os.Chmod(keyPath, 0o600); err != nil {
		return nil, err
	}
	knownHosts, err := sshconfig.GetKnownHostsPath(ctx, scope, "")
	if err != nil {
		return nil, err
	}
	return &Identity{KeyPath: keyPath, KnownHostsPath: knownHosts, HostKeyAlias: scope, PublicKey: ssh.MarshalAuthorizedKey(signer.PublicKey()), legacyHostKeyAlias: "sandbox-" + digest}, nil
}

func createLocalKey(directory string) error {
	if err := os.MkdirAll(filepath.Dir(directory), 0o700); err != nil {
		return err
	}
	temporary, err := os.MkdirTemp(filepath.Dir(directory), ".sandbox-key-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temporary)
	private, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		return fmt.Errorf("generate sandbox SSH key: %w", err)
	}
	encoded, err := ssh.MarshalPrivateKey(private, "")
	if err != nil {
		return fmt.Errorf("encode sandbox SSH key: %w", err)
	}
	public, err := ssh.NewPublicKey(&private.PublicKey)
	if err != nil {
		return fmt.Errorf("encode sandbox SSH public key: %w", err)
	}
	if err := keys.SaveSSHKeyPair(filepath.Join(temporary, "id_ecdsa"), pem.EncodeToMemory(encoded), ssh.MarshalAuthorizedKey(public)); err != nil {
		return err
	}
	// Rename a complete directory: concurrent first connections either install
	// their key or read the winner, without ever replacing an in-use private key.
	if err := os.Rename(temporary, directory); err != nil {
		if _, readErr := os.Stat(filepath.Join(directory, "id_ecdsa")); readErr != nil {
			return fmt.Errorf("install local SSH key: %w", err)
		}
	}
	return nil
}

func (identity *Identity) PinHostKey(key []byte) error {
	public, _, _, _, err := ssh.ParseAuthorizedKey(key)
	if err != nil {
		return fmt.Errorf("parse sandbox SSH host key: %w", err)
	}
	if public.Type() != ssh.KeyAlgoECDSA384 {
		return errors.New("sandbox SSH requires an ECDSA P-384 host key")
	}
	return sshconfig.PinHostKey(identity.KnownHostsPath, identity.HostKeyAlias, key)
}
