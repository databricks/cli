package installer

import (
	"golang.org/x/mod/semver"
)

// VersionToken renders a skills/plugin version for output: the "latest"
// sentinel is explicit about tracking main; a concrete version gets a leading "v".
func VersionToken(v string) string {
	if v == "" {
		return "version unknown"
	}
	if v == "latest" {
		return "latest (tracking main)"
	}
	if !semver.IsValid("v" + v) {
		return v
	}
	return "v" + v
}
