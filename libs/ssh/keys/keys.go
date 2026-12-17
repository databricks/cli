package keys

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/databricks/cli/libs/env"
	"github.com/databricks/databricks-sdk-go"
	"golang.org/x/crypto/ssh"
)

// We use different client keys for each session as a good practice for better isolation and control.
// sessionID is the unique identifier for the session (cluster ID for dedicated clusters, connection name for serverless).
func GetLocalSSHKeyPath(ctx context.Context, sessionID, keysDir string) (string, error) {
	if keysDir == "" {
		homeDir, err := env.UserHomeDir(ctx)
		if err != nil {
			return "", fmt.Errorf("failed to get home directory: %w", err)
		}
		keysDir = filepath.Join(homeDir, ".databricks", "ssh-tunnel-keys")
	}
	return filepath.Join(keysDir, sessionID), nil
}

func generateSSHKeyPair() ([]byte, []byte, error) {
	privateKey, err := rsa.GenerateKey(rand.Reader, 4096)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to generate private key: %w", err)
	}

	privateKeyPEM := pem.EncodeToMemory(&pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(privateKey),
	})

	publicKey, err := ssh.NewPublicKey(&privateKey.PublicKey)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to generate public key: %w", err)
	}

	publicKeyBytes := ssh.MarshalAuthorizedKey(publicKey)

	return privateKeyPEM, publicKeyBytes, nil
}

func SaveSSHKeyPair(keyPath string, privateKeyBytes, publicKeyBytes []byte) error {
	if err := os.MkdirAll(filepath.Dir(keyPath), 0o700); err != nil {
		return fmt.Errorf("failed to create directory for key: %w", err)
	}
	if err := os.WriteFile(keyPath, privateKeyBytes, 0o600); err != nil {
		return fmt.Errorf("failed to write private key to file: %w", err)
	}
	if err := os.WriteFile(keyPath+".pub", publicKeyBytes, 0o644); err != nil {
		return fmt.Errorf("failed to write public key to file: %w", err)
	}
	return nil
}

// ExistingSSHKeyPairFromSecrets reads the key pair a session already stored in its scope, and
// never generates one: the server authorized the pair it started with, so a new pair is refused.
func ExistingSSHKeyPairFromSecrets(ctx context.Context, client *databricks.WorkspaceClient, secretScopeName, privateKeyName, publicKeyName string) ([]byte, []byte, error) {
	privateKeyBytes, err := GetSecret(ctx, client, secretScopeName, privateKeyName)
	if errors.Is(err, databricks.ErrResourceDoesNotExist) {
		return nil, nil, missingKeyPairError(secretScopeName)
	}
	if err != nil {
		return nil, nil, fmt.Errorf("failed to get private key from secrets scope: %w", err)
	}
	publicKeyBytes, err := GetSecret(ctx, client, secretScopeName, publicKeyName)
	if errors.Is(err, databricks.ErrResourceDoesNotExist) {
		return nil, nil, missingKeyPairError(secretScopeName)
	}
	if err != nil {
		return nil, nil, fmt.Errorf("failed to get public key from secrets scope: %w", err)
	}
	return privateKeyBytes, publicKeyBytes, nil
}

func missingKeyPairError(secretScopeName string) error {
	return fmt.Errorf("secret scope %s holds no SSH key pair: %w", secretScopeName, errStoredKeyPairGone)
}

// WaitForSSHKeyPairFromSecrets returns a key pair another process creates in the scope, checking
// every pollInterval until both halves are there or ctx ends. Only the key's absence is waited
// out; any other read failure is returned.
func WaitForSSHKeyPairFromSecrets(ctx context.Context, client *databricks.WorkspaceClient, secretScopeName, privateKeyName, publicKeyName string, pollInterval time.Duration) ([]byte, []byte, error) {
	for {
		privateKeyBytes, err := GetSecret(ctx, client, secretScopeName, privateKeyName)
		if err == nil {
			// The private key is written first, so the public one may not be there yet.
			var publicKeyBytes []byte
			publicKeyBytes, err = GetSecret(ctx, client, secretScopeName, publicKeyName)
			if err == nil {
				return privateKeyBytes, publicKeyBytes, nil
			}
		}
		if !errors.Is(err, databricks.ErrResourceDoesNotExist) {
			return nil, nil, fmt.Errorf("failed to get the key pair from secrets scope: %w", err)
		}
		select {
		case <-ctx.Done():
			return nil, nil, fmt.Errorf("waiting for the key pair in secrets scope %s: %w", secretScopeName, ctx.Err())
		case <-time.After(pollInterval):
		}
	}
}

func CheckAndGenerateSSHKeyPairFromSecrets(ctx context.Context, client *databricks.WorkspaceClient, secretScopeName, privateKeyName, publicKeyName string) ([]byte, []byte, error) {
	privateKeyBytes, err := GetSecret(ctx, client, secretScopeName, privateKeyName)
	// Only a key the workspace reports missing is generated: on any other failure, such as a
	// read that never reached the workspace, the scope may hold a pair that a new one would
	// replace, or leave mismatched if only one of the writes succeeds.
	if err != nil && !errors.Is(err, databricks.ErrResourceDoesNotExist) {
		return nil, nil, fmt.Errorf("failed to get private key from secrets scope: %w", err)
	}
	if err != nil {
		privateKeyBytes, publicKeyBytes, err := generateSSHKeyPair()
		if err != nil {
			return nil, nil, fmt.Errorf("failed to generate SSH key pair: %w", err)
		}

		err = putSecret(ctx, client, secretScopeName, privateKeyName, string(privateKeyBytes))
		if err != nil {
			return nil, nil, err
		}

		err = putSecret(ctx, client, secretScopeName, publicKeyName, string(publicKeyBytes))
		if err != nil {
			return nil, nil, err
		}

		return privateKeyBytes, publicKeyBytes, nil
	} else {
		publicKeyBytes, err := GetSecret(ctx, client, secretScopeName, publicKeyName)
		if err != nil {
			return nil, nil, fmt.Errorf("failed to get public key from secrets scope: %w", err)
		}

		return privateKeyBytes, publicKeyBytes, nil
	}
}
