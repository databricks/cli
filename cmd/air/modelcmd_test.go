package aircmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/retries"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"
)

func TestStoppedWaiting(t *testing.T) {
	assert.NoError(t, stoppedWaiting(t.Context(), errors.New("boom")))

	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	// The SDK's endpoint poller reports Ctrl-C as its own timeout.
	assert.ErrorIs(t, stoppedWaiting(canceled, &retries.ErrTimedOut{}), errInterrupted)
	assert.ErrorIs(t, stoppedWaiting(canceled, context.Canceled), errInterrupted)

	expired, cancelExpired := context.WithTimeout(t.Context(), -time.Second)
	defer cancelExpired()
	assert.ErrorIs(t, stoppedWaiting(expired, context.DeadlineExceeded), errTimedOut)
	assert.ErrorIs(t, stoppedWaiting(t.Context(), &retries.ErrTimedOut{}), errTimedOut)

	// The SDK's rate limiter fails a request past the deadline before the
	// context's timer marks it done.
	passed := deadlinePassedContext{t.Context()}
	assert.ErrorIs(t, stoppedWaiting(passed, errors.New("failed in rate limiter: rate: Wait(n=1) would exceed context deadline")), errTimedOut)
}

// deadlinePassedContext has a deadline that has passed but isn't done yet.
type deadlinePassedContext struct{ context.Context }

func (deadlinePassedContext) Deadline() (time.Time, bool) {
	return time.Now().Add(-time.Millisecond), true
}

func TestResumeTimeoutArgsDoNotRepeatOneThatRanOut(t *testing.T) {
	assert.Equal(t, []string{"--timeout", "1h0m0s"}, resumeTimeoutArgs(errTimedOut, 3*time.Second, time.Hour))
	// A longer wait than the default is the user's choice, and so is the timeout
	// of a run that was interrupted, or failed, before it ran out.
	assert.Equal(t, []string{"--timeout", "3h0m0s"}, resumeTimeoutArgs(errTimedOut, 3*time.Hour, time.Hour))
	assert.Equal(t, []string{"--timeout", "3s"}, resumeTimeoutArgs(errInterrupted, 3*time.Second, time.Hour))
	assert.Equal(t, []string{"--timeout", "3s"}, resumeTimeoutArgs(nil, 3*time.Second, time.Hour))
	// The default is left out, also once it ran out.
	assert.Empty(t, resumeTimeoutArgs(nil, time.Hour, time.Hour))
	assert.Empty(t, resumeTimeoutArgs(errTimedOut, time.Hour, time.Hour))
}

func TestModelErrorCode(t *testing.T) {
	for _, tt := range []struct {
		name      string
		err       error
		code      string
		retryable bool
	}{
		{
			name:      "interrupted",
			err:       fmt.Errorf("air serve %w", errInterrupted),
			code:      "INTERRUPTED",
			retryable: true,
		},
		{
			name:      "timed out",
			err:       fmt.Errorf("air models register %w", errTimedOut),
			code:      "TIMEOUT",
			retryable: true,
		},
		{
			name: "invalid input",
			err:  withCode(codeInvalidArgs, false, errors.New("uc_model must be a Unity Catalog model name")),
			code: "INVALID_ARGS",
		},
		{
			name:      "staging failed",
			err:       withCode(codeStagingFailed, true, errors.New("copying failed")),
			code:      "STAGING_FAILED",
			retryable: true,
		},
		{
			name:      "server unavailable",
			err:       fmt.Errorf("x: %w", &apierr.APIError{ErrorCode: "TEMPORARILY_UNAVAILABLE", StatusCode: 503}),
			code:      "TEMPORARILY_UNAVAILABLE",
			retryable: true,
		},
		{
			name: "bad request",
			err:  fmt.Errorf("x: %w", &apierr.APIError{ErrorCode: "INVALID_PARAMETER_VALUE", StatusCode: 400}),
			code: "INVALID_PARAMETER_VALUE",
		},
		{
			name: "rejected credential",
			err:  &apierr.APIError{ErrorCode: "UNAUTHENTICATED", StatusCode: 401},
			code: "UNAUTHENTICATED",
		},
		{
			name: "rejected credential without a code",
			err:  &apierr.APIError{StatusCode: 401},
			code: "UNAUTHENTICATED",
		},
		{
			name: "missing privilege",
			err:  fmt.Errorf("x: %w", &apierr.APIError{ErrorCode: "PERMISSION_DENIED", StatusCode: 403}),
			code: "PERMISSION_DENIED",
		},
		{
			name:      "request timeout",
			err:       &apierr.APIError{ErrorCode: "REQUEST_TIMEOUT", StatusCode: 408},
			code:      "REQUEST_TIMEOUT",
			retryable: true,
		},
		{
			name:      "5xx without a body",
			err:       &apierr.APIError{StatusCode: 502},
			code:      "INTERNAL_ERROR",
			retryable: true,
		},
		{
			name: "not implemented",
			err:  &apierr.APIError{ErrorCode: "NOT_IMPLEMENTED", StatusCode: 501},
			code: "NOT_IMPLEMENTED",
		},
		{
			name: "error body without a code",
			err:  &apierr.APIError{ErrorCode: "<nil>", StatusCode: 400},
			code: "INTERNAL_ERROR",
		},
		{
			name:      "lost connection",
			err:       errors.New("connection reset by peer"),
			code:      "INTERNAL_ERROR",
			retryable: true,
		},
		{
			name: "endpoint update failed",
			err:  withCode(codeEndpointUpdateFailed, false, errors.New("the endpoint's update ended in UPDATE_FAILED")),
			code: "ENDPOINT_UPDATE_FAILED",
		},
		{
			name: "endpoint not ready",
			err:  withCode(codeEndpointNotReady, false, errEndpointNotReady),
			code: "ENDPOINT_NOT_READY",
		},
	} {
		code, retryable := modelErrorCode(tt.err)
		assert.Equal(t, tt.code, code, tt.name)
		assert.Equal(t, tt.retryable, retryable, tt.name)
	}
}

// refusingServer answers every API request as the gateway answers a revoked token:
// a 403 whose error_code is the number 403. With validLogin, the current-user
// lookup succeeds, as for a caller whose login is fine.
func refusingServer(t *testing.T, validLogin bool) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/.well-known/"):
			w.WriteHeader(http.StatusNotFound)
		case validLogin && strings.HasSuffix(r.URL.Path, "/scim/v2/Me"):
			_, _ = w.Write([]byte(`{"userName": "someone@example.com"}`))
		default:
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error_code": 403, "message": "Invalid access token."}`))
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestModelCommandsReportARefusedLogin(t *testing.T) {
	tests := []struct {
		name  string
		run   func(t *testing.T, buf *bytes.Buffer, srvURL string) error
		keeps string
	}{
		{
			name: "serve",
			run: func(t *testing.T, buf *bytes.Buffer, srvURL string) error {
				return runServeCmd(t, flags.OutputJSON, buf, srvURL, minimalServeConfig)
			},
			keeps: "listing the versions of main.models.qwen",
		},
		{
			name: "register",
			run: func(t *testing.T, buf *bytes.Buffer, srvURL string) error {
				return runRegisterCmd(t, flags.OutputJSON, buf, srvURL, commandRegisterConfig, "idempotency-key", "key-1")
			},
			keeps: "with idempotency key key-1 failed",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			require.ErrorIs(t, tt.run(t, &buf, refusingServer(t, false).URL), root.ErrAlreadyPrinted)
			var got errorEnvelope
			require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
			assert.Equal(t, "UNAUTHENTICATED", got.Error.Code)
			assert.False(t, got.Error.Retryable)
			assert.Contains(t, got.Error.Message, "authentication was not successful: ")
			// What was done, and how to continue it, is kept.
			assert.Contains(t, got.Error.Message, tt.keeps)
			assert.Contains(t, got.Error.Message, "Invalid access token.")

			// The same answer isn't a bad login for a caller the workspace knows.
			buf.Reset()
			require.ErrorIs(t, tt.run(t, &buf, refusingServer(t, true).URL), root.ErrAlreadyPrinted)
			got = errorEnvelope{}
			require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
			assert.Equal(t, "INTERNAL_ERROR", got.Error.Code)
			assert.Contains(t, got.Error.Message, "Invalid access token.")
		})
	}
}

func TestTransientModelRequest(t *testing.T) {
	for _, tt := range []struct {
		name      string
		err       error
		transient bool
	}{
		{
			name:      "server error",
			err:       &apierr.APIError{ErrorCode: "INTERNAL_ERROR", StatusCode: 500},
			transient: true,
		},
		{
			name:      "response cut off mid-body",
			err:       fmt.Errorf("response body: %w", io.ErrUnexpectedEOF),
			transient: true,
		},
		{
			name:      "stream reset mid-body",
			err:       fmt.Errorf("response body: %w", errors.New("stream error: stream ID 3; INTERNAL_ERROR; received from peer")),
			transient: true,
		},
		{
			name:      "connection reset mid-body",
			err:       fmt.Errorf("response body: %w", &net.OpError{Op: "read", Net: "tcp", Err: syscall.ECONNRESET}),
			transient: true,
		},
		{
			// The SDK has already repeated it for its whole retry timeout.
			name: "connection reset during the round trip",
			err:  &url.Error{Op: "Post", URL: "https://example.test", Err: &net.OpError{Op: "read", Net: "tcp", Err: syscall.ECONNRESET}},
		},
		{
			// The SDK has already repeated it for its whole retry timeout.
			name: "i/o timeout during the round trip",
			err:  &url.Error{Op: "Post", URL: "https://example.test", Err: &net.OpError{Op: "read", Net: "tcp", Err: os.ErrDeadlineExceeded}},
		},
		{
			// The SDK doesn't repeat an EOF before the response, so this code does.
			name:      "connection closed during the round trip",
			err:       &url.Error{Op: "Post", URL: "https://example.test", Err: io.EOF},
			transient: true,
		},
		{
			name:      "stream reset during the round trip",
			err:       &url.Error{Op: "Post", URL: "https://example.test", Err: errors.New("stream error: stream ID 3; INTERNAL_ERROR; received from peer")},
			transient: true,
		},
		{
			name:      "GOAWAY then closed during the round trip",
			err:       &url.Error{Op: "Post", URL: "https://example.test", Err: errors.New(`http2: server sent GOAWAY and closed the connection; LastStreamID=1, ErrCode=NO_ERROR, debug=""`)},
			transient: true,
		},
		{
			name: "not implemented",
			err:  &apierr.APIError{ErrorCode: "NOT_IMPLEMENTED", StatusCode: 501},
		},
		{
			name: "bad request",
			err:  &apierr.APIError{ErrorCode: "INVALID_PARAMETER_VALUE", StatusCode: 400},
		},
		{
			name: "any other error",
			err:  errors.New("boom"),
		},
	} {
		assert.Equal(t, tt.transient, transientModelRequest(t.Context(), tt.err), tt.name)
	}
}

func TestWholeNumber(t *testing.T) {
	var n wholeNumber
	require.NoError(t, yaml.Unmarshal([]byte("4"), &n))
	assert.Equal(t, wholeNumber(4), n)
	for _, text := range []string{"0.5", "two", "[1]", `"3"`} {
		assert.ErrorContains(t, yaml.Unmarshal([]byte(text), &n), "is not a whole number", text)
	}
}

func TestValidateUCModelName(t *testing.T) {
	assert.NoError(t, validateUCModelName("main.serving.defect-detector", "uc_model"))
	for _, name := range []string{"", "qwen", "a.b", "a.b.c.d", "a.b/c.d", "a. b.c", "main.models.`qwen`"} {
		assert.ErrorContains(t, validateUCModelName(name, "--uc-model"), "--uc-model must be a Unity Catalog model name", name)
	}
}

// dryRunModelCommands are the model commands, with a config that is valid for each.
var dryRunModelCommands = []struct {
	name   string
	newCmd func() *cobra.Command
	config string
}{
	{
		name:   "serve",
		newCmd: newServeCommand,
		config: minimalServeConfig,
	},
	{
		name:   "register",
		newCmd: func() *cobra.Command { return newRegisterCommandWithPollInterval(time.Millisecond) },
		config: commandRegisterConfig,
	},
}

// A dry run of a model command fails for a profile the real run can't load, with the
// error the real run gives, and passes wherever the real run gets past the profile.
func TestDryRunChecksTheProfile(t *testing.T) {
	const devProfile = "[dev]\nhost = https://dev.example.test\ntoken = dapi-test\n"
	cases := []struct {
		name       string
		file       string
		noFile     bool
		profile    string
		envProfile string
		envHost    string
		// wantErr is the text the error must contain; empty when the dry run passes.
		wantErr string
	}{
		{
			name:    "named profile exists",
			file:    devProfile,
			profile: "dev",
		},
		{
			name:    "named profile is missing",
			file:    devProfile,
			profile: "nope",
			wantErr: "has no nope profile configured",
		},
		{
			name:    "section with no keys is no profile",
			file:    devProfile + "\n[empty]\n",
			profile: "empty",
			wantErr: "has no empty profile configured",
		},
		{
			name:       "--profile wins over the environment",
			file:       devProfile,
			profile:    "dev",
			envProfile: "nope",
		},
		{
			name:       "environment names a missing profile",
			file:       devProfile,
			envProfile: "nope",
			wantErr:    "has no nope profile configured",
		},
		{
			name:    "missing profile fails even with the host from the environment",
			file:    devProfile,
			profile: "nope",
			envHost: "https://env.example.test",
			wantErr: "has no nope profile configured",
		},
		{
			name: "no profile named passes",
			file: devProfile,
		},
		{
			name: "missing default profile is not checked",
			file: devProfile + "\n[__settings__]\ndefault_profile = gone\n",
		},
		{
			name:    "reserved section name is refused",
			file:    devProfile,
			profile: "__settings__",
			wantErr: "__settings__ is a reserved section name and cannot be used as a profile",
		},
		{
			name:       "reserved section name from the environment is refused",
			file:       devProfile,
			envProfile: "__settings__",
			wantErr:    "__settings__ is a reserved section name and cannot be used as a profile",
		},
		{
			name:    "reserved section name passes with no config file",
			noFile:  true,
			profile: "__settings__",
		},
		{
			name: "malformed config file passes when no profile is named",
			file: "[dev\nhost = https://dev.example.test\n",
		},
		{
			name:    "no config file passes, since the environment can supply the host",
			noFile:  true,
			profile: "nope",
		},
		{
			name:    "malformed config file fails",
			file:    "[dev\nhost = https://dev.example.test\n",
			profile: "dev",
			wantErr: "cannot parse config file",
		},
	}
	for _, command := range dryRunModelCommands {
		for _, tt := range cases {
			for _, out := range []flags.Output{flags.OutputText, flags.OutputJSON} {
				t.Run(command.name+"/"+tt.name+"/"+string(out), func(t *testing.T) {
					path := filepath.Join(t.TempDir(), "databrickscfg")
					if !tt.noFile {
						require.NoError(t, os.WriteFile(path, []byte(tt.file), 0o600))
					}
					t.Setenv("DATABRICKS_CONFIG_FILE", path)
					t.Setenv("DATABRICKS_CONFIG_PROFILE", tt.envProfile)
					t.Setenv("DATABRICKS_HOST", tt.envHost)

					cmd := command.newCmd()
					cmd.Flags().String("profile", "", "")
					var buf bytes.Buffer
					err := execModelCmd(t, cmd, out, &buf, "", "file", writeConfigFile(t, "config.yaml", command.config), "dry-run", "true", "profile", tt.profile)

					if tt.wantErr == "" {
						require.NoError(t, err)
						if out == flags.OutputJSON {
							var got struct {
								Data struct {
									Status string `json:"status"`
								} `json:"data"`
							}
							require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
							assert.Equal(t, "DRY_RUN_OK", got.Data.Status)
						}
						return
					}
					require.Error(t, err)
					if out == flags.OutputText {
						assert.ErrorContains(t, err, tt.wantErr)
						return
					}
					require.ErrorIs(t, err, root.ErrAlreadyPrinted)
					var got errorEnvelope
					require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
					assert.Equal(t, "INVALID_ARGS", got.Error.Code)
					assert.False(t, got.Error.Retryable)
					assert.Contains(t, got.Error.Message, tt.wantErr)
				})
			}
		}
	}
}

// The real run reads a file's default_profile only when no bundle in the working
// directory pins a host, so a stale default_profile doesn't fail a dry run.
func TestDryRunInABundleDirectoryIgnoresTheDefaultProfile(t *testing.T) {
	bundle := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(bundle, "databricks.yml"), []byte("bundle:\n  name: air-dry-run\nworkspace:\n  host: https://dev.example.test\n"), 0o600))
	t.Chdir(bundle)
	path := filepath.Join(t.TempDir(), "databrickscfg")
	require.NoError(t, os.WriteFile(path, []byte("[dev]\nhost = https://dev.example.test\ntoken = dapi-test\n\n[__settings__]\ndefault_profile = gone\n"), 0o600))
	t.Setenv("DATABRICKS_CONFIG_FILE", path)
	t.Setenv("DATABRICKS_CONFIG_PROFILE", "")
	t.Setenv("DATABRICKS_HOST", "")

	for _, command := range dryRunModelCommands {
		for _, out := range []flags.Output{flags.OutputText, flags.OutputJSON} {
			t.Run(command.name+"/"+string(out), func(t *testing.T) {
				cmd := command.newCmd()
				cmd.Flags().String("profile", "", "")
				var buf bytes.Buffer
				require.NoError(t, execModelCmd(t, cmd, out, &buf, "", "file", writeConfigFile(t, "config.yaml", command.config), "dry-run", "true"))
				if out == flags.OutputJSON {
					var got struct {
						Data struct {
							Status string `json:"status"`
						} `json:"data"`
					}
					require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
					assert.Equal(t, "DRY_RUN_OK", got.Data.Status)
				}
			})
		}
	}
}
