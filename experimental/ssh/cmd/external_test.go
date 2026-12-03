package ssh

import (
	"context"
	"testing"
	"time"

	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/config"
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
		{
			name:    "no check",
			modify:  func(s *ExternalServer) { s.Check = nil },
			wantErr: "needs a check",
		},
		{
			name:    "no timeout",
			modify:  func(s *ExternalServer) { s.Timeout = 0 },
			wantErr: "positive wait timeout",
		},
		{
			name:    "bad name",
			modify:  func(s *ExternalServer) { s.ConnectionName = "my conn" },
			wantErr: "must consist of letters",
		},
		{
			name:    "bad IDE",
			modify:  func(s *ExternalServer) { s.IDE = "vim" },
			wantErr: "invalid IDE value",
		},
		{
			name: "IDE with ssh arguments",
			modify: func(s *ExternalServer) {
				s.IDE = "vscode"
				s.AdditionalArgs = []string{"-L", "8080:localhost:8080"}
			},
			wantErr: "additional ssh arguments cannot be used with an IDE session",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := valid
			tc.modify(&s)
			assert.ErrorContains(t, validateExternalServer("", s), tc.wantErr)
		})
	}
}

func TestConnectToExternalServerInvalidIsNotConnected(t *testing.T) {
	// The caller already started the server, so a rejected option must still tell it nobody
	// connected, letting it stop the run.
	s := ExternalServer{ConnectionName: "air-ssh-1", Check: func(context.Context) error { return nil }}

	err := ConnectToExternalServer(t.Context(), &databricks.WorkspaceClient{Config: &config.Config{}}, s)

	require.ErrorContains(t, err, "positive wait timeout")
	assert.True(t, IsNotConnected(err))
}
