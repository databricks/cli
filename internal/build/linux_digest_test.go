package build

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestLinuxBinarySHA256(t *testing.T) {
	amd64, arm64 := buildLinuxAmd64SHA256, buildLinuxArm64SHA256
	t.Cleanup(func() { buildLinuxAmd64SHA256, buildLinuxArm64SHA256 = amd64, arm64 })

	// What a build outside the release workflow carries.
	buildLinuxAmd64SHA256, buildLinuxArm64SHA256 = "", ""
	assert.Empty(t, LinuxBinarySHA256("amd64"))
	assert.Empty(t, LinuxBinarySHA256("arm64"))

	buildLinuxAmd64SHA256, buildLinuxArm64SHA256 = "aa", "bb"
	assert.Equal(t, "aa", LinuxBinarySHA256("amd64"))
	assert.Equal(t, "bb", LinuxBinarySHA256("arm64"))
	assert.Empty(t, LinuxBinarySHA256("riscv64"))
}
