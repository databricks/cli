package internal

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestGenerateMaterializedConfigWritesCloudFalse(t *testing.T) {
	cloud := false

	// tools/testmask/cloud.go skips the PR cloud run on the strength of this exact line. It is
	// in another module, so the two cannot share a constant.
	assert.Contains(t, GenerateMaterializedConfig(&TestConfig{Cloud: &cloud}), "Cloud = false\n")
}
