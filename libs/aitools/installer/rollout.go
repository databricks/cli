package installer

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"

	"github.com/databricks/cli/internal/build"
	"github.com/databricks/cli/libs/aitools/agents"
	"github.com/databricks/cli/libs/aitools/installer/consent"
	"github.com/databricks/cli/libs/clicompat"
	"github.com/databricks/cli/libs/dbr"
	"github.com/databricks/cli/libs/env"
)

const (
	// holdoutPercent is the share of machines (by holdoutBucket) that never get
	// Databricks AI tools automatically, so the rest can be compared with them.
	holdoutPercent = 10

	// versionEnv sets the CLI version the rollout sees. Acceptance tests use it
	// to simulate releases and upgrades: their binaries are development builds,
	// which never get the tools automatically. Not a documented, user-facing
	// setting.
	versionEnv = "DATABRICKS_AITOOLS_AUTO_INSTALL_CLI_VERSION"

	// cacheEnabledEnv mirrors libs/cache's switch: with the cache turned off,
	// nothing happens automatically.
	cacheEnabledEnv = "DATABRICKS_CACHE_ENABLED"
)

// Environment is what the environment of this run says about installing and
// updating Databricks AI tools automatically. The question of `auth login` and
// the auto-updater both read it.
type Environment struct {
	// Version is the CLI version, or the one versionEnv sets.
	Version        string
	OnRuntime      bool
	CacheDisabled  bool
	RootInUserHome bool
	CI             bool
	// OptedOut is set by DATABRICKS_AITOOLS_AUTO_INSTALL=false, or by a "no"
	// earlier in this process.
	OptedOut bool
}

// ReadEnvironment reads the environment of this run. rootInUserHome is
// RootInUserHome; tests replace it.
func ReadEnvironment(ctx context.Context, rootInUserHome func(context.Context) bool) Environment {
	return Environment{
		Version:        cliVersion(ctx),
		OnRuntime:      dbr.RunsOnRuntime(ctx),
		CacheDisabled:  cacheDisabled(ctx),
		RootInUserHome: rootInUserHome(ctx),
		CI:             agents.InCI(ctx),
		OptedOut:       consent.EnvOptedOut(ctx) || consent.Declined(ctx),
	}
}

// Ineligible returns why nothing happens automatically in this environment, or
// "" when it may: on Databricks Runtime, with the cache turned off, on a
// development build, or as root in another user's home. CI and an opt-out are
// not reasons here; the auto-updater records them once per CLI version.
func (e Environment) Ineligible() string {
	switch {
	case e.OnRuntime:
		return "on_runtime"
	case e.CacheDisabled:
		return "cache_disabled"
	case build.IsDevelopmentVersion(e.Version):
		return "development_build"
	case e.RootInUserHome:
		return "root_in_user_home"
	}
	return ""
}

// GateOn reports whether the compatibility manifest turns automatic installs
// and updates on for version. It fails when the manifest could not be fetched:
// the gate is then unknown, not off.
func GateOn(ctx context.Context, version string) (bool, error) {
	return clicompat.ResolveAutoInstall(ctx, version)
}

// NewID returns a random per-machine identifier for consent.State.ID.
func NewID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// InHoldout reports whether the machine with this ID is in the holdout, the
// machines that never get the tools automatically.
func InHoldout(id string) bool {
	return holdoutBucket(id) < holdoutPercent
}

func holdoutBucket(id string) int {
	sum := sha256.Sum256([]byte("aitools-auto-install:" + id))
	return int(binary.BigEndian.Uint64(sum[:8]) % 100)
}

func cliVersion(ctx context.Context) string {
	if v := env.Get(ctx, versionEnv); v != "" {
		return v
	}
	return build.GetInfo().Version
}

func cacheDisabled(ctx context.Context) bool {
	enabled, ok := env.GetBool(ctx, cacheEnabledEnv)
	return ok && !enabled
}
