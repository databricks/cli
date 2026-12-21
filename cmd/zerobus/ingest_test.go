package zerobus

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
	"strings"
	"testing"
	"time"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/internal/testutil"
	"github.com/databricks/cli/libs/auth"
	"github.com/databricks/cli/libs/auth/storage"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	libenv "github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/httptransport"
	"github.com/databricks/cli/libs/logdiag"
	zb "github.com/databricks/cli/libs/zerobus"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/databricks/databricks-sdk-go/useragent"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestTokenHTTPClientUsesProfileTransport(t *testing.T) {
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
		hc := tokenHTTPClient(cfg)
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

func TestTokenHTTPClientSkipVerifyWithoutTransport(t *testing.T) {
	hc := tokenHTTPClient(&config.Config{InsecureSkipVerify: true})
	transport, ok := hc.Transport.(*http.Transport)
	require.True(t, ok)
	require.NotNil(t, transport.TLSClientConfig)
	assert.True(t, transport.TLSClientConfig.InsecureSkipVerify)
}

func TestRunTakesWorkspaceIDFromEndpoint(t *testing.T) {
	// The profile's workspace_id differs from the endpoint. Ingest doesn't read it:
	// the token request, the token cache key and the write use the workspace ID in zerobus_endpoint.
	// The upper-case scheme checks that the https check ignores case.
	endpoint := "HTTPS://1234.zerobus.us-west-2.cloud.databricks.test"
	var gotHeader, gotResource string
	mux := http.NewServeMux()
	mux.HandleFunc("POST /oidc/v1/token", func(w http.ResponseWriter, r *http.Request) {
		gotHeader = r.Header.Get(auth.WorkspaceIDHeader)
		assert.NoError(t, r.ParseForm())
		gotResource = r.PostForm.Get("resource")
		_, _ = fmt.Fprint(w, `{"access_token":"tok","expires_in":3600}`)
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
	path := filepath.Join(t.TempDir(), "databrickscfg")
	profile := fmt.Sprintf("[P]\nhost = %s\ndiscovery_url = %s/oidc/.well-known/oauth-authorization-server\nworkspace_id = 5678\nclient_id = id\nclient_secret = secret\nzerobus_endpoint = %s\n", srv.URL, srv.URL, endpoint)
	require.NoError(t, os.WriteFile(path, []byte(profile), 0o600))
	t.Setenv("DATABRICKS_CONFIG_FILE", path)
	original := ingestUnary
	t.Cleanup(func() { ingestUnary = original })
	called := false
	ingestUnary = func(ctx context.Context, gotEndpoint, _ string, tokens *zb.TokenSource, _ []json.RawMessage, _ bool, _, _ func(string)) (int, []zb.DuplicateRange, error) {
		called = true
		assert.Equal(t, endpoint, gotEndpoint)
		assert.Equal(t, "1234", tokens.WorkspaceID)
		_, err := tokens.Token(ctx)
		return 1, nil, err
	}
	cli := root.NewTree(t.Context())
	cli.Add(Spec)
	cli.AddGroups(cobra.Group{ID: GroupID, Title: "Ingestion"})
	cli.SetOut(&bytes.Buffer{})
	cli.SetErr(&bytes.Buffer{})
	err := cli.Execute(t.Context(), []string{"zerobus", "ingest", "main.default.events", "--profile", "P", "--records", `{"id":1}`})
	require.NoError(t, err)
	require.True(t, called)
	assert.Equal(t, "1234", gotHeader)
	assert.Equal(t, "api://databricks/workspaces/1234/zerobusDirectWriteApi", gotResource)
	data, err := os.ReadFile(filepath.Join(home, ".databricks", "token-cache.json"))
	require.NoError(t, err)
	assert.Contains(t, string(data), `"zerobus|v1|`+srv.URL+`|1234|id|main.default.events"`)
}

// TestRunRejectsPathFolder checks that a folder gets the folder error, not the
// format error (no --format) or a read error (--format json).
func TestRunRejectsPathFolder(t *testing.T) {
	dir := t.TempDir()
	for name, format := range map[string]string{
		"format from extension": "",
		"format json":           "json",
	} {
		t.Run(name, func(t *testing.T) {
			cmd := newRunCommand(t, "[]")
			require.NoError(t, cmd.Flags().Set("path", dir))
			if format != "" {
				require.NoError(t, cmd.Flags().Set("format", format))
			}
			err := run(cmd, []string{"main.default.events"}, dir, "", format)
			exitErr, ok := errors.AsType[*zb.ExitError](err)
			require.True(t, ok, "%v", err)
			assert.Equal(t, zb.ExitInvalidInput, exitErr.Code)
			assert.ErrorContains(t, err, "the --path value "+filepath.ToSlash(dir)+" is a folder. Folders are not supported yet")
		})
	}
}

type failingOutput struct{ err error }

func (w failingOutput) Write([]byte) (int, error) { return 0, w.err }

func TestRunIngestResult(t *testing.T) {
	endpoint := "https://1.zerobus.us-west-2.cloud.databricks.test"
	printErr := errors.New("output closed")
	partialWriteCause := errors.New("second batch failed")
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
	profile := fmt.Sprintf("[P]\nhost = %s\ndiscovery_url = %s/oidc/.well-known/oauth-authorization-server\nworkspace_id = 1\nclient_id = id\nclient_secret = secret\nzerobus_endpoint = %s\n", srv.URL, srv.URL, endpoint)
	for name, tc := range map[string]struct {
		writeErr           error
		exitCode           int
		json               bool
		printErr           bool
		renderErr          bool
		insecureSkipVerify bool
		batchLines         []string
		stderrContains     []string
		retryLine          bool
		maybeDuplicated    []zb.DuplicateRange
	}{
		"not found passes through without a hint": {
			writeErr: zb.WithExit(14, status.Error(codes.NotFound, "missing table")),
			exitCode: 14,
		},
		"unavailable endpoint preserves its message": {
			writeErr: zb.WithExit(17, status.Error(codes.Unavailable, "unavailable")),
			exitCode: 17,
		},
		"multi-batch unavailable endpoint gets no hint after a written batch": {
			writeErr: zb.WithExit(16, &zb.BatchesError{
				Failures: []zb.BatchFailure{{Batch: 2, First: 2, Last: 2, Code: 17, Outcome: zb.BatchUnknown, Err: status.Error(codes.Unavailable, "unavailable")}},
				Written:  1,
				Total:    2,
			}),
			exitCode: 16,
		},
		"throttling gets no endpoint hint": {
			writeErr: zb.WithExit(17, status.Error(codes.ResourceExhausted, "throttled")),
			exitCode: 17,
		},
		"token error gets no endpoint hint": {
			writeErr: zb.WithExit(17, &zb.TokenError{StatusCode: 503}),
			exitCode: 17,
		},
		"text success with two batches": {},
		"skip_verify reaches the SDK client": {
			insecureSkipVerify: true,
		},
		"JSON success with two batches": {
			json: true,
		},
		"text success warns about a possible duplicate": {
			maybeDuplicated: []zb.DuplicateRange{{First: 1, Last: 1, Batch: 1}},
		},
		"JSON success reports and warns about a possible duplicate": {
			json:            true,
			maybeDuplicated: []zb.DuplicateRange{{First: 1, Last: 1, Batch: 1}},
		},
		"a retry line stays on stderr with JSON output": {
			json:      true,
			retryLine: true,
		},
		"printing fails after the write": {
			exitCode: 1,
			printErr: true,
		},
		"injected batch line is routed to stderr, routing only": {
			writeErr: zb.WithExit(16, &zb.BatchesError{
				Failures: []zb.BatchFailure{{Batch: 2, First: 101, Last: 200, Code: 15, Outcome: zb.BatchRejected}},
				Written:  3,
				Total:    5,
			}),
			exitCode: 16,
			batchLines: []string{
				"batch 2 of 5 (records 101-200) failed (exit 15): invalid record; rejected, so those records were not written. Fix the input, then send only records 101-200 again",
			},
			stderrContains: []string{"batch 2 of 5 (records 101-200)", "invalid record", "Fix the input", "3 of 5 batches written; failed: batch 2 (15)"},
		},
		"JSON rendering fails after a partial write": {
			writeErr: &zb.WriteError{
				Progress: zb.WriteProgress{Written: 1, Failed: 1, Total: 2, Outcome: zb.BatchUnknown},
				Err:      zb.WithExit(16, partialWriteCause),
			},
			exitCode:  16,
			json:      true,
			printErr:  true,
			renderErr: true,
		},
	} {
		t.Run(name, func(t *testing.T) {
			cfg := profile
			if tc.insecureSkipVerify {
				cfg += "skip_verify = true\n"
			}
			path := filepath.Join(t.TempDir(), "databrickscfg")
			require.NoError(t, os.WriteFile(path, []byte(cfg), 0o600))
			t.Setenv("DATABRICKS_CONFIG_FILE", path)
			original := ingestUnary
			t.Cleanup(func() { ingestUnary = original })
			called := false
			ingestUnary = func(ctx context.Context, gotEndpoint, host string, tokens *zb.TokenSource, rows []json.RawMessage, insecureSkipVerify bool, logRetry, onBatchError func(string)) (int, []zb.DuplicateRange, error) {
				assert.Equal(t, tc.insecureSkipVerify, insecureSkipVerify)
				assert.Contains(t, useragent.FromContext(ctx), "auth/oauth-m2m")
				called = true
				assert.Equal(t, endpoint, gotEndpoint)
				assert.Equal(t, srv.URL, host)
				assert.Equal(t, "main.default.events", tokens.Table)
				token, err := tokens.Token(ctx)
				require.NoError(t, err)
				assert.Equal(t, "tok", token)
				assert.Equal(t, []json.RawMessage{json.RawMessage(`{"id":1}`)}, rows)
				for _, line := range tc.batchLines {
					onBatchError(line)
				}
				if tc.retryLine {
					logRetry("batch 1 of 2: attempt 2 of 5")
				}
				return 2, tc.maybeDuplicated, tc.writeErr
			}
			var out bytes.Buffer
			var stderr bytes.Buffer
			cli := root.NewTree(t.Context())
			cli.Add(Spec)
			cli.AddGroups(cobra.Group{ID: GroupID, Title: "Ingestion"})
			cli.SetOut(&out)
			cli.SetErr(&stderr)
			if tc.printErr {
				cli.SetOut(failingOutput{err: printErr})
			}
			args := []string{"zerobus", "ingest", "main.default.events", "--profile", "P", "--records", `{"id":1}`}
			if tc.json {
				args = append(args, "-o", "json")
			}
			err := cli.Execute(t.Context(), args)
			require.True(t, called, "%v", err)
			assert.Equal(t, tc.exitCode, root.ExitStatus(err))
			for _, part := range tc.stderrContains {
				assert.Contains(t, stderr.String(), part)
			}
			if tc.writeErr != nil {
				assert.ErrorIs(t, err, tc.writeErr)
				if tc.renderErr {
					assert.ErrorIs(t, err, partialWriteCause)
					assert.ErrorIs(t, err, printErr)
				} else {
					assert.EqualError(t, err, tc.writeErr.Error())
				}
			} else if tc.printErr {
				assert.ErrorIs(t, err, printErr)
				assert.ErrorContains(t, err, "records were written")
			} else {
				require.NoError(t, err)
				if tc.retryLine {
					assert.Contains(t, stderr.String(), "batch 1 of 2: attempt 2 of 5")
				}
				if len(tc.maybeDuplicated) > 0 {
					assert.Contains(t, stderr.String(), "record 1 (batch 1) may be in the table more than once: the batch was retried after an attempt that may have written it. Check the table for duplicates.")
				} else if !tc.retryLine {
					assert.Empty(t, stderr.String())
				}
				if tc.json {
					var result map[string]any
					require.NoError(t, json.Unmarshal(out.Bytes(), &result))
					ms, ok := result["ingest_ms"].(float64)
					require.True(t, ok)
					assert.GreaterOrEqual(t, ms, float64(0))
					delete(result, "ingest_ms")
					want := map[string]any{"table": "main.default.events", "records": float64(1), "bytes": float64(10), "batches": float64(2)}
					if len(tc.maybeDuplicated) > 0 {
						want["maybe_duplicated"] = []any{[]any{float64(1), float64(1)}}
					}
					assert.Equal(t, want, result)
				} else {
					assert.Regexp(t, `^Ingested 1 record \(10 bytes\) into main\.default\.events in 2 batches in [0-9]+ ms\.\n$`, out.String())
				}
			}
		})
	}
}

// runIngestWithRecords runs the ingest command with the given records and -o json.
func runIngestWithRecords(t *testing.T, records string) (string, string, error) {
	t.Helper()
	var out, stderr bytes.Buffer
	cli := root.NewTree(t.Context())
	cli.Add(Spec)
	cli.AddGroups(cobra.Group{ID: GroupID, Title: "Ingestion"})
	cli.SetOut(&out)
	cli.SetErr(&stderr)
	err := cli.Execute(t.Context(), []string{"zerobus", "ingest", "main.default.events", "--profile", "P", "--records", records, "-o", "json"})
	return out.String(), stderr.String(), err
}

// TestRunIngestJSONErrors checks the JSON error object that --output json prints
// for a failure raised inside the command: the exit code, the text-mode message,
// and the record ranges when the write failed: the pre-check, the client setup or a batch.
// A failed batch is also listed in batches, for one batch or many.
func TestRunIngestJSONErrors(t *testing.T) {
	setIngestProfile(t)
	original := ingestUnary
	t.Cleanup(func() { ingestUnary = original })
	for name, tc := range map[string]struct {
		// storage rejects the run before the write when set.
		storage string
		// writeErr is the error the write returns, shaped as the write path builds it.
		writeErr error
		exitCode int
		// records is the parsed "records" object of the JSON error; nil means the key is absent.
		records map[string]any
		// batches is the "batches" list of the JSON error; empty means the key is absent.
		// "$message" stands for the top-level message, as JSON.
		batches       string
		stderrWarning string
	}{
		"a configuration error has no records": {
			storage:  "bogus",
			exitCode: 10,
		},
		"a pre-check failure lists records not sent and no batches": {
			writeErr: &zb.WriteError{
				Progress: zb.WriteProgress{Total: 3},
				Err:      zb.WithExit(15, errors.New("no records written: record 2 is not valid UTF-8")),
			},
			exitCode: 15,
			records:  map[string]any{"not_sent": [][]int{{1, 3}}},
		},
		"a rejected token on batch 1 of 1 was not sent": {
			writeErr: &zb.WriteError{
				Progress: zb.WriteProgress{Failed: 1, Total: 1, Outcome: zb.BatchNotSent},
				Err:      zb.WithExit(12, &zb.TokenError{StatusCode: 401}),
			},
			exitCode: 12,
			records:  map[string]any{"failed": [][]int{{1, 1}}},
			batches:  `[{"batch":1,"records":[1,1],"exit_code":12,"outcome":"not_sent","message":$message}]`,
		},
		"a rejected first batch stops the write": {
			writeErr: zb.WithExit(14, &zb.BatchesError{
				Failures: []zb.BatchFailure{{Batch: 1, First: 1, Last: 2, Code: 14, Outcome: zb.BatchRejected, Message: "batch 1 rejected"}},
				Total:    3, TotalRecords: 5, NotSent: 2, NotSentFirst: 3, NotSentLast: 5,
			}),
			exitCode: 14,
			records:  map[string]any{"failed": [][]int{{1, 2}}, "not_sent": [][]int{{3, 5}}},
			batches:  `[{"batch":1,"records":[1,2],"exit_code":14,"outcome":"rejected","message":"batch 1 rejected"}]`,
		},
		"a partial write reports written, failed and not sent": {
			writeErr: zb.WithExit(16, &zb.BatchesError{
				Failures: []zb.BatchFailure{{Batch: 2, First: 2, Last: 3, Code: 14, Outcome: zb.BatchRejected, Message: "batch 2 rejected"}},
				Written:  1, Total: 3, TotalRecords: 5, NotSent: 1, NotSentFirst: 4, NotSentLast: 5,
			}),
			exitCode: 16,
			records:  map[string]any{"written": [][]int{{1, 1}}, "failed": [][]int{{2, 3}}, "not_sent": [][]int{{4, 5}}},
			batches:  `[{"batch":2,"records":[2,3],"exit_code":14,"outcome":"rejected","message":"batch 2 rejected"}]`,
		},
		"a not-sent batch reports its outcome": {
			writeErr: zb.WithExit(16, &zb.BatchesError{
				Failures: []zb.BatchFailure{{Batch: 2, First: 3, Last: 4, Code: 12, Outcome: zb.BatchNotSent, Message: "batch 2 not sent"}},
				Written:  2, Total: 3, TotalRecords: 5, NotSent: 1, NotSentFirst: 5, NotSentLast: 5,
			}),
			exitCode: 16,
			records:  map[string]any{"written": [][]int{{1, 2}}, "failed": [][]int{{3, 4}}, "not_sent": [][]int{{5, 5}}},
			batches:  `[{"batch":2,"records":[3,4],"exit_code":12,"outcome":"not_sent","message":"batch 2 not sent"}]`,
		},
		"a partial write reports a prior duplicate batch": {
			writeErr: zb.WithExit(16, &zb.BatchesError{
				Failures: []zb.BatchFailure{{Batch: 2, First: 2, Last: 2, Code: 17, Outcome: zb.BatchUnknown, Message: "batch 2 unknown"}},
				Written:  1, Total: 2, TotalRecords: 2,
				MaybeDuplicated: []zb.DuplicateRange{{First: 1, Last: 1, Batch: 1}},
			}),
			exitCode:      16,
			records:       map[string]any{"written": 1, "failed": 1, "not_sent": 0, "total": 2, "maybe_duplicated": []any{[]any{1.0, 1.0}}},
			batches:       `[{"batch":2,"records":[2,2],"exit_code":17,"outcome":"unknown","message":"batch 2 unknown"}]`,
			stderrWarning: "record 1 (batch 1) may be in the table more than once: the batch was retried after an attempt that may have written it. Check the table for duplicates.",
		},
		"a failed retry reports its duplicate range": {
			writeErr: zb.WithExit(16, &zb.BatchesError{
				Failures: []zb.BatchFailure{{Batch: 2, First: 2, Last: 3, Code: 17, Outcome: zb.BatchUnknown, Message: "batch 2 unknown"}},
				Written:  1, Total: 2, TotalRecords: 3,
				MaybeDuplicated: []zb.DuplicateRange{{First: 2, Last: 3, Batch: 2}},
			}),
			exitCode:      16,
			records:       map[string]any{"written": 1, "failed": 2, "not_sent": 0, "total": 3, "failed_outcome": "unknown", "maybe_duplicated": []any{[]any{2.0, 3.0}}},
			batches:       `[{"batch":2,"records":[2,3],"exit_code":17,"outcome":"unknown","message":"batch 2 unknown"}]`,
			stderrWarning: "records 2-3 (batch 2) may be in the table more than once",
		},
		"a partial write of unknown outcome continues": {
			writeErr: zb.WithExit(16, &zb.BatchesError{
				Failures: []zb.BatchFailure{{Batch: 2, First: 3, Last: 4, Code: 17, Outcome: zb.BatchUnknown, Message: "batch 2 unknown"}},
				Written:  2, Total: 3, TotalRecords: 5,
			}),
			exitCode: 16,
			records:  map[string]any{"written": [][]int{{1, 2}, {5, 5}}, "failed": [][]int{{3, 4}}},
			batches:  `[{"batch":2,"records":[3,4],"exit_code":17,"outcome":"unknown","message":"batch 2 unknown"}]`,
		},
		"a single-batch unknown outcome keeps its message": {
			writeErr: &zb.WriteError{
				Progress: zb.WriteProgress{Failed: 2, Total: 2, Outcome: zb.BatchUnknown},
				Err:      zb.WithExit(17, status.Error(codes.Unavailable, "down")),
			},
			exitCode: 17,
			records:  map[string]any{"failed": [][]int{{1, 2}}},
			batches:  `[{"batch":1,"records":[1,2],"exit_code":17,"outcome":"unknown","message":$message}]`,
		},
		"failed batches of different outcomes each report their outcome": {
			writeErr: zb.WithExit(16, &zb.BatchesError{
				Failures: []zb.BatchFailure{
					{Batch: 1, First: 1, Last: 2, Code: 15, Outcome: zb.BatchRejected, Message: "batch 1 rejected"},
					{Batch: 3, First: 5, Last: 6, Code: 17, Outcome: zb.BatchUnknown, Message: "batch 3 unknown"},
				},
				Written: 1, Total: 3, TotalRecords: 6,
			}),
			exitCode: 16,
			records:  map[string]any{"written": [][]int{{3, 4}}, "failed": [][]int{{1, 2}, {5, 6}}},
			batches:  `[{"batch":1,"records":[1,2],"exit_code":15,"outcome":"rejected","message":"batch 1 rejected"},{"batch":3,"records":[5,6],"exit_code":17,"outcome":"unknown","message":"batch 3 unknown"}]`,
		},
		"adjacent written and failed batches merge into one range": {
			writeErr: zb.WithExit(16, &zb.BatchesError{
				Failures: []zb.BatchFailure{
					{Batch: 2, First: 3, Last: 4, Code: 15, Outcome: zb.BatchRejected, Message: "batch 2 rejected"},
					{Batch: 3, First: 5, Last: 6, Code: 15, Outcome: zb.BatchRejected, Message: "batch 3 rejected"},
					{Batch: 5, First: 9, Last: 10, Code: 15, Outcome: zb.BatchRejected, Message: "batch 5 rejected"},
				},
				Written: 2, Total: 5, TotalRecords: 10,
			}),
			exitCode: 16,
			records:  map[string]any{"written": [][]int{{1, 2}, {7, 8}}, "failed": [][]int{{3, 6}, {9, 10}}},
			batches:  `[{"batch":2,"records":[3,4],"exit_code":15,"outcome":"rejected","message":"batch 2 rejected"},{"batch":3,"records":[5,6],"exit_code":15,"outcome":"rejected","message":"batch 3 rejected"},{"batch":5,"records":[9,10],"exit_code":15,"outcome":"rejected","message":"batch 5 rejected"}]`,
		},
		"five batches with two failures keep the written ranges apart": {
			writeErr: zb.WithExit(16, &zb.BatchesError{
				Failures: []zb.BatchFailure{
					{Batch: 2, First: 1001, Last: 2000, Code: 15, Outcome: zb.BatchRejected, Message: "batch 2 rejected"},
					{Batch: 4, First: 3001, Last: 4000, Code: 17, Outcome: zb.BatchUnknown, Message: "batch 4 unknown"},
				},
				Written: 3, Total: 5, TotalRecords: 5000,
			}),
			exitCode: 16,
			records:  map[string]any{"written": [][]int{{1, 1000}, {2001, 3000}, {4001, 5000}}, "failed": [][]int{{1001, 2000}, {3001, 4000}}},
			batches:  `[{"batch":2,"records":[1001,2000],"exit_code":15,"outcome":"rejected","message":"batch 2 rejected"},{"batch":4,"records":[3001,4000],"exit_code":17,"outcome":"unknown","message":"batch 4 unknown"}]`,
		},
		"every batch failed has no written key": {
			writeErr: zb.WithExit(15, &zb.BatchesError{
				Failures: []zb.BatchFailure{
					{Batch: 1, First: 1, Last: 2, Code: 15, Outcome: zb.BatchRejected, Message: "batch 1 rejected"},
					{Batch: 2, First: 3, Last: 4, Code: 15, Outcome: zb.BatchRejected, Message: "batch 2 rejected"},
				},
				Total: 2, TotalRecords: 4,
			}),
			exitCode: 15,
			records:  map[string]any{"failed": [][]int{{1, 4}}},
			batches:  `[{"batch":1,"records":[1,2],"exit_code":15,"outcome":"rejected","message":"batch 1 rejected"},{"batch":2,"records":[3,4],"exit_code":15,"outcome":"rejected","message":"batch 2 rejected"}]`,
		},
		"a write failure without an exit code exits 1": {
			writeErr: &zb.WriteError{
				Progress: zb.WriteProgress{Failed: 1, Total: 1, Outcome: zb.BatchNotSent},
				Err:      errors.New("connection refused"),
			},
			exitCode: 1,
			records:  map[string]any{"failed": [][]int{{1, 1}}},
			batches:  `[{"batch":1,"records":[1,1],"exit_code":1,"outcome":"not_sent","message":$message}]`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			if tc.storage != "" {
				t.Setenv("DATABRICKS_AUTH_STORAGE", tc.storage)
			}
			ingestUnary = func(context.Context, string, string, *zb.TokenSource, []json.RawMessage, bool, func(string), func(string)) (int, []zb.DuplicateRange, error) {
				return 0, nil, tc.writeErr
			}
			out, stderr, err := runIngestWithRecords(t, `{"id":1}`)
			require.Error(t, err)
			assert.Equal(t, tc.exitCode, root.ExitStatus(err))
			// Root prints no text; the JSON error object goes to stdout.
			assert.NotContains(t, stderr, "Error:")
			if tc.stderrWarning != "" {
				assert.Contains(t, stderr, tc.stderrWarning)
			}
			var got struct {
				Error struct {
					ExitCode int             `json:"exit_code"`
					Message  string          `json:"message"`
					Records  json.RawMessage `json:"records"`
					Batches  json.RawMessage `json:"batches"`
				} `json:"error"`
			}
			require.NoError(t, json.Unmarshal([]byte(out), &got))
			assert.Equal(t, tc.exitCode, got.Error.ExitCode)
			if tc.writeErr != nil {
				assert.Equal(t, tc.writeErr.Error(), got.Error.Message)
			}
			if tc.batches == "" {
				assert.Nil(t, got.Error.Batches)
			} else {
				message, err := json.Marshal(got.Error.Message)
				require.NoError(t, err)
				assert.JSONEq(t, strings.ReplaceAll(tc.batches, "$message", string(message)), string(got.Error.Batches))
			}
			if tc.records == nil {
				assert.Nil(t, got.Error.Records)
				return
			}
			require.NotEmpty(t, got.Error.Records)
			want, err := json.Marshal(tc.records)
			require.NoError(t, err)
			assert.JSONEq(t, string(want), string(got.Error.Records))
		})
	}
}

func TestBatchesFromError(t *testing.T) {
	for _, tc := range []struct {
		name     string
		failures []zb.BatchFailure
		notSent  int
		want     ingestJSONRecords
	}{
		{
			name:     "credentials stop before later batches",
			failures: []zb.BatchFailure{{Batch: 2, First: 3, Last: 4, Code: 12, Outcome: zb.BatchNotSent, Message: "credentials failed"}},
			notSent:  5,
			want:     ingestJSONRecords{Written: []ingestRange{{1, 2}}, Failed: []ingestRange{{3, 4}}, NotSent: []ingestRange{{5, 6}}},
		},
		{
			name:     "authorization stops before later batches",
			failures: []zb.BatchFailure{{Batch: 1, First: 1, Last: 2, Code: 13, Outcome: zb.BatchRejected, Message: "authorization failed"}},
			notSent:  3,
			want:     ingestJSONRecords{Failed: []ingestRange{{1, 2}}, NotSent: []ingestRange{{3, 6}}},
		},
		{
			name:     "missing table stops after a write",
			failures: []zb.BatchFailure{{Batch: 2, First: 3, Last: 4, Code: 14, Outcome: zb.BatchRejected, Message: "table missing"}},
			notSent:  5,
			want:     ingestJSONRecords{Written: []ingestRange{{1, 2}}, Failed: []ingestRange{{3, 4}}, NotSent: []ingestRange{{5, 6}}},
		},
		{
			name:     "rejected batches do not stop later writes",
			failures: []zb.BatchFailure{{Batch: 1, First: 1, Last: 2, Code: 15, Outcome: zb.BatchRejected, Message: "bad input"}, {Batch: 3, First: 5, Last: 6, Code: 15, Outcome: zb.BatchRejected, Message: "bad input again"}},
			want:     ingestJSONRecords{Written: []ingestRange{{3, 4}}, Failed: []ingestRange{{1, 2}, {5, 6}}},
		},
		{
			name:     "unavailable batches have unknown outcome",
			failures: []zb.BatchFailure{{Batch: 2, First: 3, Last: 4, Code: 17, Outcome: zb.BatchUnknown, Message: "service unavailable"}},
			want:     ingestJSONRecords{Written: []ingestRange{{1, 2}, {5, 6}}, Failed: []ingestRange{{3, 4}}},
		},
		{
			name:     "mixed outcomes keep each batch outcome",
			failures: []zb.BatchFailure{{Batch: 1, First: 1, Last: 2, Code: 15, Outcome: zb.BatchRejected, Message: "bad input"}, {Batch: 3, First: 5, Last: 6, Code: 17, Outcome: zb.BatchUnknown, Message: "service unavailable"}},
			want:     ingestJSONRecords{Written: []ingestRange{{3, 4}}, Failed: []ingestRange{{1, 2}, {5, 6}}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := &zb.BatchesError{Failures: tc.failures, TotalRecords: 6}
			if tc.notSent > 0 {
				e.NotSent, e.NotSentFirst, e.NotSentLast = 1, tc.notSent, 6
			}
			batches, records := batchesFromError(e)
			assert.Equal(t, &tc.want, records)
			require.Len(t, batches, len(tc.failures))
			for i, failure := range tc.failures {
				assert.Equal(t, failure.Batch, batches[i].Batch)
				assert.Equal(t, ingestRange{First: failure.First, Last: failure.Last}, batches[i].Records)
				assert.Equal(t, failure.Code, batches[i].ExitCode)
				assert.Equal(t, failure.Message, batches[i].Message)
				assert.Equal(t, string(failure.Outcome), batches[i].Outcome)
			}
		})
	}
}

func TestWarnMaybeDuplicatedNamesEveryBatch(t *testing.T) {
	var stderr bytes.Buffer
	ctx := cmdio.InContext(t.Context(), cmdio.NewTestIOWith(nil, io.Discard, &stderr, cmdio.TestOptions{}))
	ctx = logdiag.InitContext(ctx)

	warnMaybeDuplicated(ctx, []zb.DuplicateRange{
		{First: 1, Last: 2, Batch: 1},
		{First: 3, Last: 4, Batch: 2},
	})

	assert.Contains(t, stderr.String(), "records 1-2 (batch 1), records 3-4 (batch 2) may be in the table more than once: each batch was retried after an attempt that may have written it. Check the table for duplicates.")
}

func TestResolveClientSetsConfigUsed(t *testing.T) {
	testutil.CleanupEnvironment(t)
	path := filepath.Join(t.TempDir(), "databrickscfg")
	require.NoError(t, os.WriteFile(path, []byte("[P]\nhost = https://ws.test\ntoken = x\n"), 0o600))
	t.Setenv("DATABRICKS_CONFIG_FILE", path)

	cmd := &cobra.Command{Use: "ingest"}
	cmd.Flags().String("profile", "", "")
	require.NoError(t, cmd.Flags().Set("profile", "P"))
	cmd.SetContext(t.Context())

	require.NoError(t, resolveClient(cmd))
	// The root error path and telemetry read the config from the context; without it they lose the profile and host.
	cfg := cmdctx.ConfigUsed(cmd.Context())
	assert.Equal(t, "P", cfg.Profile)
	assert.Equal(t, "https://ws.test", cfg.Host)
	// Root's error path adds the account console note only with a workspace client on the context.
	assert.Same(t, cfg, cmdctx.WorkspaceClient(cmd.Context()).Config)
	transport := cfg.HTTPTransport
	require.NotNil(t, transport)
	assert.Nil(t, httptransport.ConfiguredTransport(transport))
}

func TestResolveClientUsesIsolatedContext(t *testing.T) {
	testutil.CleanupEnvironment(t)
	// The process environment points to another profile P; an isolated context must not see it.
	processPath := filepath.Join(t.TempDir(), "databrickscfg")
	require.NoError(t, os.WriteFile(processPath, []byte("[P]\nhost = https://process.test\ntoken = process\n"), 0o600))
	t.Setenv("DATABRICKS_CONFIG_FILE", processPath)
	isolatedPath := filepath.Join(t.TempDir(), "databrickscfg")
	require.NoError(t, os.WriteFile(isolatedPath, []byte("[P]\nhost = https://ws.test\ntoken = isolated\n"), 0o600))

	var seen []string
	rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		seen = append(seen, r.Method+" "+r.URL.Scheme+"://"+r.URL.Host+r.URL.Path)
		body, code := `{}`, http.StatusNotFound
		if r.URL.Path == "/oidc/v1/token" {
			body, code = `{"access_token":"tok"}`, http.StatusOK
		}
		return &http.Response{StatusCode: code, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	})
	ctx := libenv.WithEnv(t.Context(), map[string]string{"DATABRICKS_CONFIG_FILE": isolatedPath})
	ctx = httptransport.WithTransport(ctx, rt)

	cmd := &cobra.Command{Use: "ingest"}
	cmd.Flags().String("profile", "", "")
	require.NoError(t, cmd.Flags().Set("profile", "P"))
	cmd.SetContext(ctx)
	require.NoError(t, resolveClient(cmd))

	cfg := cmdctx.ConfigUsed(cmd.Context())
	assert.Equal(t, "https://ws.test", cfg.Host)
	assert.Equal(t, isolatedPath, cfg.ConfigFile)
	assert.Equal(t, "isolated", cfg.Token)
	// The token request takes the config's transport, so it goes through the context transport too.
	s := &zb.TokenSource{Host: cfg.Host, WorkspaceID: "1", Table: "c.s.t", Creds: zb.Credentials{ClientID: "id", ClientSecret: "secret"}, HTTPClient: tokenHTTPClient(cfg)}
	_, err := s.Token(cmd.Context())
	require.NoError(t, err)
	assert.Equal(t, []string{"POST https://ws.test/oidc/v1/token"}, seen)
}

func TestResolveClientMakesNoRequests(t *testing.T) {
	testutil.CleanupEnvironment(t)
	path := filepath.Join(t.TempDir(), "databrickscfg")
	// An M2M profile: a workspace client would mint a workspace token for it and
	// fetch the host metadata.
	require.NoError(t, os.WriteFile(path, []byte("[P]\nhost = https://ws.test\nclient_id = id\nclient_secret = secret\n"), 0o600))
	t.Setenv("DATABRICKS_CONFIG_FILE", path)

	var seen []string
	rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		seen = append(seen, r.Method+" "+r.URL.Path)
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"account_id":"a"}`)), Request: r}, nil
	})
	cmd := &cobra.Command{Use: "ingest"}
	cmd.Flags().String("profile", "", "")
	require.NoError(t, cmd.Flags().Set("profile", "P"))
	cmd.SetContext(httptransport.WithTransport(t.Context(), rt))
	require.NoError(t, resolveClient(cmd))

	assert.Empty(t, seen)
	cfg := cmdctx.ConfigUsed(cmd.Context())
	assert.Empty(t, cfg.AccountID)
	_, _, err := profileCredentials(t.Context(), cfg)
	require.NoError(t, err)
}

func TestProfileWithAccountIDIsNotRefused(t *testing.T) {
	// Ingest reads the workspace ID from zerobus_endpoint, so a profile with an
	// account_id and no workspace_id is not an account-only profile.
	for name, workspaceID := range map[string]string{
		"workspace_id none": "none",
		"no workspace_id":   "",
	} {
		t.Run(name, func(t *testing.T) {
			cfg := &config.Config{
				Profile:      "P",
				Host:         "https://ws.test",
				AccountID:    "account",
				WorkspaceID:  workspaceID,
				ClientID:     "id",
				ClientSecret: "secret",
			}
			creds, _, err := profileCredentials(t.Context(), cfg)
			require.NoError(t, err)
			assert.Equal(t, zb.Credentials{ClientID: "id", ClientSecret: "secret"}, creds)
		})
	}
}

func TestAccountConsoleProfileNeedsWorkspaceProfile(t *testing.T) {
	for name, workspaceID := range map[string]string{
		"workspace_id none": "none",
		"no workspace_id":   "",
		"real workspace_id": "1234",
	} {
		t.Run(name, func(t *testing.T) {
			cfg := &config.Config{
				Profile:      "ACCOUNT",
				Host:         "https://accounts.example.test",
				AccountID:    "account",
				WorkspaceID:  workspaceID,
				ClientID:     "id",
				ClientSecret: "secret",
			}
			_, _, err := profileCredentials(t.Context(), cfg)
			exitErr, ok := errors.AsType[*zb.ExitError](err)
			require.True(t, ok, "error %v has no exit code", err)
			assert.Equal(t, zb.ExitConfig, exitErr.Code)
			assert.ErrorContains(t, err, "profile ACCOUNT is for the account console, not a workspace")
			assert.ErrorContains(t, err, "Pass --profile with a workspace profile")
			assert.NotContains(t, err.Error(), "set workspace_id")
		})
	}
}

// newRunCommand writes profile P with zerobus_endpoint and returns an ingest
// command with a service principal client and the records set as --records.
func newRunCommand(t *testing.T, records string) *cobra.Command {
	path := filepath.Join(t.TempDir(), "databrickscfg")
	// The upper-case scheme checks that the https check ignores case.
	require.NoError(t, os.WriteFile(path, []byte("[P]\nzerobus_endpoint = HTTPS://1234.zerobus.us-west-2.cloud.databricks.test\n"), 0o600))
	t.Setenv("DATABRICKS_CONFIG_FILE", path)
	cfg := &config.Config{
		ConfigFile:   path,
		Profile:      "P",
		Host:         "https://ws.test",
		ClientID:     "id",
		ClientSecret: "secret",
	}
	cmd := &cobra.Command{Use: "ingest"}
	ingestSpec.Build(t.Context(), cmd)
	require.NoError(t, cmd.Flags().Set("records", records))
	cmd.SetContext(cmdctx.SetWorkspaceClient(t.Context(), &databricks.WorkspaceClient{Config: cfg}))
	return cmd
}

func TestIngestRejectsRepeatedInputFlagsBeforeAuth(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		calls++
	}))
	t.Cleanup(srv.Close)
	testutil.CleanupEnvironment(t)
	t.Setenv("DATABRICKS_CLI_DISABLE_TELEMETRY", "1")
	path := filepath.Join(t.TempDir(), "databrickscfg")
	profile := fmt.Sprintf("[P]\nhost = %s\ndiscovery_url = %s/oidc/.well-known/oauth-authorization-server\nclient_id = id\nclient_secret = secret\n", srv.URL, srv.URL)
	require.NoError(t, os.WriteFile(path, []byte(profile), 0o600))
	t.Setenv("DATABRICKS_CONFIG_FILE", path)

	for _, tc := range []struct {
		name    string
		args    []string
		message string
	}{
		{
			name:    "path",
			args:    []string{"--path", "a.json", "--path", "b.json"},
			message: "--path is given more than once. Pass one file with --path, or join the records into one file",
		},
		{
			name:    "records",
			args:    []string{"--records", `{"id":1}`, "--records", `{"id":2}`},
			message: "--records is given more than once. Pass all records in one --records value",
		},
		{
			name:    "format",
			args:    []string{"--format", "json", "--format", "json"},
			message: "--format is given more than once. Pass --format once",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cli := root.NewTree(t.Context())
			cli.Add(Spec)
			cli.AddGroups(cobra.Group{ID: GroupID, Title: "Ingestion"})
			cli.SetOut(io.Discard)
			cli.SetErr(io.Discard)
			args := append([]string{"zerobus", "ingest", "main.default.events", "--profile", "P"}, tc.args...)
			err := cli.Execute(t.Context(), args)
			exitErr, ok := errors.AsType[*zb.ExitError](err)
			require.True(t, ok, "%v", err)
			assert.Equal(t, zb.ExitInvalidInput, exitErr.Code)
			assert.Equal(t, 15, root.ExitStatus(err))
			assert.EqualError(t, err, tc.message)
			assert.Zero(t, calls)
		})
	}
}

func TestIngestRejectsDashPathBeforeAuth(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		calls++
	}))
	t.Cleanup(srv.Close)
	testutil.CleanupEnvironment(t)
	t.Setenv("DATABRICKS_CLI_DISABLE_TELEMETRY", "1")
	path := filepath.Join(t.TempDir(), "databrickscfg")
	profile := fmt.Sprintf("[P]\nhost = %s\ndiscovery_url = %s/oidc/.well-known/oauth-authorization-server\nclient_id = id\nclient_secret = secret\n", srv.URL, srv.URL)
	require.NoError(t, os.WriteFile(path, []byte(profile), 0o600))
	t.Setenv("DATABRICKS_CONFIG_FILE", path)

	for _, format := range [][]string{nil, {"--format", "json"}} {
		cli := root.NewTree(t.Context())
		cli.Add(Spec)
		cli.AddGroups(cobra.Group{ID: GroupID, Title: "Ingestion"})
		cli.SetOut(io.Discard)
		cli.SetErr(io.Discard)
		cli.SetIn(strings.NewReader(`{"stdin":1}`))
		args := []string{"zerobus", "ingest", "main.default.events", "--profile", "P", "--path", "-"}
		err := cli.Execute(t.Context(), append(args, format...))
		exitErr, ok := errors.AsType[*zb.ExitError](err)
		require.True(t, ok, "%v", err)
		assert.Equal(t, zb.ExitInvalidInput, exitErr.Code)
		assert.Equal(t, 15, root.ExitStatus(err))
		assert.EqualError(t, err, "--path takes a file path. To read records from stdin, omit --path")
		assert.Zero(t, calls)
	}
}

func TestOpenInputDashFile(t *testing.T) {
	t.Chdir(t.TempDir())
	require.NoError(t, os.WriteFile("-", []byte(`{"file":1}`), 0o600))
	cmd := &cobra.Command{}
	ingestSpec.Build(t.Context(), cmd)
	require.NoError(t, cmd.Flags().Set("path", "./-"))
	in, err := openInput(cmd, "./-", "")
	require.NoError(t, err)
	defer in.Close()
	got, err := io.ReadAll(in)
	require.NoError(t, err)
	assert.JSONEq(t, `{"file":1}`, string(got))
}

func TestValidateInputFormat(t *testing.T) {
	for name, tc := range map[string]struct {
		path      string
		format    string
		formatSet bool
		wantError string
	}{
		"inline or stdin": {},
		"dash file with explicit json": {
			path:      "./-",
			format:    "json",
			formatSet: true,
		},
		"json extension": {
			path: "rows.json",
		},
		"jsonl extension": {
			path: "rows.jsonl",
		},
		"ndjson extension": {
			path: "rows.ndjson",
		},
		"uppercase extension": {
			path: "rows.JSON",
		},
		"unknown extension": {
			path:      "rows.csv",
			wantError: "has no .json, .jsonl or .ndjson extension. Rename it, or set --format json",
		},
		"missing extension": {
			path:      "rows",
			wantError: "has no .json, .jsonl or .ndjson extension. Rename it, or set --format json",
		},
		"explicit json overrides extension": {
			path:      "rows.csv",
			format:    "json",
			formatSet: true,
		},
		"unsupported format": {
			format:    "csv",
			formatSet: true,
			wantError: "only supported value",
		},
		"empty format": {
			formatSet: true,
			wantError: "only supported value",
		},
	} {
		t.Run(name, func(t *testing.T) {
			err := validateInputFormat(tc.path, tc.format, tc.formatSet)
			if tc.wantError == "" {
				require.NoError(t, err)
			} else {
				assert.ErrorContains(t, err, tc.wantError)
			}
		})
	}
}

func TestOpenInput(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rows.json")
	require.NoError(t, os.WriteFile(path, []byte(`{"file":1}`), 0o600))
	for name, tc := range map[string]struct {
		flag      string
		value     string
		want      string
		wantError string
	}{
		"stdin by default": {
			want: `{"stdin":1}`,
		},
		"inline records": {
			flag:  "records",
			value: `{"inline":1}`,
			want:  `{"inline":1}`,
		},
		"file": {
			flag:  "path",
			value: path,
			want:  `{"file":1}`,
		},
		"empty records": {
			flag:      "records",
			wantError: "the --records value is empty",
		},
		"empty path": {
			flag:      "path",
			wantError: "the --path value is empty",
		},
	} {
		t.Run(name, func(t *testing.T) {
			cmd := &cobra.Command{}
			ingestSpec.Build(t.Context(), cmd)
			cmd.SetIn(strings.NewReader(`{"stdin":1}`))
			var path, records string
			if tc.flag != "" {
				require.NoError(t, cmd.Flags().Set(tc.flag, tc.value))
				if tc.flag == "path" {
					path = tc.value
				} else {
					records = tc.value
				}
			}
			in, err := openInput(cmd, path, records)
			if tc.wantError != "" {
				assert.ErrorContains(t, err, tc.wantError)
				return
			}
			require.NoError(t, err)
			defer in.Close()
			got, err := io.ReadAll(in)
			require.NoError(t, err)
			assert.Equal(t, tc.want, string(got))
		})
	}
}

func TestIngestTemplateRecordCount(t *testing.T) {
	for _, tc := range []struct {
		count   int
		batches int
		want    string
	}{
		{
			count: 1,
			want:  "Ingested 1 record (0 bytes) into t in 0 batches in 0 ms.\n",
		},
		{
			count: 2,
			want:  "Ingested 2 records (0 bytes) into t in 0 batches in 0 ms.\n",
		},
		{
			count:   2,
			batches: 1,
			want:    "Ingested 2 records (0 bytes) into t in 1 batch in 0 ms.\n",
		},
	} {
		ctx, out := cmdio.NewTestContextWithStdout(t.Context())
		require.NoError(t, cmdio.RenderWithTemplate(ctx, ingestResult{Records: tc.count, Batches: tc.batches, Table: "t"}, "", ingestTemplate))
		assert.Equal(t, tc.want, out.String())
	}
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
	require.NoError(t, os.WriteFile(path, fmt.Appendf(nil, "[P]\nhost = %s\nworkspace_id = 1\nclient_id = id\nclient_secret = secret\nzerobus_endpoint = https://1.zerobus.us-west-2.cloud.databricks.test\n", srv.URL), 0o600))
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
	args := append([]string{"zerobus", "ingest", "main.default.events", "--profile", "P", "--records", `{"id":1}`}, extra...)
	err := cli.Execute(t.Context(), args)
	return out.String(), stderr.String(), err
}

func TestRunIngestCachesToken(t *testing.T) {
	_, mints := setIngestProfile(t)
	reject := false
	var got string
	var stored storage.Entry
	calls := 0
	original := ingestUnary
	t.Cleanup(func() { ingestUnary = original })
	ingestUnary = func(ctx context.Context, _, _ string, tokens *zb.TokenSource, _ []json.RawMessage, _ bool, _, _ func(string)) (int, []zb.DuplicateRange, error) {
		calls++
		tok, err := tokens.Token(ctx)
		if reject {
			// The server rejects the cached token, as the SDK reports through Invalidate.
			tokens.Invalidate(ctx, "main.default.events")
			tok, err = tokens.Token(ctx)
		}
		got = tok
		if err != nil {
			return 1, nil, err
		}
		stored, err = tokens.Store.Lookup("zerobus|v1|" + tokens.Host + "|1|id|main.default.events")
		return 1, nil, err
	}
	// The rows run in order: each row reads the token that the earlier rows left in the cache.
	for _, tc := range []struct {
		name   string
		json   bool
		reject bool
		// The token the command used, and the total mints after the run.
		token string
		mints int
	}{
		{
			name:  "new",
			token: "private-token-1",
			mints: 1,
		},
		{
			name:  "cached text",
			token: "private-token-1",
			mints: 1,
		},
		{
			name:  "cached json",
			json:  true,
			token: "private-token-1",
			mints: 1,
		},
		{
			name:   "rejected token is replaced",
			reject: true,
			token:  "private-token-2",
			mints:  2,
		},
		{
			name:  "replaced token is cached",
			token: "private-token-2",
			mints: 2,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reject = tc.reject
			got, stored, calls = "", storage.Entry{}, 0
			var extra []string
			if tc.json {
				extra = []string{"-o", "json"}
			}
			out, _, err := runIngest(t, extra...)
			require.NoError(t, err)
			require.NotNil(t, stored.Token)
			assert.Equal(t, tc.token, stored.Token.AccessToken)
			assert.NotContains(t, out, "private-token")
			assert.Equal(t, tc.token, got)
			assert.Equal(t, 1, calls)
			assert.Equal(t, tc.mints, *mints)
		})
	}
}

func TestRunIngestDeletesRejectedTokenOnError(t *testing.T) {
	_, mints := setIngestProfile(t)
	original := ingestUnary
	t.Cleanup(func() { ingestUnary = original })
	first := true
	ingestUnary = func(ctx context.Context, endpoint, host string, tokens *zb.TokenSource, _ []json.RawMessage, _ bool, _, _ func(string)) (int, []zb.DuplicateRange, error) {
		_, err := tokens.Token(ctx)
		if err != nil {
			return 0, nil, err
		}
		if first {
			first = false
			tokens.Invalidate(ctx, "main.default.events")
			// An oversized record stops the real unary path before any network write.
			rows := []json.RawMessage{[]byte(strings.Repeat("a", 10*1024*1024))}
			return zb.IngestUnary(ctx, endpoint, host, tokens, rows, false, func(string) {}, func(string) {})
		}
		return 1, nil, nil
	}
	_, _, err := runIngest(t)
	assert.ErrorContains(t, err, "over the Zerobus payload size limit")
	assert.Equal(t, 15, root.ExitStatus(err))
	assert.Equal(t, 1, *mints)
	_, _, err = runIngest(t)
	require.NoError(t, err)
	assert.Equal(t, 2, *mints)
}

// TestNotM2MWithUnknownConfigFile checks that an unknown config file path keeps
// the M2M refusal and its exit code, and names DATABRICKS_CONFIG_FILE.
func TestNotM2MWithUnknownConfigFile(t *testing.T) {
	ctx := libenv.Set(t.Context(), libenv.HomeEnvVar(), "")
	ctx = libenv.Set(ctx, "DATABRICKS_CONFIG_FILE", "")
	cfg := &config.Config{Host: "https://ws.test"}
	_, _, err := profileCredentials(ctx, cfg)
	exitErr, ok := errors.AsType[*zb.ExitError](err)
	require.True(t, ok, "error %v has no exit code", err)
	assert.Equal(t, zb.ExitNoCredentials, exitErr.Code)
	assert.ErrorContains(t, err, "supports only OAuth M2M (service principal) profiles for now, and no profile is selected")
	assert.ErrorContains(t, err, "Set DATABRICKS_CONFIG_FILE to the config file path")
	assert.ErrorIs(t, err, libenv.ErrNoHomeEnv)
}

func TestConfigFilePath(t *testing.T) {
	// An empty home directory is an unknown one, as when HOME is not set.
	noHome := libenv.Set(t.Context(), libenv.HomeEnvVar(), "")

	path, err := configFilePath(libenv.Set(noHome, "DATABRICKS_CONFIG_FILE", "/etc/dbx.cfg"))
	require.NoError(t, err)
	assert.Equal(t, "/etc/dbx.cfg", path)

	_, err = configFilePath(libenv.Set(noHome, "DATABRICKS_CONFIG_FILE", ""))
	assert.ErrorIs(t, err, libenv.ErrNoHomeEnv)
}

func TestCacheWarningNamesKeyring(t *testing.T) {
	var stderr bytes.Buffer
	ctx := cmdio.InContext(t.Context(), cmdio.NewTestIOWith(nil, io.Discard, &stderr, cmdio.TestOptions{}))
	ctx = logdiag.InitContext(ctx)
	warning := &cacheWarning{mode: storage.StorageModeSecure}
	warning.report(ctx, errors.New("locked"))
	warning.report(ctx, errors.New("locked again"))
	assert.Equal(t, 1, strings.Count(stderr.String(), "Warning:"))
	assert.Contains(t, stderr.String(), "OS keyring")
	assert.Contains(t, stderr.String(), "Unlock the keyring")
	// The store's error is in the debug log, not in the warning.
	assert.NotContains(t, stderr.String(), "locked")
}

func TestRunIngestStorageErrors(t *testing.T) {
	original := ingestUnary
	t.Cleanup(func() { ingestUnary = original })
	ingestUnary = func(ctx context.Context, _, _ string, tokens *zb.TokenSource, _ []json.RawMessage, _ bool, _, _ func(string)) (int, []zb.DuplicateRange, error) {
		_, err := tokens.Token(ctx)
		return 1, nil, err
	}
	for _, tc := range []struct {
		name       string
		corrupt    bool
		homeIsFile bool
	}{
		{
			name:    "corrupt token cache",
			corrupt: true,
		},
		{
			name: "plaintext cache mints",
		},
		{
			// No cache file exists, so no cached token is lost: no warning.
			name:       "home can't hold the cache",
			homeIsFile: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, mints := setIngestProfile(t)
			if tc.corrupt {
				require.NoError(t, os.MkdirAll(filepath.Join(home, ".databricks"), 0o700))
				require.NoError(t, os.WriteFile(filepath.Join(home, ".databricks", "token-cache.json"), []byte("not json"), 0o600))
			}
			if tc.homeIsFile {
				// A regular file as the home directory makes creating
				// ~/.databricks fail on every OS, without chmod.
				file := filepath.Join(home, "file")
				require.NoError(t, os.WriteFile(file, nil, 0o600))
				t.Setenv("HOME", file)
				t.Setenv("USERPROFILE", file)
			}
			_, stderr, err := runIngest(t)
			require.NoError(t, err)
			assert.Equal(t, 1, *mints)
			if !tc.corrupt {
				assert.NotContains(t, stderr, "Warning")
			}
			if tc.corrupt {
				assert.Equal(t, 1, strings.Count(stderr, "Warning: the Zerobus token cache"))
				assert.Contains(t, stderr, "~/.databricks/token-cache.json")
				assert.Contains(t, stderr, "Fix or delete the file")
				assert.Contains(t, stderr, "the command continues without it")
				data, err := os.ReadFile(filepath.Join(home, ".databricks", "token-cache.json"))
				require.NoError(t, err)
				assert.Equal(t, "not json", string(data))
			}
		})
	}
}
