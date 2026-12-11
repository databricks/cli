package zerobus

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWorkspaceIDFromEndpoint(t *testing.T) {
	id, err := WorkspaceIDFromEndpoint("https://123.zerobus.us-west-2.cloud.databricks.test")
	require.NoError(t, err)
	assert.Equal(t, "123", id)

	_, err = WorkspaceIDFromEndpoint("https://my-ws.cloud.databricks.test")
	assert.ErrorContains(t, err, "numeric workspace ID")
}
