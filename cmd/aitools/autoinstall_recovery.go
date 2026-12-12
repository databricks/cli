package aitools

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/databricks/cli/libs/aitools/autoinstall"
	"github.com/databricks/cli/libs/aitools/installer"
	"github.com/databricks/cli/libs/log"
)

// isUnfinishedFirstInstall reports whether prior represents an interrupted
// auto-install first run whose partial global state has not been rewritten by
// another command.
func isUnfinishedFirstInstall(prior autoinstall.State, existing *installer.InstallState) (bool, error) {
	if !prior.Installing {
		return false, nil
	}
	if existing == nil {
		return true, nil
	}
	digest, err := installStateDigest(existing)
	if err != nil {
		return false, err
	}
	return digest == prior.InstallStateDigest, nil
}

// installStateSaved reports whether the global directory has install state.
// State that cannot be read counts as saved: something wrote it.
func installStateSaved(globalDir string) bool {
	existing, err := installer.LoadState(globalDir)
	return err != nil || existing != nil
}

// saveInstallStateDigest records the digest of the install state that a first
// install saved, before it runs an agent CLI or when it did not finish, so
// that a later run can tell it from install state that anything else wrote.
// Without the digest, a later run updates that state instead of finishing the
// install.
func saveInstallStateDigest(ctx context.Context, globalDir string) {
	existing, err := installer.LoadState(globalDir)
	if err == nil && existing == nil {
		return
	}
	var digest string
	if err == nil {
		digest, err = installStateDigest(existing)
	}
	if err == nil {
		err = autoinstall.SaveInstallStateDigest(ctx, digest)
	}
	if err != nil {
		log.Debugf(ctx, "auto-install: could not save the state: %v", err)
	}
}

// installStateDigest returns a digest of the install state without its MCP
// section, which the mcp commands write.
func installStateDigest(s *installer.InstallState) (string, error) {
	c := *s
	c.MCP = nil
	data, err := json.Marshal(&c)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}
