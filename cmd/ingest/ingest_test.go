package ingest

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/internal/testutil"
	"github.com/databricks/cli/libs/cmdctx"
	zb "github.com/databricks/cli/libs/zerobus"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestRawHTTPClientUsesProfileTransport(t *testing.T) {
	for seconds, want := range map[int]time.Duration{
		// Unset uses the SDK default.
		0:  60 * time.Second,
		30: 30 * time.Second,
	} {
		var seen *http.Request
		cfg := &config.Config{
			HTTPTimeoutSeconds: seconds,
			HTTPTransport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				seen = r
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"access_token":"tok"}`))}, nil
			}),
		}
		hc := rawHTTPClient(cfg)
		assert.Equal(t, want, hc.Timeout)

		s := &zb.TokenSource{Host: "https://ws.test", WorkspaceID: "1", Table: "c.s.t", Creds: zb.Credentials{ClientID: "id", ClientSecret: "secret"}, HTTPClient: hc}
		_, err := s.Token(t.Context())
		require.NoError(t, err)
		require.NotNil(t, seen)
		assert.Equal(t, "https://ws.test/oidc/v1/token", seen.URL.String())
		// The authenticated workspace client would add a bearer token; the mint must not.
		assert.Equal(t, "Basic "+base64.StdEncoding.EncodeToString([]byte("id:secret")), seen.Header.Get("Authorization"))
	}
}

func TestRawHTTPClientSkipVerifyWithoutTransport(t *testing.T) {
	hc := rawHTTPClient(&config.Config{InsecureSkipVerify: true})
	transport, ok := hc.Transport.(*http.Transport)
	require.True(t, ok)
	require.NotNil(t, transport.TLSClientConfig)
	assert.True(t, transport.TLSClientConfig.InsecureSkipVerify)
}

func TestRunWorkspaceIDFlagMustMatchConfiguredID(t *testing.T) {
	for _, tc := range []struct {
		name    string
		profile string
		want    string
	}{
		{
			name:    "workspace_id in the profile",
			profile: "[P]\nworkspace_id = 42\n",
			want:    "does not match the workspace ID 42 from profile key workspace_id. Remove --workspace-id, or use a profile for workspace 1",
		},
		{
			name:    "workspace ID set by the SDK",
			profile: "[P]\nhost = https://ws.test\n",
			want:    "does not match the workspace ID 42 from the workspace configuration. Remove --workspace-id, or use a profile for workspace 1",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "databrickscfg")
			require.NoError(t, os.WriteFile(path, []byte(tc.profile), 0o600))
			cmd := newRunCommand(t, "[]")
			cfg := cmdctx.WorkspaceClient(cmd.Context()).Config
			cfg.Profile, cfg.ConfigFile, cfg.WorkspaceID = "P", path, "42"
			require.NoError(t, cmd.Flags().Set("workspace-id", "1"))
			err := run(cmd, []string{"main.default.events"}, "", "[]", "", "1", "", "")
			exitErr, ok := errors.AsType[*zb.ExitError](err)
			require.True(t, ok, "%v", err)
			assert.Equal(t, zb.ExitConfig, exitErr.Code)
			assert.ErrorContains(t, err, tc.want)
		})
	}
}

func TestRunSkipsOtherWorkspaceGuardWithoutWorkspaceID(t *testing.T) {
	// A profile without workspace_id gets the ID from the host at authentication
	// time, so the other-workspace guard only applies when the ID is known. With
	// no ID the run must reach the input read and fail there with exit 15. The
	// upper-case scheme also proves that the https check ignores case.
	err := run(newRunCommand(t, "[]"), []string{"main.default.events"}, "", "[]", "HTTPS://1234.zerobus.us-west-2.cloud.databricks.test", "", "", "")
	exitErr, ok := errors.AsType[*zb.ExitError](err)
	require.True(t, ok, "%v", err)
	assert.Equal(t, 15, exitErr.Code)
	assert.ErrorContains(t, err, "no records to ingest")
}

func TestRunPassesFlagPartsToBuild(t *testing.T) {
	endpoint := "https://1.zerobus.us-west-2.cloud.databricks.test"
	// The endpoint that resolveEndpoint returns for the three flag parts.
	builtEndpoint := zb.BuiltEndpoint{
		Endpoint:          endpoint,
		WorkspaceID:       "1",
		WorkspaceIDSource: zb.FlagWorkspaceID,
		Cloud:             "aws",
		CloudSource:       zb.FlagCloud,
		Region:            "us-west-2",
		RegionSource:      zb.FlagRegion,
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /oidc/v1/token", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, `{"access_token":"tok"}`)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	// Cleared after the server listens: on Windows, opening the first socket needs SystemRoot.
	testutil.CleanupEnvironment(t)
	t.Setenv("DATABRICKS_CLI_DISABLE_TELEMETRY", "1")
	path := filepath.Join(t.TempDir(), "databrickscfg")
	require.NoError(t, os.WriteFile(path, fmt.Appendf(nil, "[P]\nhost = %s\nclient_id = id\nclient_secret = secret\n", srv.URL), 0o600))
	t.Setenv("DATABRICKS_CONFIG_FILE", path)

	originalResolve := resolveEndpoint
	t.Cleanup(func() { resolveEndpoint = originalResolve })
	originalUnary := ingestUnary
	t.Cleanup(func() { ingestUnary = originalUnary })
	var gotParts zb.BuiltEndpoint
	resolveEndpoint = func(_ context.Context, _ *databricks.WorkspaceClient, _ *http.Client, parts zb.BuiltEndpoint) (zb.BuiltEndpoint, error) {
		gotParts = parts
		return builtEndpoint, nil
	}
	called := false
	ingestUnary = func(_ context.Context, gotEndpoint, _ string, _ *zb.TokenSource, _ []json.RawMessage) (int, error) {
		called = true
		assert.Equal(t, endpoint, gotEndpoint)
		return 1, nil
	}
	var out bytes.Buffer
	cli := root.NewTree(t.Context())
	cli.Add(Spec)
	cli.AddGroups(cobra.Group{ID: GroupID, Title: "Ingestion"})
	cli.SetOut(&out)
	cli.SetErr(io.Discard)
	err := cli.Execute(t.Context(), []string{"ingest", "main.default.events", "--profile", "P", "--json", `{"id":1}`, "--workspace-id", "1", "--region", "us-west-2", "--cloud", "aws", "-o", "json"})
	require.True(t, called, "%v", err)
	require.NoError(t, err)
	assert.Equal(t, zb.BuiltEndpoint{
		WorkspaceID:       "1",
		WorkspaceIDSource: zb.FlagWorkspaceID,
		Region:            "us-west-2",
		RegionSource:      zb.FlagRegion,
		Cloud:             "aws",
		CloudSource:       zb.FlagCloud,
	}, gotParts)
	var result map[string]any
	require.NoError(t, json.Unmarshal(out.Bytes(), &result))
	assert.Equal(t, endpoint, result["endpoint"])
	assert.Equal(t, "built, workspace ID from --workspace-id, cloud from --cloud, region from --region", result["endpoint_source"])
}

func TestRunRefusesInvalidConfiguredWorkspaceID(t *testing.T) {
	for _, tc := range []struct {
		name    string
		profile string
		want    string
	}{
		{
			name:    "workspace_id in the profile",
			profile: "[P]\nworkspace_id = abc\n",
			want:    "profile key workspace_id",
		},
		{
			name:    "workspace ID set by the SDK",
			profile: "[P]\nhost = https://ws.test\n",
			want:    zb.WorkspaceIDFromConfig,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "databrickscfg")
			require.NoError(t, os.WriteFile(path, []byte(tc.profile), 0o600))
			cmd := newRunCommand(t, "[]")
			cfg := cmdctx.WorkspaceClient(cmd.Context()).Config
			cfg.Profile, cfg.ConfigFile, cfg.WorkspaceID = "P", path, "abc"
			err := run(cmd, []string{"main.default.events"}, "", "[]", "", "", "", "")
			exitErr, ok := errors.AsType[*zb.ExitError](err)
			require.True(t, ok, "%v", err)
			assert.Equal(t, zb.ExitConfig, exitErr.Code)
			assert.ErrorContains(t, err, tc.want)
		})
	}
}

func TestRunWorkspaceIDFlagMatchingConfiguredIDPasses(t *testing.T) {
	originalResolve := resolveEndpoint
	t.Cleanup(func() { resolveEndpoint = originalResolve })
	resolveEndpoint = func(_ context.Context, _ *databricks.WorkspaceClient, _ *http.Client, _ zb.BuiltEndpoint) (zb.BuiltEndpoint, error) {
		return zb.BuiltEndpoint{Endpoint: "https://42.zerobus.us-west-2.cloud.databricks.test"}, nil
	}
	path := filepath.Join(t.TempDir(), "databrickscfg")
	require.NoError(t, os.WriteFile(path, []byte("[P]\nworkspace_id = 42\n"), 0o600))
	cmd := newRunCommand(t, "[]")
	cfg := cmdctx.WorkspaceClient(cmd.Context()).Config
	cfg.Profile, cfg.ConfigFile, cfg.WorkspaceID = "P", path, "42"
	require.NoError(t, cmd.Flags().Set("workspace-id", "42"))
	// The matching flag passes the workspace guard, so the run reaches the input
	// read and fails there with exit 15.
	err := run(cmd, []string{"main.default.events"}, "", "[]", "", "42", "", "")
	exitErr, ok := errors.AsType[*zb.ExitError](err)
	require.True(t, ok, "%v", err)
	assert.Equal(t, 15, exitErr.Code)
	assert.ErrorContains(t, err, "no records to ingest")
}

type failingOutput struct{ err error }

func (w failingOutput) Write([]byte) (int, error) { return 0, w.err }

func TestRunIngestResult(t *testing.T) {
	endpoint := "https://1.zerobus.us-west-2.cloud.databricks.test"
	// The endpoint that resolveEndpoint returns when the profile gives workspace_id and zerobus_region.
	builtEndpoint := zb.BuiltEndpoint{
		Endpoint:          endpoint,
		WorkspaceID:       "1",
		WorkspaceIDSource: zb.ProfileKeySource(zb.ProfileKeyWorkspaceID),
		Cloud:             "aws",
		CloudSource:       "the workspace's public /.well-known/databricks-config",
		Region:            "us-west-2",
		RegionSource:      "profile key " + zb.ProfileKeyRegion,
	}
	printErr := errors.New("output closed")
	mux := http.NewServeMux()
	mux.HandleFunc("POST /oidc/v1/token", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, `{"access_token":"tok"}`)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	// Cleared after the server listens: on Windows, opening the first socket needs SystemRoot.
	testutil.CleanupEnvironment(t)
	t.Setenv("DATABRICKS_CLI_DISABLE_TELEMETRY", "1")
	path := filepath.Join(t.TempDir(), "databrickscfg")
	require.NoError(t, os.WriteFile(path, fmt.Appendf(nil, "[P]\nhost = %s\nworkspace_id = 1\nclient_id = id\nclient_secret = secret\nzerobus_region = us-west-2\n", srv.URL), 0o600))
	t.Setenv("DATABRICKS_CONFIG_FILE", path)
	for name, tc := range map[string]struct {
		writeErr error
		exitCode int
		hint     bool
		// The endpoint is built from zerobus_region, not given with --endpoint.
		built    bool
		json     bool
		printErr bool
	}{
		"not found passes through without a hint": {
			writeErr: zb.WithExit(14, status.Error(codes.NotFound, "missing table")),
			exitCode: 14,
		},
		"unavailable endpoint gets a hint": {
			writeErr: zb.WithExit(17, status.Error(codes.Unavailable, "unavailable")),
			exitCode: 17,
			hint:     true,
		},
		"token error gets no endpoint hint": {
			writeErr: zb.WithExit(17, &zb.TokenError{StatusCode: 503}),
			exitCode: 17,
		},
		"unavailable built endpoint gets the built hint": {
			writeErr: zb.WithExit(17, status.Error(codes.Unavailable, "unavailable")),
			exitCode: 17,
			hint:     true,
			built:    true,
		},
		"not found from a built endpoint gets no hint": {
			writeErr: zb.WithExit(14, status.Error(codes.NotFound, "missing table")),
			exitCode: 14,
			built:    true,
		},
		"token error from a built endpoint gets no hint": {
			writeErr: zb.WithExit(17, &zb.TokenError{StatusCode: 503}),
			exitCode: 17,
			built:    true,
		},
		"text success": {},
		"text success from a built endpoint": {
			built: true,
		},
		"JSON success": {
			json: true,
		},
		"JSON success from a built endpoint": {
			json:  true,
			built: true,
		},
		"printing fails after the write": {
			exitCode: 1,
			printErr: true,
		},
	} {
		t.Run(name, func(t *testing.T) {
			original := ingestUnary
			t.Cleanup(func() { ingestUnary = original })
			originalResolve := resolveEndpoint
			t.Cleanup(func() { resolveEndpoint = originalResolve })
			resolved := false
			resolveEndpoint = func(_ context.Context, _ *databricks.WorkspaceClient, _ *http.Client, parts zb.BuiltEndpoint) (zb.BuiltEndpoint, error) {
				resolved = true
				assert.Equal(t, zb.BuiltEndpoint{
					WorkspaceID:       "1",
					WorkspaceIDSource: "profile key workspace_id",
					Region:            "us-west-2",
					RegionSource:      "profile key zerobus_region",
				}, parts)
				return builtEndpoint, nil
			}
			called := false
			ingestUnary = func(ctx context.Context, gotEndpoint, host string, tokens *zb.TokenSource, rows []json.RawMessage) (int, error) {
				called = true
				assert.Equal(t, endpoint, gotEndpoint)
				assert.Equal(t, srv.URL, host)
				assert.Equal(t, "main.default.events", tokens.Table)
				token, err := tokens.Token(ctx)
				require.NoError(t, err)
				assert.Equal(t, "tok", token)
				assert.Equal(t, []json.RawMessage{json.RawMessage(`{"id":1}`)}, rows)
				return 1, tc.writeErr
			}
			var out bytes.Buffer
			cli := root.NewTree(t.Context())
			cli.Add(Spec)
			cli.AddGroups(cobra.Group{ID: GroupID, Title: "Ingestion"})
			cli.SetOut(&out)
			cli.SetErr(io.Discard)
			if tc.printErr {
				cli.SetOut(failingOutput{err: printErr})
			}
			args := []string{"ingest", "main.default.events", "--profile", "P", "--json", `{"id":1}`}
			if !tc.built {
				args = append(args, "--endpoint", endpoint)
			}
			if tc.json {
				args = append(args, "-o", "json")
			}
			err := cli.Execute(t.Context(), args)
			require.True(t, called, "%v", err)
			assert.Equal(t, tc.built, resolved)
			assert.Equal(t, tc.exitCode, root.ExitStatus(err))
			endpointSource := "--endpoint"
			if tc.built {
				endpointSource = fmt.Sprintf("built, workspace ID from %s, cloud from %s, region from %s", builtEndpoint.WorkspaceIDSource, builtEndpoint.CloudSource, builtEndpoint.RegionSource)
			}
			if tc.writeErr != nil {
				assert.ErrorIs(t, err, tc.writeErr)
				switch {
				case tc.hint && tc.built:
					assert.ErrorContains(t, err, zb.BuiltEndpointHint(builtEndpoint))
				case tc.hint:
					assert.ErrorContains(t, err, "Check the Zerobus endpoint "+endpoint+" (from --endpoint). "+zb.EndpointFormatHint())
				default:
					assert.EqualError(t, err, tc.writeErr.Error())
				}
			} else if tc.printErr {
				assert.ErrorIs(t, err, printErr)
				assert.ErrorContains(t, err, "records were written")
			} else {
				require.NoError(t, err)
				if tc.json {
					var result map[string]any
					require.NoError(t, json.Unmarshal(out.Bytes(), &result))
					ms, ok := result["ingest_ms"].(float64)
					require.True(t, ok)
					assert.GreaterOrEqual(t, ms, float64(0))
					delete(result, "ingest_ms")
					assert.Equal(t, map[string]any{"table": "main.default.events", "records": float64(1), "bytes": float64(10), "batches": float64(1), "credentials_source": "profile P", "endpoint": endpoint, "endpoint_source": endpointSource}, result)
				} else {
					assert.Regexp(t, `^Ingested 1 records \(10 bytes\) into main\.default\.events in 1 unary batch\(es\) in [0-9]+ ms \(credentials: profile P\)\.\nEndpoint: `+regexp.QuoteMeta(endpoint)+` \(`+regexp.QuoteMeta(endpointSource)+`\)\.\n$`, out.String())
				}
			}
		})
	}
}

func TestEndpointSettingsPrecedence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "databrickscfg")
	profile := "[P]\nworkspace_id = 42\nzerobus_endpoint = https://42.zerobus.us-west-2.cloud.databricks.test\nzerobus_region = us-west-2\nzerobus_cloud = azure\n" +
		"\n[Q]\nworkspace_id = 42\nzerobus_region = us-west-2\nzerobus_cloud = azure\n"
	require.NoError(t, os.WriteFile(path, []byte(profile), 0o600))
	cfg := &config.Config{Profile: "P", ConfigFile: path, WorkspaceID: "42"}

	for _, tc := range []struct {
		name        string
		profile     string
		endpoint    string
		workspaceID string
		region      string
		cloud       string
		want        endpointParts
	}{
		{
			name:        "part flags override profile values and endpoint",
			workspaceID: "99",
			cloud:       "AWS",
			want: endpointParts{
				workspaceID:       "99",
				workspaceIDSource: zb.FlagWorkspaceID,
				region:            "us-west-2",
				regionSource:      "profile key " + zb.ProfileKeyRegion,
				cloud:             "AWS",
				cloudSource:       zb.FlagCloud,
			},
		},
		{
			name:        "the workspace ID flag overrides the profile endpoint",
			workspaceID: "99",
			want: endpointParts{
				workspaceID:       "99",
				workspaceIDSource: zb.FlagWorkspaceID,
				region:            "us-west-2",
				regionSource:      "profile key " + zb.ProfileKeyRegion,
				cloud:             "azure",
				cloudSource:       "profile key " + zb.ProfileKeyCloud,
			},
		},
		{
			name:  "the cloud flag overrides the profile endpoint",
			cloud: "gcp",
			want: endpointParts{
				workspaceID:       "42",
				workspaceIDSource: "profile key " + zb.ProfileKeyWorkspaceID,
				region:            "us-west-2",
				regionSource:      "profile key " + zb.ProfileKeyRegion,
				cloud:             "gcp",
				cloudSource:       zb.FlagCloud,
			},
		},
		{
			name: "profile endpoint ignores profile parts",
			want: endpointParts{
				endpoint:       "https://42.zerobus.us-west-2.cloud.databricks.test",
				endpointSource: "profile key " + zb.ProfileKeyEndpoint,
			},
		},
		{
			name:    "all parts from the profile keys",
			profile: "Q",
			want: endpointParts{
				workspaceID:       "42",
				workspaceIDSource: "profile key " + zb.ProfileKeyWorkspaceID,
				region:            "us-west-2",
				regionSource:      "profile key " + zb.ProfileKeyRegion,
				cloud:             "azure",
				cloudSource:       "profile key " + zb.ProfileKeyCloud,
			},
		},
		{
			name:   "region flag overrides profile endpoint",
			region: "us-east-1",
			want: endpointParts{
				workspaceID:       "42",
				workspaceIDSource: zb.ProfileKeySource(zb.ProfileKeyWorkspaceID),
				region:            "us-east-1",
				regionSource:      zb.FlagRegion,
				cloud:             "azure",
				cloudSource:       "profile key " + zb.ProfileKeyCloud,
			},
		},
		{
			name:     "endpoint flag ignores profile parts",
			endpoint: "https://1.zerobus.us-west-2.cloud.databricks.test",
			want: endpointParts{
				endpoint:       "https://1.zerobus.us-west-2.cloud.databricks.test",
				endpointSource: zb.FlagEndpoint,
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := cfg
			if tc.profile != "" {
				c = &config.Config{Profile: tc.profile, ConfigFile: path, WorkspaceID: "42"}
			}
			got := endpointSettings(t.Context(), c, tc.endpoint, tc.workspaceID, tc.region, tc.cloud)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestEndpointSettingsWorkspaceIDSource(t *testing.T) {
	for _, tc := range []struct {
		name    string
		profile string
		want    string
	}{
		{
			name:    "workspace_id in the profile file",
			profile: "[P]\nworkspace_id = 42\n",
			want:    "profile key workspace_id",
		},
		{
			name:    "workspace ID set by the SDK, not in the profile file",
			profile: "[P]\nhost = https://ws.test\n",
			want:    zb.WorkspaceIDFromConfig,
		},
		{
			name:    "workspace_id in the file differs from the configuration",
			profile: "[P]\nworkspace_id = 7\n",
			want:    zb.WorkspaceIDFromConfig,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "databrickscfg")
			require.NoError(t, os.WriteFile(path, []byte(tc.profile), 0o600))
			cfg := &config.Config{Profile: "P", ConfigFile: path, WorkspaceID: "42"}
			got := endpointSettings(t.Context(), cfg, "", "", "", "")
			assert.Equal(t, "42", got.workspaceID)
			assert.Equal(t, tc.want, got.workspaceIDSource)
		})
	}
}

func TestResolveClientSetsConfigUsed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "databrickscfg")
	require.NoError(t, os.WriteFile(path, []byte("[P]\nhost = https://ws.test\ntoken = x\n"), 0o600))
	t.Setenv("DATABRICKS_CONFIG_FILE", path)

	cmd := &cobra.Command{Use: "ingest"}
	cmd.Flags().String("profile", "", "")
	require.NoError(t, cmd.Flags().Set("profile", "P"))
	cmd.SetContext(t.Context())

	require.NoError(t, resolveClient(cmd))
	// The root error path and telemetry read the config from the context; without it they lose the profile and host.
	assert.Equal(t, "P", cmdctx.ConfigUsed(cmd.Context()).Profile)
	assert.Equal(t, "https://ws.test", cmdctx.WorkspaceClient(cmd.Context()).Config.Host)
}

func TestResolveClientDefaultsM2MProfileToOAuthM2M(t *testing.T) {
	path := filepath.Join(t.TempDir(), "databrickscfg")
	require.NoError(t, os.WriteFile(path, []byte("[P]\nhost = https://ws.test\nclient_id = id\nclient_secret = secret\n[M]\nhost = https://ws.test\nclient_id = id\nclient_secret = secret\nauth_type = databricks-cli\n[T]\nhost = https://ws.test\ntoken = x\n"), 0o600))
	t.Setenv("DATABRICKS_CONFIG_FILE", path)

	for profile, want := range map[string]string{"P": "oauth-m2m", "M": "databricks-cli", "T": "pat"} {
		cmd := &cobra.Command{Use: "ingest"}
		cmd.Flags().String("profile", "", "")
		require.NoError(t, cmd.Flags().Set("profile", profile))
		cmd.SetContext(t.Context())

		// ws.test doesn't resolve, so no error here also shows that setup
		// doesn't authenticate: a wrong secret fails only at the first request.
		require.NoError(t, resolveClient(cmd))
		assert.Equal(t, want, cmdctx.WorkspaceClient(cmd.Context()).Config.AuthType, profile)
	}
}

// TestResolveClientKeepsTypedTokenErrors runs a real lookup with the client of
// a profile without auth_type. The lookups map these sentinels to exit 12 and
// 17 (libs/zerobus TestResolveBuiltEndpointTokenOutcomes); the SDK's default
// auth chain would hide them.
func TestResolveClientKeepsTypedTokenErrors(t *testing.T) {
	for _, tc := range []struct {
		name        string
		tokenStatus int
		tokenBody   string
		want        error
	}{
		{
			name:        "rejected secret",
			tokenStatus: http.StatusUnauthorized,
			tokenBody:   `{"error":"invalid_client"}`,
			want:        apierr.ErrUnauthenticated,
		},
		{
			name:        "token endpoint unavailable",
			tokenStatus: http.StatusServiceUnavailable,
			want:        apierr.ErrTemporarilyUnavailable,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var srv *httptest.Server
			mux := http.NewServeMux()
			mux.HandleFunc("GET /oidc/.well-known/oauth-authorization-server", func(w http.ResponseWriter, _ *http.Request) {
				_, _ = fmt.Fprintf(w, `{"authorization_endpoint":%q,"token_endpoint":%q}`, srv.URL+"/oidc/v1/authorize", srv.URL+"/oidc/v1/token")
			})
			mux.HandleFunc("POST /oidc/v1/token", func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.tokenStatus)
				_, _ = io.WriteString(w, tc.tokenBody)
			})
			srv = httptest.NewServer(mux)
			t.Cleanup(srv.Close)

			path := filepath.Join(t.TempDir(), "databrickscfg")
			require.NoError(t, os.WriteFile(path, []byte("[P]\nhost = "+srv.URL+"\nclient_id = id\nclient_secret = secret\n"), 0o600))
			t.Setenv("DATABRICKS_CONFIG_FILE", path)
			cmd := &cobra.Command{Use: "ingest"}
			cmd.Flags().String("profile", "", "")
			require.NoError(t, cmd.Flags().Set("profile", "P"))
			cmd.SetContext(t.Context())
			require.NoError(t, resolveClient(cmd))

			_, err := cmdctx.WorkspaceClient(cmd.Context()).CurrentWorkspaceID(cmd.Context())
			assert.ErrorIs(t, err, tc.want)
		})
	}
}

// newRunCommand returns an ingest command with a service principal client and
// the records set as --json.
func newRunCommand(t *testing.T, records string) *cobra.Command {
	w := &databricks.WorkspaceClient{Config: &config.Config{
		Host:         "https://ws.test",
		ClientID:     "id",
		ClientSecret: "secret",
	}}
	cmd := &cobra.Command{Use: "ingest"}
	Spec.Build(t.Context(), cmd)
	require.NoError(t, cmd.Flags().Set("json", records))
	cmd.SetContext(cmdctx.SetWorkspaceClient(t.Context(), w))
	return cmd
}
