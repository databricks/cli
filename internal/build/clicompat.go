package build

import (
	_ "embed"

	"golang.org/x/mod/semver"
)

// agentSkillsFallbackVersion is the skills release that was the latest when the
// binary was built. Release builds set it with -ldflags -X from the version the
// skills repository publishes (see .goreleaser.yaml and the release-build
// workflow). It is empty in development builds and when the lookup failed at
// build time, so the binary then uses checkedInAgentSkillsFallbackVersion.
var agentSkillsFallbackVersion string

// checkedInAgentSkillsFallbackVersion is the tested release the fallback starts
// from. A release build normally supersedes it with the release that was the
// latest at build time. Updating it requires a new CLI build.
const checkedInAgentSkillsFallbackVersion = "0.2.47"

// AgentSkillsFallbackVersion is the skills release the CLI uses when it tracks
// the latest release but cannot look it up: the newer of the release known at
// build time and the checked-in one.
func AgentSkillsFallbackVersion() string {
	v := agentSkillsFallbackVersion
	if semver.IsValid("v"+v) && semver.Compare("v"+v, "v"+checkedInAgentSkillsFallbackVersion) > 0 {
		return v
	}
	return checkedInAgentSkillsFallbackVersion
}

// CLICompatManifestJSON is the cli-compat.json manifest embedded at compile time.
// Used as the last-resort fallback when both remote fetch and local cache fail.
//
//go:embed cli-compat.json
var CLICompatManifestJSON []byte
