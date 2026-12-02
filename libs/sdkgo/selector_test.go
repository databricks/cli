package sdkgo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"testing"

	"github.com/databricks/cli/libs/env"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/databricks/databricks-sdk-go/config/credentials"
	"github.com/databricks/sdk-go/core/apierr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUseModular(t *testing.T) {
	testCases := []struct {
		name     string
		value    string
		group    string
		defaults map[string]bool
		want     bool
		wantLog  string
		wantErr  string
	}{
		{
			name:    "unset",
			group:   "jobs",
			want:    false,
			wantLog: "Using the legacy Go SDK for jobs commands",
		},
		{
			name:     "unset uses the default table",
			group:    "jobs",
			defaults: map[string]bool{"jobs": true},
			want:     true,
			wantLog:  "Using the modular Go SDK for jobs commands",
		},
		{
			name:     "unset for a group not in the default table",
			group:    "clusters",
			defaults: map[string]bool{"jobs": true},
			want:     false,
			wantLog:  "Using the legacy Go SDK for clusters commands",
		},
		{
			name:     "legacy overrides the default table",
			value:    "legacy",
			group:    "jobs",
			defaults: map[string]bool{"jobs": true},
			want:     false,
			wantLog:  "Using the legacy Go SDK for jobs commands",
		},
		{
			name:    "modular",
			value:   "modular",
			group:   "clusters",
			want:    true,
			wantLog: "Using the modular Go SDK for clusters commands",
		},
		{
			name:    "invalid value",
			value:   "new",
			group:   "jobs",
			wantErr: `invalid value "new" for DATABRICKS_CLI_GO_SDK: valid values are "legacy" and "modular", or unset for the default of each command`,
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			ctx, logs := captureLogs(env.Set(t.Context(), EnvVar, tc.value))
			got, err := useModular(ctx, tc.group, tc.defaults)
			if tc.wantErr != "" {
				assert.EqualError(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
			assert.Contains(t, logs.String(), tc.wantLog)
		})
	}
}

func TestUseModularUsesDefaultTable(t *testing.T) {
	ctx := env.Set(t.Context(), EnvVar, "")
	groups := slices.Collect(maps.Keys(modularByDefault))
	for _, group := range append(groups, "not-a-group") {
		got, err := UseModular(ctx, group)
		require.NoError(t, err)
		assert.Equal(t, modularByDefault[group], got, group)
	}
}

func TestWithLegacyHint(t *testing.T) {
	var syntaxErr *json.SyntaxError
	decodeErr := json.Unmarshal([]byte("not json"), &struct{}{})
	require.ErrorAs(t, decodeErr, &syntaxErr)
	apiErr := apierr.FromHTTPError(http.StatusNotFound, http.Header{}, []byte(`{"error_code": "NOT_FOUND", "message": "no such file"}`))
	urlErr := &url.Error{Op: "Post", URL: "https://example.test", Err: errors.New("connection refused")}

	testCases := []struct {
		name string
		err  error
		want error
	}{
		{
			name: "no error",
		},
		{
			name: "API error",
			err:  apiErr,
			want: apiErr,
		},
		{
			name: "wrapped API error",
			err:  fmt.Errorf("create: %w", apiErr),
			want: fmt.Errorf("create: %w", apiErr),
		},
		{
			name: "failed request",
			err:  urlErr,
			want: urlErr,
		},
		{
			name: "cancellation",
			err:  context.Canceled,
			want: context.Canceled,
		},
		{
			name: "credentials error",
			err:  credentialsError{err: errors.New("refresh token is invalid")},
			want: credentialsError{err: errors.New("refresh token is invalid")},
		},
		{
			name: "decoding error",
			err:  decodeErr,
			want: modularError{err: decodeErr},
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, WithLegacyHint(tc.err))
		})
	}
}

func TestWithLegacyHintOnUndecodableResponse(t *testing.T) {
	server := newTestServer(t)
	_, c := clients(t, server, &databricks.Config{})

	var err error
	server.record(func() { err = createModular(t.Context(), c) }, respond(http.StatusOK, nil, "not json"))

	var syntaxErr *json.SyntaxError
	err = WithLegacyHint(err)
	assert.ErrorAs(t, err, &syntaxErr)
	assert.ErrorContains(t, err, "\n\nSet DATABRICKS_CLI_GO_SDK=legacy to use the previous Go SDK, and report the issue at https://github.com/databricks/cli/issues.")
}

// failingCredentials is a classic credentials strategy that fails, as an expired login does.
type failingCredentials struct {
	err error
}

func (c failingCredentials) Name() string {
	return "failing"
}

func (c failingCredentials) Configure(context.Context, *config.Config) (credentials.CredentialsProvider, error) {
	return nil, c.err
}

func TestWithLegacyHintKeepsLoginErrors(t *testing.T) {
	server := newTestServer(t)
	errLogin := errors.New("refresh token is invalid")
	cfg := &config.Config{Host: server.URL, Credentials: failingCredentials{err: errLogin}}

	_, err := configCredentials{cfg: cfg}.AuthHeaders(t.Context())
	require.ErrorIs(t, err, errLogin)
	assert.Equal(t, err, WithLegacyHint(err))
}
