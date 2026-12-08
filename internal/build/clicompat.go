package build

import (
	_ "embed"
	"strings"

	"golang.org/x/mod/semver"
)

// agentSkillsFallbackVersion is the skills release that was the latest when the
// binary was built. Release builds can set it with -ldflags -X from the version
// the skills repository publishes. It is empty in development builds and when
// the release build did not set it.
var agentSkillsFallbackVersion string

// AgentSkillsFallbackVersion is the skills release that was the latest when the
// binary was built, or "" when none is known. A CLI that tracks the latest
// release but cannot look it up installs the newer of this release and the
// pin of its compatibility manifest entry, so the pin is the checked-in
// fallback and this release only ever moves it forward.
func AgentSkillsFallbackVersion() string {
	// A release build may pass the tag rather than the version.
	v := strings.TrimPrefix(agentSkillsFallbackVersion, "v")
	if semver.IsValid("v" + v) {
		return v
	}
	return ""
}

// CLICompatManifestJSON is the cli-compat.json manifest embedded at compile time.
// Used as the last-resort fallback when both remote fetch and local cache fail.
//
//go:embed cli-compat.json
var CLICompatManifestJSON []byte
