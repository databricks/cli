package direct

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	bundleenv "github.com/databricks/cli/bundle/env"
	"github.com/databricks/cli/libs/dagrun"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/retries"
	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestResourceMaxWait(t *testing.T) {
	tests := []struct {
		name    string
		value   string
		set     bool
		want    time.Duration
		wantErr string
	}{
		{name: "unset", want: maxWaitUnset},
		{name: "seconds", value: "90", set: true, want: 90 * time.Second},
		{name: "zero does not wait", value: "0", set: true, want: 0},
		{name: "typo", value: "6O", set: true, wantErr: `invalid DATABRICKS_BUNDLE_RESOURCE_MAX_WAIT="6O"`},
		{name: "negative", value: "-5", set: true, wantErr: `invalid DATABRICKS_BUNDLE_RESOURCE_MAX_WAIT="-5"`},
		{name: "duration syntax is not accepted", value: "1m", set: true, wantErr: `invalid DATABRICKS_BUNDLE_RESOURCE_MAX_WAIT="1m"`},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			if tc.set {
				ctx = env.Set(ctx, bundleenv.ResourceMaxWaitVariable, tc.value)
			}

			got, err := resourceMaxWait(ctx)
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

// TestWaitCappedAbandonsPoll covers the shape produced by retries.Poll, which every resource
// wait goes through: the parent deadline wins over the resource's own timeout and surfaces as
// ErrTimedOut rather than a context error.
func TestWaitCappedAbandonsPoll(t *testing.T) {
	polls := 0
	_, err := waitCapped(t.Context(), 50*time.Millisecond, "test resource", func(ctx context.Context) (any, error) {
		return retries.Poll(ctx, time.Hour, func() (*struct{}, *retries.Err) {
			polls++
			return nil, retries.Continues("still provisioning")
		})
	})

	require.NoError(t, err)
	assert.Positive(t, polls)
}

// TestWaitCappedAbandonsBareContextError covers the other shape: retry.With returns ctx.Err()
// directly when the cap lands while it sleeps between transient-error retries.
func TestWaitCappedAbandonsBareContextError(t *testing.T) {
	_, err := waitCapped(t.Context(), 20*time.Millisecond, "test resource", waitForCtx)
	require.NoError(t, err)
}

// The SDK's rate limiter, which the deployment's resources share, fails a request that would
// wait for it past a deadline at once. The cap cuts the request off before it is sent instead.
func TestWaitCappedAbandonsRateLimitedRequest(t *testing.T) {
	server := testserver.New(t)
	var calls atomic.Int32
	server.Handle("GET", "/api/2.0/preview/scim/v2/Me", func(req testserver.Request) any {
		calls.Add(1)
		return iam.User{UserName: "tester"}
	})
	w, err := databricks.NewWorkspaceClient(&databricks.Config{
		Host:  server.URL,
		Token: "testtoken",
		// After the first request, the next one waits a second for the limiter.
		RateLimitPerSecond: 1,
	})
	require.NoError(t, err)
	_, err = w.CurrentUser.Me(t.Context(), iam.MeRequest{})
	require.NoError(t, err)

	_, err = waitCapped(t.Context(), 50*time.Millisecond, "test resource", func(ctx context.Context) (any, error) {
		return w.CurrentUser.Me(ctx, iam.MeRequest{})
	})
	require.NoError(t, err)
	assert.Equal(t, int32(1), calls.Load())
}

// The HTTP client reports the cap's cause, not context.Canceled, for a request the cap cuts
// off.
func TestWaitCappedAbandonsRequestInFlight(t *testing.T) {
	// Not testserver: its cleanup must not run while a handler that is still finishing after
	// the client gave up uses the server's state. httptest's Close waits for handlers.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/2.0/preview/scim/v2/Me" {
			<-r.Context().Done()
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(server.Close)
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "testtoken"})
	require.NoError(t, err)
	// A cap that doesn't cut the request off fails the test instead of hanging it.
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	_, err = waitCapped(ctx, 50*time.Millisecond, "test resource", func(ctx context.Context) (any, error) {
		user, err := w.CurrentUser.Me(ctx, iam.MeRequest{})
		assert.ErrorIs(t, err, errMaxWaitReached)
		return user, err
	})
	require.NoError(t, err)
}

// When the cap ends the SDK's backoff before it retries a 503, the SDK returns the 503.
func TestWaitCappedAbandonsRetriedRequest(t *testing.T) {
	server := testserver.New(t)
	server.Handle("GET", "/api/2.0/preview/scim/v2/Me", func(req testserver.Request) any {
		return testserver.Response{StatusCode: http.StatusServiceUnavailable, Body: map[string]string{"error_code": "TEMPORARILY_UNAVAILABLE", "message": "busy"}}
	})
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "testtoken"})
	require.NoError(t, err)

	// The SDK's first backoff is a second.
	_, err = waitCapped(t.Context(), 200*time.Millisecond, "test resource", func(ctx context.Context) (any, error) {
		user, err := w.CurrentUser.Me(ctx, iam.MeRequest{})
		assert.ErrorIs(t, err, apierr.ErrTemporarilyUnavailable)
		return user, err
	})
	require.NoError(t, err)
}

func TestWaitCappedPropagatesFailure(t *testing.T) {
	sentinel := errors.New("index failed to provision")

	_, err := waitCapped(t.Context(), time.Minute, "test resource", func(ctx context.Context) (any, error) {
		return retries.Poll(ctx, time.Hour, func() (*struct{}, *retries.Err) {
			return nil, retries.Halt(sentinel)
		})
	})

	require.ErrorIs(t, err, sentinel)
}

// TestWaitCappedPropagatesCancellation asserts the cap does not swallow the deployment being
// canceled or timing out as a whole, which would carry on past the user's interrupt.
func TestWaitCappedPropagatesCancellation(t *testing.T) {
	t.Run("canceled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		_, err := waitCapped(ctx, time.Minute, "test resource", waitForCtx)
		require.ErrorIs(t, err, context.Canceled)
	})

	t.Run("parent deadline", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
		defer cancel()

		// Cap is longer than the parent deadline, so the parent is what expires.
		_, err := waitCapped(ctx, time.Minute, "test resource", waitForCtx)
		require.ErrorIs(t, err, context.DeadlineExceeded)
	})
}

func TestWaitCappedUnsetAddsNoDeadline(t *testing.T) {
	_, err := waitCapped(t.Context(), maxWaitUnset, "test resource", func(ctx context.Context) (struct{}, error) {
		_, ok := ctx.Deadline()
		assert.False(t, ok, "unset cap must not impose a deadline")
		return struct{}{}, nil
	})
	require.NoError(t, err)
}

func TestWaitCappedZeroDoesNotWait(t *testing.T) {
	called := false
	_, err := waitCapped(t.Context(), 0, "test resource", func(ctx context.Context) (struct{}, error) {
		called = true
		return struct{}{}, nil
	})
	require.NoError(t, err)
	assert.False(t, called, "a zero cap must not call the wait at all")
}

// waitForCtx blocks until the context is done and reports its error, standing in for a wait
// that never observes its resource becoming ready.
func waitForCtx(ctx context.Context) (struct{}, error) {
	<-ctx.Done()
	return struct{}{}, ctx.Err()
}

func TestHasBlockingDependents(t *testing.T) {
	const index = "resources.vector_search_indexes.foo"

	tests := []struct {
		name  string
		edges []string
		want  bool
	}{
		{name: "no dependents", want: false},
		{name: "grants child does not block", edges: []string{index + ".grants"}, want: false},
		{name: "permissions child does not block", edges: []string{index + ".permissions"}, want: false},
		{name: "another resource blocks", edges: []string{"resources.jobs.bar"}, want: true},
		{
			name:  "child and resource together",
			edges: []string{index + ".grants", "resources.jobs.bar"},
			want:  true,
		},
		{
			// A sibling sharing a name prefix is not a child, so it must still block.
			name:  "name-prefixed sibling blocks",
			edges: []string{"resources.vector_search_indexes.foobar"},
			want:  true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			g := dagrun.NewGraph()
			g.AddNode(index)
			for _, to := range tc.edges {
				g.AddDirectedEdge(index, to, "label")
			}
			assert.Equal(t, tc.want, hasBlockingDependents(g, index))
		})
	}
}
