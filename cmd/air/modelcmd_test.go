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
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/retries"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"
)

// A wait's display writes nothing until modelProgressInterval has passed, however
// many updates it gets.
func TestWaitDisplayWritesNothingWithinAnInterval(t *testing.T) {
	original := modelProgressInterval
	modelProgressInterval = time.Hour
	t.Cleanup(func() { modelProgressInterval = original })

	var stderr bytes.Buffer
	ctx := cmdio.InContext(t.Context(), cmdio.NewTestIOWith(nil, io.Discard, &stderr, cmdio.TestOptions{}))
	display := newWaitDisplay(ctx, false, "Waiting for endpoint qwen-chat")
	defer display.done()
	for range 100 {
		display.update("Waiting for endpoint qwen-chat (NOT_READY, IN_PROGRESS)…")
	}
	assert.Empty(t, stderr.String())
}

// A wait's display writes lines on its own, and writes none once done returns.
func TestWaitDisplayStopsWithTheWait(t *testing.T) {
	original := modelProgressInterval
	modelProgressInterval = time.Millisecond
	t.Cleanup(func() { modelProgressInterval = original })

	var stderr bytes.Buffer
	ctx := cmdio.InContext(t.Context(), cmdio.NewTestIOWith(nil, io.Discard, &stderr, cmdio.TestOptions{}))
	display := newWaitDisplay(ctx, false, "Waiting for endpoint qwen-chat")
	time.Sleep(50 * time.Millisecond)
	display.done()
	written := stderr.String()
	require.NotEmpty(t, written)
	assert.Contains(t, written, "Waiting for endpoint qwen-chat, ")

	time.Sleep(20 * time.Millisecond)
	assert.Equal(t, written, stderr.String())
}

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
	assert.NoError(t, validateUCModelName("main.serving.defect-detector", "uc_model", servedVersionHint))
	for _, name := range []string{"", "qwen", "a.b", "a.b.c.d", "a.b/c.d", "a. b.c", "main.models.`qwen`", "main.models.qwen\n", "main.models.qwen\x01"} {
		assert.ErrorContains(t, validateUCModelName(name, "--uc-model", servedVersionHint), "--uc-model must be a Unity Catalog model name", name)
	}
}

// The server refuses '@' and ':' in a model's name, and a part longer than 255 UTF-16
// code units, for a name that is otherwise valid.
func TestValidateUCModelNameRefusesWhatTheServerRefuses(t *testing.T) {
	tests := []struct {
		name    string
		model   string
		pinHint string
		wantErr string
	}{
		{
			name:    "colon in the model, for serve",
			model:   "main.default.air_caj:3",
			pinHint: servedVersionHint,
			wantErr: `--uc-model can't have '@' or ':' in its model name, which Unity Catalog reserves: remove them, and to serve a version pin it with --model-version (or model_version) instead, got "main.default.air_caj:3"`,
		},
		{
			name:    "colon in the model, for register",
			model:   "main.default.air_caj:v1",
			wantErr: `--uc-model can't have '@' or ':' in its model name, which Unity Catalog reserves: remove them, got "main.default.air_caj:v1"`,
		},
		{
			name:    "at sign in the model",
			model:   "main.default.air@caj",
			pinHint: servedVersionHint,
			wantErr: `--uc-model can't have '@' or ':' in its model name, which Unity Catalog reserves: remove them, and to serve a version pin it with --model-version (or model_version) instead, got "main.default.air@caj"`,
		},
		{
			name:    "model too long",
			model:   "main.default." + strings.Repeat("m", 256),
			pinHint: servedVersionHint,
			wantErr: "--uc-model: the model name is too long for Unity Catalog, which allows 255 UTF-16 code units, got 256",
		},
		{
			name:    "catalog too long",
			model:   strings.Repeat("c", 256) + ".default.m",
			pinHint: servedVersionHint,
			wantErr: "--uc-model: the catalog name is too long for Unity Catalog, which allows 255 UTF-16 code units, got 256",
		},
		{
			name:    "schema too long",
			model:   "main." + strings.Repeat("s", 256) + ".m",
			pinHint: servedVersionHint,
			wantErr: "--uc-model: the schema name is too long for Unity Catalog, which allows 255 UTF-16 code units, got 256",
		},
		// Each U+1F642 is two UTF-16 code units, which the server counts, not one character.
		{
			name:    "model of 128 emoji is 256 units",
			model:   "main.default." + strings.Repeat("\U0001F642", 128),
			pinHint: servedVersionHint,
			wantErr: "--uc-model: the model name is too long for Unity Catalog, which allows 255 UTF-16 code units, got 256",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.EqualError(t, validateUCModelName(tt.model, "--uc-model", tt.pinHint), tt.wantErr)
		})
	}
	// The longest names the server takes, counted in UTF-16 code units.
	assert.NoError(t, validateUCModelName("main.default."+strings.Repeat("m", 255), "--uc-model", ""))
	assert.NoError(t, validateUCModelName("main.default."+strings.Repeat("é", 255), "--uc-model", ""))
	// 127 emoji and an "a" are 255 units, though 128 characters and 509 bytes.
	assert.NoError(t, validateUCModelName("main.default."+strings.Repeat("\U0001F642", 127)+"a", "--uc-model", ""))
}

// endpointNameProblems lists the create rules a name breaks, as the server states them.
func TestEndpointNameProblems(t *testing.T) {
	tests := []struct {
		name  string
		value string
		want  []string
	}{
		{
			name:  "valid",
			value: "air-caj",
		},
		{
			name:  "starts with a dash",
			value: "-air-caj",
			want:  []string{"it doesn't start with a letter or digit"},
		},
		{
			name:  "ends with a dash",
			value: "air-caj-",
			want:  []string{"it doesn't end with a letter or digit"},
		},
		{
			name:  "a slash",
			value: "a/b",
			want:  []string{"it has a character other than a letter, digit, '-' or '_'"},
		},
		{
			name:  "68 characters",
			value: "air-caj-" + strings.Repeat("x", 60),
			want:  []string{"it's longer than 63 characters"},
		},
		{
			name:  "reserved name in capitals",
			value: "NEW",
			want:  []string{`"new" is a reserved name`},
		},
		{
			name:  "databricks prefix and a trailing underscore",
			value: "databricks-x_",
			want:  []string{"it doesn't end with a letter or digit", "names that start with 'databricks-' are reserved for Databricks endpoints, in any capitalization"},
		},
		{
			name:  "the router name",
			value: "databricks-query-router",
		},
		{
			name:  "the router name in capitals",
			value: "Databricks-Query-Router",
			want:  []string{"names that start with 'databricks-' are reserved for Databricks endpoints, in any capitalization"},
		},
		{
			name:  "a name that only looks reserved",
			value: "news",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, endpointNameProblems(tt.value))
		})
	}
}

// The text and JSON dry runs note each create rule a name breaks, then say that the name
// works only for an endpoint that already exists.
func TestEndpointNameWarnings(t *testing.T) {
	assert.Nil(t, endpointNameWarnings("air-caj"))
	assert.Equal(t, []string{
		`Serving refuses endpoint name "-air-caj" when it creates an endpoint: it doesn't start with a letter or digit.`,
		`Endpoint name "-air-caj" works only if an endpoint with that name already exists.`,
	}, endpointNameWarnings("-air-caj"))
}

// The check before a request refuses only what a URL path can't carry: a name's path
// must not reach another API path.
func TestValidateEndpointNamePath(t *testing.T) {
	for _, name := range []string{"air-caj", "-air-caj", "new", "a_b-2"} {
		assert.NoError(t, validateEndpointNamePath(name), name)
	}
	for _, name := range []string{"a/b", "x/../../jobs", "air caj", "café", "a?b", "a#b"} {
		assert.EqualError(t, validateEndpointNamePath(name), fmt.Sprintf(`the endpoint name %q has a character other than a letter, digit, '-' or '_': set --endpoint-name or endpoint_name to another name`, name), name)
	}
}

// The server reserves "new" and the "databricks-" prefix when it creates an endpoint,
// in any capitalization. The router endpoint is left to the server, which refuses it
// by a feature flag.
func TestValidateNewEndpointName(t *testing.T) {
	for _, name := range []string{"air-caj", "news", "databricks", "my-databricks-endpoint", "endpoint-on-databricks", "databricks-query-router"} {
		assert.NoError(t, validateNewEndpointName(name), name)
	}
	tests := []struct {
		name    string
		value   string
		wantErr string
	}{
		{
			name:    "reserved name",
			value:   "new",
			wantErr: `can't create an endpoint named "new": "new" is a reserved name; choose another name with --endpoint-name or endpoint_name`,
		},
		{
			name:    "reserved name in capitals",
			value:   "NEW",
			wantErr: `can't create an endpoint named "NEW": "new" is a reserved name; choose another name with --endpoint-name or endpoint_name`,
		},
		{
			name:    "databricks prefix",
			value:   "databricks-llama2",
			wantErr: `can't create an endpoint named "databricks-llama2": names that start with 'databricks-' are reserved for Databricks endpoints, in any capitalization; choose another name with --endpoint-name or endpoint_name`,
		},
		{
			name:    "starts with a dash",
			value:   "-air-caj",
			wantErr: `can't create an endpoint named "-air-caj": it doesn't start with a letter or digit; choose another name with --endpoint-name or endpoint_name`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.EqualError(t, validateNewEndpointName(tt.value), tt.wantErr)
		})
	}
}

// TestFlagErrorWithoutOutputFlag checks that a model command without the output flag, which
// only a root command defines, reports a flag error in root's text instead of failing.
func TestFlagErrorWithoutOutputFlag(t *testing.T) {
	parent := &cobra.Command{Use: "databricks", SilenceErrors: true, SilenceUsage: true}
	parent.AddCommand(newServeCommand())
	parent.SetArgs([]string{"serve", "--replicas", "2"})
	err := parent.Execute()
	require.ErrorContains(t, err, "unknown flag: --replicas")
}

// TestFlagErrorWithoutParent checks that a model command run alone reports a flag error as
// cobra does, with no usage.
func TestFlagErrorWithoutParent(t *testing.T) {
	cmd := newServeCommand()
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true
	cmd.SetArgs([]string{"--replicas", "2"})
	require.EqualError(t, cmd.Execute(), "unknown flag: --replicas")
}
