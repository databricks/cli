package ssh

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestExternalServerOptionsValidate(t *testing.T) {
	s := ExternalServer{
		ConnectionName: "air-ssh-1a2b3c4d",
		Check:          func(context.Context) error { return nil },
		Timeout:        time.Hour,
		IDE:            "vscode",
	}

	opts := externalServerOptions("dogfood", s)

	require.NoError(t, opts.Validate())
	assert.Equal(t, "air-ssh-1a2b3c4d", opts.SessionIdentifier())
	assert.True(t, opts.IsServerlessMode())
	assert.Equal(t, "dogfood", opts.Profile)
	assert.Equal(t, time.Hour, opts.ExternalServerTimeout)
	// The key names must be the ones the in-job server reads and writes.
	assert.Equal(t, "client-public-key", opts.ClientPublicKeyName)
	assert.Equal(t, "server-public-key", opts.ServerPublicKeyName)
}

func TestConnectToExternalServerNeedsCheck(t *testing.T) {
	// The check is rejected before the workspace client is used.
	err := ConnectToExternalServer(t.Context(), nil, ExternalServer{ConnectionName: "air-ssh-1", Timeout: time.Hour})

	assert.ErrorContains(t, err, "needs a check")
}
