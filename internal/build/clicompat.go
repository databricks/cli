package build

import (
	_ "embed"

	"golang.org/x/mod/semver"
)

// agentSkillsFallbackVersion is the skills release that was the latest when the
// binary was built. Release builds set it with -ldflags -X from the version the
// skills repository publishes (see .goreleaser.yaml and the release-build
// workflow). It is empty in development builds and when the lookup failed at
// build time.
var agentSkillsFallbackVersion string

// AgentSkillsFallbackVersion is the skills release that was the latest when the
// binary was built, or "" when none is known. A CLI that tracks the latest
// release but cannot look it up installs the newer of this release and the
// pin of its compatibility manifest entry, so the pin is the checked-in
// fallback and this release only ever moves it forward.
func AgentSkillsFallbackVersion() string {
	if semver.IsValid("v" + agentSkillsFallbackVersion) {
		return agentSkillsFallbackVersion
	}
	return ""
}

// CLICompatManifestJSON is the cli-compat.json manifest embedded at compile time.
// Used as the last-resort fallback when both remote fetch and local cache fail.
//
//go:embed cli-compat.json
var CLICompatManifestJSON []byte
