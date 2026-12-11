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

func TestRunSkipsOtherWorkspaceGuardWithoutWorkspaceID(t *testing.T) {
	// A profile without workspace_id gets the ID from the host at authentication
	// time, so the other-workspace guard only applies when the ID is known. With
	// no ID the run must reach the input read and fail there with exit 15. The
	// upper-case scheme also proves that the https check ignores case.
	err := run(newRunCommand(t, "[]"), []string{"main.default.events"}, "", "[]", "HTTPS://1234.zerobus.us-west-2.cloud.databricks.test", "")
	exitErr, ok := errors.AsType[*zb.ExitError](err)
	require.True(t, ok, "%v", err)
	assert.Equal(t, 15, exitErr.Code)
	assert.ErrorContains(t, err, "no records to ingest")
}

type failingOutput struct{ err error }

func (w failingOutput) Write([]byte) (int, error) { return 0, w.err }

func TestRunIngestResult(t *testing.T) {
	endpoint := "https://1.zerobus.us-west-2.cloud.databricks.test"
	// The endpoint that resolveEndpoint returns when the profile gives zerobus_region.
	builtEndpoint := zb.BuiltEndpoint{Endpoint: endpoint, WorkspaceID: "1", Cloud: "aws", Region: "us-west-2", RegionSource: "profile key " + zb.ProfileKeyRegion}
	printErr := errors.New("output closed")
	mux := http.NewServeMux()
	mux.HandleFunc("POST /oidc/v1/token", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, `{"access_token":"tok"}`)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	// Cleared after the server listens: on Windows, opening the first socket needs SystemRoot.
	testutil.CleanupEnvironment(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("DATABRICKS_AUTH_STORAGE", "plaintext")
	t.Setenv("DATABRICKS_CLI_DISABLE_TELEMETRY", "1")
	path := filepath.Join(home, "databrickscfg")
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
			resolveEndpoint = func(_ context.Context, _ *databricks.WorkspaceClient, _ *http.Client, region, regionSource string) (zb.BuiltEndpoint, error) {
				resolved = true
				assert.Equal(t, "us-west-2", region)
				assert.Equal(t, "profile key zerobus_region", regionSource)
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
				endpointSource = "built, region from " + builtEndpoint.RegionSource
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
					assert.Equal(t, map[string]any{"table": "main.default.events", "records": float64(1), "bytes": float64(10), "batches": float64(1), "credentials_source": "profile P", "token_cached": false, "endpoint": endpoint, "endpoint_source": endpointSource}, result)
				} else {
					assert.Regexp(t, `^Ingested 1 records \(10 bytes\) into main\.default\.events in 1 unary batch\(es\) in [0-9]+ ms \(credentials: profile P, new token\)\.\nEndpoint: `+regexp.QuoteMeta(endpoint)+` \(--endpoint\)\.\n$`, out.String())
				}
			}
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

// setIngestProfile sets HOME to a temp dir with an M2M profile and a plaintext token cache, and returns the home dir and the mint count.
func setIngestProfile(t *testing.T) (string, *int) {
	t.Helper()
	mints := 0
	mux := http.NewServeMux()
	mux.HandleFunc("POST /oidc/v1/token", func(w http.ResponseWriter, _ *http.Request) {
		mints++
		_, _ = fmt.Fprintf(w, `{"access_token":"private-token-%d","expires_in":3600}`, mints)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	testutil.CleanupEnvironment(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("DATABRICKS_CLI_DISABLE_TELEMETRY", "1")
	// The default storage mode uses the OS keyring; tests never touch it.
	t.Setenv("DATABRICKS_AUTH_STORAGE", "plaintext")
	path := filepath.Join(home, "databrickscfg")
	t.Setenv("DATABRICKS_CONFIG_FILE", path)
	require.NoError(t, os.WriteFile(path, fmt.Appendf(nil, "[P]\nhost = %s\nworkspace_id = 1\nclient_id = id\nclient_secret = secret\n", srv.URL), 0o600))
	return home, &mints
}

// runIngest runs the ingest command for one record and returns its output streams.
func runIngest(t *testing.T, extra ...string) (string, string, error) {
	t.Helper()
	var out, stderr bytes.Buffer
	cli := root.NewTree(t.Context())
	cli.Add(Spec)
	cli.AddGroups(cobra.Group{ID: GroupID, Title: "Ingestion"})
	cli.SetOut(&out)
	cli.SetErr(&stderr)
	args := append([]string{"ingest", "main.default.events", "--profile", "P", "--json", `{"id":1}`, "--endpoint", "https://1.zerobus.us-west-2.cloud.databricks.test"}, extra...)
	err := cli.Execute(t.Context(), args)
	return out.String(), stderr.String(), err
}

func TestRunIngestCachesToken(t *testing.T) {
	_, mints := setIngestProfile(t)
	reject := false
	// The fake ingestUnary asserts on the running subtest, not on the parent test.
	var subtest *testing.T
	var got string
	original := ingestUnary
	t.Cleanup(func() { ingestUnary = original })
	ingestUnary = func(ctx context.Context, _, _ string, tokens *zb.TokenSource, _ []json.RawMessage) (int, error) {
		tok, err := tokens.Token(ctx)
		if reject {
			// The server rejects the cached token, as the SDK reports through Invalidate.
			assert.True(subtest, tokens.Cached)
			tokens.Invalidate(ctx, "main.default.events")
			tok, err = tokens.Token(ctx)
		}
		got = tok
		return 1, err
	}
	// The rows run in order: each row reads the token that the earlier rows left in the cache.
	for _, tc := range []struct {
		name   string
		json   bool
		reject bool
		// The token the command used, and the total mints after the run.
		token string
		mints int
		want  string
	}{
		{
			name:  "new",
			token: "private-token-1",
			mints: 1,
			want:  "new token",
		},
		{
			name:  "cached text",
			token: "private-token-1",
			mints: 1,
			want:  "cached token",
		},
		{
			name:  "cached json",
			json:  true,
			token: "private-token-1",
			mints: 1,
			want:  `"token_cached": true`,
		},
		{
			name:   "rejected token is replaced",
			reject: true,
			token:  "private-token-2",
			mints:  2,
			want:   "new token",
		},
		{
			name:  "replaced token is cached",
			token: "private-token-2",
			mints: 2,
			want:  "cached token",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			subtest = t
			reject = tc.reject
			var extra []string
			if tc.json {
				extra = []string{"-o", "json"}
			}
			out, _, err := runIngest(t, extra...)
			require.NoError(t, err)
			assert.Contains(t, out, tc.want)
			assert.NotContains(t, out, "private-token")
			assert.Equal(t, tc.token, got)
			assert.Equal(t, tc.mints, *mints)
		})
	}
}

func TestRunIngestDeletesRejectedTokenOnError(t *testing.T) {
	_, mints := setIngestProfile(t)
	original := ingestUnary
	t.Cleanup(func() { ingestUnary = original })
	rejected := errors.New("token rejected")
	first := true
	ingestUnary = func(ctx context.Context, _, _ string, tokens *zb.TokenSource, _ []json.RawMessage) (int, error) {
		_, err := tokens.Token(ctx)
		if err != nil {
			return 0, err
		}
		if first {
			first = false
			tokens.Invalidate(ctx, "main.default.events")
			return 0, rejected
		}
		return 1, nil
	}
	_, _, err := runIngest(t)
	assert.ErrorIs(t, err, rejected)
	assert.Equal(t, 1, root.ExitStatus(err))
	assert.Equal(t, 1, *mints)
	_, _, err = runIngest(t)
	require.NoError(t, err)
	assert.Equal(t, 2, *mints)
}

func TestRunIngestStorageErrors(t *testing.T) {
	original := ingestUnary
	t.Cleanup(func() { ingestUnary = original })
	ingestUnary = func(ctx context.Context, _, _ string, tokens *zb.TokenSource, _ []json.RawMessage) (int, error) {
		_, err := tokens.Token(ctx)
		return 1, err
	}
	for _, tc := range []struct {
		name    string
		storage string
		corrupt bool
		// The exit code and message text of a failed run, and the mints the run makes.
		exitCode int
		want     string
		mints    int
	}{
		{
			name:     "unknown storage mode",
			storage:  "bogus",
			exitCode: 10,
			want:     "DATABRICKS_AUTH_STORAGE",
		},
		{
			name:    "corrupt token cache",
			storage: "plaintext",
			corrupt: true,
			mints:   1,
		},
		{
			name:    "plaintext cache mints",
			storage: "plaintext",
			mints:   1,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, mints := setIngestProfile(t)
			t.Setenv("DATABRICKS_AUTH_STORAGE", tc.storage)
			if tc.corrupt {
				require.NoError(t, os.MkdirAll(filepath.Join(home, ".databricks"), 0o700))
				require.NoError(t, os.WriteFile(filepath.Join(home, ".databricks", "token-cache.json"), []byte("not json"), 0o600))
			}
			_, stderr, err := runIngest(t)
			assert.Equal(t, tc.mints, *mints)
			if tc.exitCode == 0 {
				require.NoError(t, err)
				if tc.corrupt {
					// The warning is printed once and names the store error.
					assert.Equal(t, 1, strings.Count(stderr, "Warning: the CLI token cache can't be opened"))
					assert.Contains(t, stderr, "(open file token cache: ")
					assert.Contains(t, stderr, "The command continues without the token cache.")
					data, err := os.ReadFile(filepath.Join(home, ".databricks", "token-cache.json"))
					require.NoError(t, err)
					assert.Equal(t, "not json", string(data))
				}
				return
			}
			exitErr, ok := errors.AsType[*zb.ExitError](err)
			require.True(t, ok, "%v", err)
			assert.Equal(t, tc.exitCode, exitErr.Code)
			assert.ErrorContains(t, err, tc.want)
		})
	}
}
