package build

// LinuxBinarySHA256 returns the SHA-256 digest, in hex, of the `databricks`
// binary that this release publishes for linux/<arch>, or "" when this build
// does not carry it.
//
// A binary cannot hold its own digest, and two binaries cannot hold each
// other's, so only some builds of a release carry them: macOS and Windows
// builds carry both, the linux/amd64 build carries the linux/arm64 digest, and
// the linux/arm64 build carries none. Builds made outside the release workflow
// carry none either.
func LinuxBinarySHA256(arch string) string {
	switch arch {
	case "amd64":
		return buildLinuxAmd64SHA256
	case "arm64":
		return buildLinuxArm64SHA256
	}
	return ""
}
