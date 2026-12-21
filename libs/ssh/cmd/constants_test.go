package ssh

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// CLI versions before the per-user keys scope delete and rewrite ~/.ssh-tunnel with the keys of
// another scope when their server starts, and such a server can run next to one of this version
// on the same cluster.
func TestServerConfigDirIsNotTheOneOfEarlierVersions(t *testing.T) {
	assert.NotEqual(t, ".ssh-tunnel", serverConfigDir)
}
