package zerobus

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestWorkspaceIDFromEndpoint(t *testing.T) {
	id, ok := WorkspaceIDFromEndpoint("https://123.zerobus.us-west-2.cloud.databricks.test")
	assert.True(t, ok)
	assert.Equal(t, "123", id)

	_, ok = WorkspaceIDFromEndpoint("https://my-ws.cloud.databricks.test")
	assert.False(t, ok)
	_, ok = WorkspaceIDFromEndpoint("://bad")
	assert.False(t, ok)
}
