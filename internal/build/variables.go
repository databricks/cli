package build

import "sync"

var (
	buildProjectName string = "cli"
	buildVersion     string = ""
)

var (
	buildBranch          string = "undefined"
	buildTag             string = "undefined"
	buildShortCommit     string = "00000000"
	buildFullCommit      string = "0000000000000000000000000000000000000000"
	buildCommitTimestamp string = "0"
	buildSummary         string = "v0.0.0"
)

var (
	buildMajor      string = "0"
	buildMinor      string = "0"
	buildPatch      string = "0"
	buildPrerelease string = ""
	buildIsSnapshot string = "false"
	buildTimestamp  string = "0"
)

// SHA-256 digests of the Linux binaries of the same release, in hex. The release
// build sets them in the binaries it builds after the Linux ones (see "Linux
// binary digests" in .goreleaser.yaml); they are empty in every other build.
var (
	buildLinuxAmd64SHA256 string = ""
	buildLinuxArm64SHA256 string = ""
)

// SetBuildVersion sets the build version for testing purposes.
func SetBuildVersion(version string) {
	buildVersion = version
	getInfo = sync.OnceValue(initialize)
}
