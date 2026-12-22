package zerobus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/databricks/databricks-sdk-go/useragent"
	sdk "github.com/databricks/zerobus-sdk/purego/zerobus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

// emptyCodec reads no request fields and answers with an empty message, which
// is a valid InsertRecords response.
type emptyCodec struct{}

func (emptyCodec) Marshal(any) ([]byte, error) { return nil, nil }
func (emptyCodec) Unmarshal([]byte, any) error { return nil }
func (emptyCodec) Name() string                { return "proto" }

// startZerobusServer starts a TLS gRPC server on 127.0.0.1 that answers the
// n-th InsertRecords call with answers[n], or success after the last answer.
// It returns the endpoint.
func startZerobusServer(t *testing.T, answers ...func(context.Context) error) string {
	// httptest has a self-signed certificate for 127.0.0.1.
	cert := httptest.NewTLSServer(http.NotFoundHandler())
	cert.Close()
	var calls atomic.Int32
	srv := grpc.NewServer(
		grpc.Creds(credentials.NewServerTLSFromCert(&cert.TLS.Certificates[0])),
		grpc.ForceServerCodec(emptyCodec{}),
		grpc.UnknownServiceHandler(func(_ any, stream grpc.ServerStream) error {
			var msg struct{}
			if err := stream.RecvMsg(&msg); err != nil {
				return err
			}
			if n := int(calls.Add(1)) - 1; n < len(answers) {
				if err := answers[n](stream.Context()); err != nil {
					return err
				}
			}
			return stream.SendMsg(&msg)
		}),
	)
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)
	return "https://" + lis.Addr().String()
}

func fail(code codes.Code) func(context.Context) error {
	return func(context.Context) error { return status.Error(code, "server says "+code.String()) }
}

func succeed(context.Context) error { return nil }

// startTokenServer starts a workspace token endpoint and returns a token source
// for it. With refreshFails, only the first token request succeeds; later ones
// are rejected as a wrong client secret.
func startTokenServer(t *testing.T, refreshFails bool) *TokenSource {
	var requests atomic.Int32
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if requests.Add(1) > 1 && refreshFails {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = fmt.Fprint(w, `{"error":"invalid_client"}`)
			return
		}
		_, _ = fmt.Fprint(w, `{"access_token":"tok","expires_in":3600}`)
	}))
	t.Cleanup(tokenSrv.Close)
	return &TokenSource{Host: tokenSrv.URL, WorkspaceID: "1", Table: "c.s.t", Source: "profile P", Creds: Credentials{ClientID: "id", ClientSecret: "secret"}, HTTPClient: tokenSrv.Client()}
}

// writeWithSDK writes the batches with the SDK unary client, as IngestUnary
// does, but with a short retry backoff.
func writeWithSDK(t *testing.T, ctx context.Context, endpoint string, batches [][][]byte, refreshFails bool, logRetry func(string)) (int, []DuplicateRange, error) {
	return writeWithTokens(t, ctx, endpoint, batches, startTokenServer(t, refreshFails), logRetry)
}

func writeWithTokens(t *testing.T, ctx context.Context, endpoint string, batches [][][]byte, tokens *TokenSource, logRetry func(string)) (int, []DuplicateRange, error) {
	attempts := &attemptTracker{TokenSource: tokens, logRetry: logRetry}
	client, err := sdk.New(endpoint, tokens.Host, sdk.WithTLSConfig(attempts.tlsConfig(true)))
	require.NoError(t, err)
	t.Cleanup(func() { client.Close() })
	unary, err := client.NewUnaryClientWithProvider(tokens.Table, attempts, sdk.WithUnaryJSON(), sdk.WithUnaryMaxPayloadBytes(maxBatchBytes), sdk.WithUnaryRecoveryRetries(unaryRecoveryRetries), sdk.WithUnaryRecoveryBackoff(time.Millisecond))
	require.NoError(t, err)
	return writeBatches(ctx, unary, attempts, endpoint, batches, func(string) {})
}

// TestWriteBatchesWithSDK checks the outcome of a failed batch against the SDK's
// real retries: the SDK reports only the last attempt's error.
func TestWriteBatchesWithSDK(t *testing.T) {
	batches := [][][]byte{{[]byte(`{"a":1}`)}, {[]byte(`{"a":2}`)}}
	for _, tc := range []struct {
		name                string
		answers             []func(context.Context) error
		refreshFails        bool
		written             int
		exitCode            int
		progress            WriteProgress
		wantRetryLines      []string
		wantMaybeDuplicated []DuplicateRange
	}{
		{
			name:    "all batches are written",
			written: 2,
		},
		{
			name:                "a retry then success may duplicate a batch",
			answers:             []func(context.Context) error{fail(codes.Unavailable), succeed},
			written:             2,
			wantRetryLines:      []string{"batch 1 of 2: attempt 2 of 5"},
			wantMaybeDuplicated: []DuplicateRange{{First: 1, Last: 1, Batch: 1}},
		},
		{
			// The server rejected the first attempt, so it did not write the batch.
			name:           "an auth rejection then success is retried with a new token and is not duplicated",
			answers:        []func(context.Context) error{fail(codes.Unauthenticated), succeed},
			written:        2,
			wantRetryLines: []string{"batch 1 of 2: attempt 2 of 5"},
		},
		{
			name:                "an auth rejection after an unavailable attempt keeps the duplicate range",
			answers:             []func(context.Context) error{fail(codes.Unavailable), fail(codes.Unauthenticated), succeed},
			written:             2,
			wantRetryLines:      []string{"batch 1 of 2: attempt 2 of 5", "batch 1 of 2: attempt 3 of 5"},
			wantMaybeDuplicated: []DuplicateRange{{First: 1, Last: 1, Batch: 1}},
		},
		{
			name: "success on the last attempt may duplicate a batch",
			answers: []func(context.Context) error{
				fail(codes.Unavailable),
				fail(codes.Unavailable),
				fail(codes.Unavailable),
				fail(codes.Unavailable),
				succeed,
			},
			written: 2,
			wantRetryLines: []string{
				"batch 1 of 2: attempt 2 of 5",
				"batch 1 of 2: attempt 3 of 5",
				"batch 1 of 2: attempt 4 of 5",
				"batch 1 of 2: attempt 5 of 5",
			},
			wantMaybeDuplicated: []DuplicateRange{{First: 1, Last: 1, Batch: 1}},
		},
		{
			name: "a batch that fails on every attempt is unknown",
			answers: []func(context.Context) error{
				fail(codes.Unavailable),
				fail(codes.Unavailable),
				fail(codes.Unavailable),
				fail(codes.Unavailable),
				fail(codes.Unavailable),
			},
			written:             1,
			exitCode:            ExitPartiallyWritten,
			progress:            WriteProgress{Failed: 1, Total: 2, Outcome: BatchUnknown},
			wantMaybeDuplicated: []DuplicateRange{{First: 1, Last: 1, Batch: 1}},
			wantRetryLines: []string{
				"batch 1 of 2: attempt 2 of 5",
				"batch 1 of 2: attempt 3 of 5",
				"batch 1 of 2: attempt 4 of 5",
				"batch 1 of 2: attempt 5 of 5",
			},
		},
		{
			name:           "a rejection after a retried attempt was not written",
			written:        1,
			answers:        []func(context.Context) error{fail(codes.Unavailable), fail(codes.InvalidArgument)},
			exitCode:       ExitPartiallyWritten,
			progress:       WriteProgress{Failed: 1, Total: 2, Outcome: BatchRejected},
			wantRetryLines: []string{"batch 1 of 2: attempt 2 of 5"},
		},
		{
			name:     "a first rejection was not written",
			written:  1,
			answers:  []func(context.Context) error{fail(codes.InvalidArgument)},
			exitCode: ExitPartiallyWritten,
			progress: WriteProgress{Failed: 1, Total: 2, Outcome: BatchRejected},
		},
		{
			name: "an auth rejection is retried once with a new token and stays rejected",
			answers: []func(context.Context) error{
				fail(codes.Unauthenticated),
				fail(codes.Unauthenticated),
			},
			exitCode:       ExitNotAuthorized,
			progress:       WriteProgress{Failed: 1, Total: 2, Outcome: BatchRejected},
			wantRetryLines: []string{"batch 1 of 2: attempt 2 of 5"},
		},
		{
			name: "a failed token refresh after an auth rejection was not written",
			answers: []func(context.Context) error{
				fail(codes.Unauthenticated),
			},
			refreshFails:   true,
			exitCode:       ExitCredentialsRejected,
			progress:       WriteProgress{Failed: 1, Total: 2, Outcome: BatchNotSent},
			wantRetryLines: []string{"batch 1 of 2: attempt 2 of 5"},
		},
		{
			name: "a failed token refresh after an unavailable attempt may have been written",
			answers: []func(context.Context) error{
				fail(codes.Unavailable),
				fail(codes.Unauthenticated),
			},
			refreshFails:   true,
			exitCode:       ExitCredentialsRejected,
			progress:       WriteProgress{Failed: 1, Total: 2, Outcome: BatchUnknown},
			wantRetryLines: []string{"batch 1 of 2: attempt 2 of 5", "batch 1 of 2: attempt 3 of 5"},
		},
		{
			name: "a failed token refresh after two unavailable attempts may duplicate the batch",
			answers: []func(context.Context) error{
				fail(codes.Unavailable),
				fail(codes.Unavailable),
				fail(codes.Unauthenticated),
			},
			refreshFails:        true,
			exitCode:            ExitCredentialsRejected,
			progress:            WriteProgress{Failed: 1, Total: 2, Outcome: BatchUnknown},
			wantRetryLines:      []string{"batch 1 of 2: attempt 2 of 5", "batch 1 of 2: attempt 3 of 5", "batch 1 of 2: attempt 4 of 5"},
			wantMaybeDuplicated: []DuplicateRange{{First: 1, Last: 1, Batch: 1}},
		},
		{
			name:     "an endpoint without Zerobus",
			answers:  []func(context.Context) error{fail(codes.Unimplemented)},
			exitCode: 1,
			progress: WriteProgress{Failed: 1, Total: 2, Outcome: BatchRejected},
		},
		{
			name:     "a rejected second batch is a partial write",
			answers:  []func(context.Context) error{succeed, fail(codes.NotFound)},
			written:  1,
			exitCode: ExitPartiallyWritten,
			progress: WriteProgress{Written: 1, Failed: 1, Total: 2, Outcome: BatchRejected},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			endpoint := startZerobusServer(t, tc.answers...)
			var retryLines []string
			written, maybeDuplicated, err := writeWithSDK(t, t.Context(), endpoint, batches, tc.refreshFails, func(line string) {
				retryLines = append(retryLines, line)
			})
			assert.Equal(t, tc.wantRetryLines, retryLines)
			assert.Equal(t, tc.wantMaybeDuplicated, maybeDuplicated)
			assert.Equal(t, tc.written, written)
			if tc.exitCode == 0 {
				require.NoError(t, err)
				return
			}
			exitErr, ok := errors.AsType[*ExitError](err)
			require.True(t, ok, "%v", err)
			assert.Equal(t, tc.exitCode, exitErr.Code, "%v", err)
			batchErr, ok := errors.AsType[*BatchesError](err)
			require.True(t, ok)
			assert.Equal(t, tc.wantMaybeDuplicated, batchErr.MaybeDuplicated)
			require.Len(t, batchErr.Failures, 1)
			failure := batchErr.Failures[0]
			assert.Equal(t, tc.progress.Written+1, failure.First)
			assert.Equal(t, tc.progress.Written+tc.progress.Failed, failure.Last)
			assert.Equal(t, tc.progress.Total, batchErr.TotalRecords)
			assert.Equal(t, tc.progress.Outcome, failure.Outcome)
			// The message has the server's text, but not the SDK's.
			assert.NotContains(t, err.Error(), "rpc error")
			assert.NotContains(t, err.Error(), "IngestRecords")
		})
	}
}

func TestWriteBatchesWithSDKWithoutConnection(t *testing.T) {
	// A port that was just closed refuses the connection.
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	endpoint := "https://" + lis.Addr().String()
	require.NoError(t, lis.Close())

	_, _, err = writeWithSDK(t, t.Context(), endpoint, [][][]byte{{[]byte(`{"a":1}`)}}, false, discardRetry)
	exitErr, ok := errors.AsType[*ExitError](err)
	require.True(t, ok, "%v", err)
	assert.Equal(t, ExitUnavailable, exitErr.Code)
	writeErr, ok := errors.AsType[*WriteError](err)
	require.True(t, ok)
	// Without a TLS connection, the batch was not sent, though the SDK retried it.
	assert.Equal(t, WriteProgress{Failed: 1, Total: 1, Outcome: BatchNotSent}, writeErr.Progress)
	assert.Contains(t, err.Error(), "could not connect to the Zerobus endpoint "+endpoint)
}

func TestWriteBatchesWithSDKInterrupted(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	endpoint := startZerobusServer(t, func(callCtx context.Context) error {
		// The batch reached the server; the user presses Ctrl-C.
		cancel()
		<-callCtx.Done()
		return callCtx.Err()
	})
	_, _, err := writeWithSDK(t, ctx, endpoint, [][][]byte{{[]byte(`{"a":1}`)}}, false, discardRetry)
	exitErr, ok := errors.AsType[*ExitError](err)
	require.True(t, ok, "%v", err)
	assert.Equal(t, ExitInterrupted, exitErr.Code)
	writeErr, ok := errors.AsType[*WriteError](err)
	require.True(t, ok)
	assert.Equal(t, WriteProgress{Failed: 1, Total: 1, Outcome: BatchUnknown}, writeErr.Progress)
	assert.EqualError(t, err, "record 1 failed, so it may or may not have been written: the command was interrupted. Check the table for record 1 before you run the command again: a new run can write it twice")
}

func TestWriteBatchesWithSDKInterruptedDuringTokenRefresh(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var tokenRequests atomic.Int32
	releaseTokenRequest := make(chan struct{})
	// Runs before tokenSrv.Close, which waits for the blocked handler, also
	// when a require in writeWithTokens fails.
	defer close(releaseTokenRequest)
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if tokenRequests.Add(1) == 1 {
			_, _ = fmt.Fprint(w, `{"access_token":"tok","expires_in":3600}`)
			return
		}
		// The retry is waiting for a token when the user presses Ctrl-C.
		cancel()
		<-releaseTokenRequest
	}))
	t.Cleanup(tokenSrv.Close)
	tokens := &TokenSource{Host: tokenSrv.URL, WorkspaceID: "1", Table: "c.s.t", Source: "profile P", Creds: Credentials{ClientID: "id", ClientSecret: "secret"}, HTTPClient: tokenSrv.Client()}
	endpoint := startZerobusServer(t, fail(codes.Unavailable), fail(codes.Unauthenticated))

	written, ranges, err := writeWithTokens(t, ctx, endpoint, [][][]byte{{[]byte(`{"a":1}`)}}, tokens, discardRetry)
	assert.Zero(t, written)
	assert.Empty(t, ranges)
	assert.Equal(t, int32(2), tokenRequests.Load())
	exitErr, ok := errors.AsType[*ExitError](err)
	require.True(t, ok, "%v", err)
	assert.Equal(t, ExitInterrupted, exitErr.Code)
	writeErr, ok := errors.AsType[*WriteError](err)
	require.True(t, ok)
	assert.Equal(t, WriteProgress{Failed: 1, Total: 1, Outcome: BatchUnknown}, writeErr.Progress)
}

// IngestUnary must connect through the attempt tracker: otherwise every server
// rejection reads as "could not connect".
func TestIngestUnaryReportsServerRejection(t *testing.T) {
	endpoint := startZerobusServer(t, fail(codes.InvalidArgument))
	tokens := startTokenServer(t, false)
	_, _, err := IngestUnary(t.Context(), endpoint, tokens.Host, tokens, []json.RawMessage{json.RawMessage(`{"a":1}`)}, true, discardRetry, func(string) {})
	exitErr, ok := errors.AsType[*ExitError](err)
	require.True(t, ok, "%v", err)
	assert.Equal(t, ExitInvalidInput, exitErr.Code)
	writeErr, ok := errors.AsType[*WriteError](err)
	require.True(t, ok)
	assert.Equal(t, WriteProgress{Failed: 1, Total: 1, Outcome: BatchRejected}, writeErr.Progress)
	assert.Contains(t, err.Error(), `(server message: "server says InvalidArgument")`)
}

// IngestUnary has no backoff option, so this test waits for the SDK's default
// backoff once.
func TestIngestUnaryReportsRetryAndDuplicateRange(t *testing.T) {
	endpoint := startZerobusServer(t, fail(codes.Unavailable), succeed)
	tokens := startTokenServer(t, false)
	var retryLines []string

	count, maybeDuplicated, err := IngestUnary(t.Context(), endpoint, tokens.Host, tokens, []json.RawMessage{json.RawMessage(`{"a":1}`)}, true, func(line string) {
		retryLines = append(retryLines, line)
	}, func(string) {})
	require.NoError(t, err)
	assert.Equal(t, 1, count)
	assert.Equal(t, []string{"batch 1 of 1: attempt 2 of 5"}, retryLines)
	assert.Equal(t, []DuplicateRange{{First: 1, Last: 1, Batch: 1}}, maybeDuplicated)
}

func TestIngestUnarySendsTheCLIUserAgent(t *testing.T) {
	var userAgent string
	endpoint := startZerobusServer(t, func(ctx context.Context) error {
		md, ok := metadata.FromIncomingContext(ctx)
		require.True(t, ok)
		userAgent = strings.Join(md.Get("user-agent"), " ")
		return nil
	})
	tokens := startTokenServer(t, false)

	ctx := useragent.InContext(t.Context(), "ingest-test", "1")

	_, _, err := IngestUnary(ctx, endpoint, tokens.Host, tokens, []json.RawMessage{json.RawMessage(`{"a":1}`)}, true, discardRetry, func(string) {})
	require.NoError(t, err)
	assert.Contains(t, userAgent, useragent.FromContext(ctx))
}
