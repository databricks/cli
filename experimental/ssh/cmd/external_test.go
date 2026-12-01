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

func TestValidateExternalServer(t *testing.T) {
	valid := ExternalServer{ConnectionName: "air-ssh-1", Check: func(context.Context) error { return nil }, Timeout: time.Hour}
	require.NoError(t, validateExternalServer("", valid))

	for _, tc := range []struct {
		name    string
		modify  func(*ExternalServer)
		wantErr string
	}{
		{"no check", func(s *ExternalServer) { s.Check = nil }, "needs a check"},
		{"no timeout", func(s *ExternalServer) { s.Timeout = 0 }, "positive wait timeout"},
		{"bad name", func(s *ExternalServer) { s.ConnectionName = "my conn" }, "must consist of letters"},
		{"bad IDE", func(s *ExternalServer) { s.IDE = "vim" }, "invalid IDE value"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := valid
			tc.modify(&s)
			assert.ErrorContains(t, validateExternalServer("", s), tc.wantErr)
		})
	}
}
