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
	// holdoutPercent is the share of machines (by holdoutBucket) that never
	// auto-install, so the install rate can be compared with a control group.
	holdoutPercent = 10

	// versionEnv sets the CLI version auto-install sees. Acceptance tests use
	// it to simulate releases and upgrades: their binaries are development
	// builds, which never auto-install. Not a documented, user-facing setting.
	versionEnv = "DATABRICKS_AITOOLS_AUTO_INSTALL_CLI_VERSION"

	// cacheEnabledEnv mirrors libs/cache's env knob: with the cache turned
	// off, auto-install does nothing.
	cacheEnabledEnv = "DATABRICKS_CACHE_ENABLED"
)

// Environment is what the environment of this run says about installing and
// updating Databricks AI tools automatically. The question of `auth login` and
// the auto-updater both read it.
type Environment struct {
	// Version is the running CLI version, or the one versionEnv sets.
	Version string

	// OnRuntime is set on Databricks Runtime, where the home directory does
	// not outlive the cluster and the CLI version is the platform's.
	OnRuntime bool

	// CacheDisabled is DATABRICKS_CACHE_ENABLED=false.
	CacheDisabled bool

	// RootInUserHome is set when the CLI runs as root in a home directory
	// that another user owns (see RootInUserHome).
	RootInUserHome bool

	// CI is set when the CLI runs in continuous integration.
	CI bool

	// OptedOut is DATABRICKS_AITOOLS_AUTO_INSTALL=false, or a "no" earlier in
	// this process (see consent.Declined).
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
		// A "no" earlier in this execution counts even if storing it failed.
		OptedOut: consent.EnvOptedOut(ctx) || consent.Declined(ctx),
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
	// Development and snapshot builds change version with every commit, so
	// they would trigger on every build.
	case build.IsDevelopmentVersion(e.Version):
		return "development_build"
	// Root under sudo with HOME kept would leave files the user cannot
	// change in the user's home.
	case e.RootInUserHome:
		return string(reasonRootInUserHome)
	}
	return ""
}

// GateOn reports whether the compatibility manifest turns auto-install on for
// version. It fails when the manifest could not be fetched: the gate is then
// unknown, not off.
func GateOn(ctx context.Context, version string) (bool, error) {
	return clicompat.ResolveAutoInstall(ctx, version)
}

// NewID returns a random machine identifier for consent.State.ID.
func NewID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// InHoldout reports whether the machine with the identifier id belongs to the
// holdout.
func InHoldout(id string) bool {
	return holdoutBucket(id) < holdoutPercent
}

// holdoutBucket maps a machine identifier to its stable holdout bucket in
// [0, 100).
func holdoutBucket(id string) int {
	sum := sha256.Sum256([]byte("aitools-auto-install:" + id))
	return int(binary.BigEndian.Uint64(sum[:8]) % 100)
}

// cliVersion returns the CLI version auto-install runs for.
func cliVersion(ctx context.Context) string {
	if v := env.Get(ctx, versionEnv); v != "" {
		return v
	}
	return build.GetInfo().Version
}

// cacheDisabled reports whether DATABRICKS_CACHE_ENABLED turns the CLI's cache
// off.
func cacheDisabled(ctx context.Context) bool {
	enabled, ok := env.GetBool(ctx, cacheEnabledEnv)
	return ok && !enabled
}
