package ssh

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/databricks/cli/libs/telemetry/protos"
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
			wantErr: "positive ExternalServerTimeout",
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
			wantErr: "ssh arguments cannot be used with an IDE session",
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

	require.ErrorContains(t, err, "positive ExternalServerTimeout")
	assert.True(t, IsNotConnected(err))
}

// fakePrepare records which prepare steps ran, failing the one named in failAt.
func fakePrepare(failAt string, ran *[]string) prepareSteps {
	step := func(name string) error {
		*ran = append(*ran, name)
		if name == failAt {
			return errors.New(name + " failed")
		}
		return nil
	}
	return prepareSteps{
		check:  func(context.Context) error { return step("check") },
		upload: func(context.Context) error { return step("upload") },
		createScope: func(context.Context) (string, error) {
			return "scope-1", step("createScope")
		},
		createKey:   func(_ context.Context, scope string) error { return step("createKey " + scope) },
		deleteScope: func(_ context.Context, scope string) { *ran = append(*ran, "deleteScope "+scope) },
		report: func(_ context.Context, category protos.SshTunnelErrorCategory, _ error) {
			*ran = append(*ran, "report "+string(category))
		},
	}
}

func TestPrepareExternalServerOrderAndCleanup(t *testing.T) {
	for _, tc := range []struct {
		name    string
		failAt  string
		wantRan []string
	}{
		{
			name:    "success",
			wantRan: []string{"check", "upload", "createScope", "createKey scope-1"},
		},
		{
			// Nothing is created for a session that can't work.
			name:    "check fails",
			failAt:  "check",
			wantRan: []string{"check"},
		},
		{
			// The upload comes first, so its failure leaves no scope behind.
			name:    "upload fails",
			failAt:  "upload",
			wantRan: []string{"check", "upload", "report BINARY_UPLOAD_FAILED"},
		},
		{
			name:    "scope fails",
			failAt:  "createScope",
			wantRan: []string{"check", "upload", "createScope", "report SECRET_SCOPE_FAILED"},
		},
		{
			name:    "key fails",
			failAt:  "createKey scope-1",
			wantRan: []string{"check", "upload", "createScope", "createKey scope-1", "deleteScope scope-1", "report KEY_GENERATION_FAILED"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var ran []string

			scope, err := prepareExternalServer(t.Context(), fakePrepare(tc.failAt, &ran))

			assert.Equal(t, tc.wantRan, ran)
			if tc.failAt == "" {
				require.NoError(t, err)
				assert.Equal(t, "scope-1", scope)
			} else {
				require.ErrorContains(t, err, tc.failAt+" failed")
				assert.Empty(t, scope)
			}
		})
	}
}
