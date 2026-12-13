package installer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sync/atomic"

	"github.com/databricks/cli/libs/aitools/installer/consent"
	"github.com/databricks/cli/libs/log"
)

// A first install of the global tools can stop partway. It records that in
// consent.State (Installing, PluginAgents, InstallStateDigest), so the
// auto-updater can tell such an install from one that anything else wrote, and
// finish it. The install after a "yes" at `auth login` and the auto-updater's
// repair both go through the functions below.

// firstInstallStarted is set once a first install starts in this process.
var firstInstallStarted atomic.Bool

// MarkInstalling records that a first install of the global tools starts,
// with the agents it gives their plugin, before it installs anything.
func MarkInstalling(ctx context.Context, pluginAgents []string) error {
	firstInstallStarted.Store(true)
	return consent.UpdateState(ctx, func(s *consent.State) {
		s.Installing = true
		s.PluginAgents = pluginAgents
	})
}

// FirstInstallStarted reports whether a first install of the global tools
// started in this process, whether it finished or not. The auto-updater does
// nothing after one: the install is as fresh as it gets, and one that failed
// was just reported.
func FirstInstallStarted() bool {
	return firstInstallStarted.Load()
}

// ResetFirstInstallStarted forgets a first install of this process. Tests that
// install use it to clean up.
func ResetFirstInstallStarted() {
	firstInstallStarted.Store(false)
}

// ClearInstalling records that the first install finished for every agent it
// planned.
func ClearInstalling(ctx context.Context) error {
	return consent.UpdateState(ctx, func(s *consent.State) {
		s.Installing = false
		s.PluginAgents = nil
		s.InstallStateDigest = ""
	})
}

// GlobalTools is what the global installation holds, as a first install sees
// it.
type GlobalTools struct {
	Dir string
	// Installed is the install state to update. It is nil when a first install
	// is to be made or finished.
	Installed *InstallState
	// Unfinished is set when a first install stopped partway and nothing
	// rewrote its install state since.
	Unfinished bool
	// Untracked is set when skills without install state are on disk that no
	// unfinished first install left: the user put them there.
	Untracked bool
}

// FindGlobalTools reads the global installation. prior is the stored state,
// whose markers tell an unfinished first install apart.
func FindGlobalTools(ctx context.Context, prior consent.State) (GlobalTools, error) {
	dir, err := GlobalSkillsDir(ctx)
	if err != nil {
		return GlobalTools{}, err
	}
	existing, err := LoadState(dir)
	if err != nil {
		return GlobalTools{}, err
	}
	unfinished, err := Unfinished(prior, existing)
	if err != nil {
		return GlobalTools{}, err
	}
	t := GlobalTools{Dir: dir, Unfinished: unfinished}
	if existing != nil && !unfinished {
		t.Installed = existing
		return t, nil
	}
	t.Untracked = !unfinished && HasUntrackedSkills(ctx, ScopeGlobal)
	return t, nil
}

// Unfinished reports whether prior represents an interrupted first install
// whose partial global state has not been rewritten by another command.
func Unfinished(prior consent.State, existing *InstallState) (bool, error) {
	if !prior.Installing {
		return false, nil
	}
	if existing == nil {
		return true, nil
	}
	digest, err := InstallStateDigest(existing)
	if err != nil {
		return false, err
	}
	return digest == prior.InstallStateDigest, nil
}

// InstallStateSaved reports whether the global directory has install state.
// State that cannot be read counts as saved: something wrote it.
func InstallStateSaved(globalDir string) bool {
	existing, err := LoadState(globalDir)
	return err != nil || existing != nil
}

// SaveInstallStateDigest records the digest of the install state that a first
// install saved, before it runs an agent CLI or when it did not finish, so
// that a later run can tell it from install state that anything else wrote.
func SaveInstallStateDigest(ctx context.Context, globalDir string) {
	existing, err := LoadState(globalDir)
	if err == nil && existing == nil {
		return
	}
	var digest string
	if err == nil {
		digest, err = InstallStateDigest(existing)
	}
	if err == nil {
		err = consent.UpdateState(context.WithoutCancel(ctx), func(s *consent.State) {
			s.InstallStateDigest = digest
		})
	}
	if err != nil {
		log.Debugf(ctx, "auto-install: could not save the state: %v", err)
	}
}

// InstallStateDigest returns a digest of the install state without its MCP
// section, which the mcp commands write.
func InstallStateDigest(s *InstallState) (string, error) {
	c := *s
	c.MCP = nil
	data, err := json.Marshal(&c)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}
