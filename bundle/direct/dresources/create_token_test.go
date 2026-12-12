package dresources

import (
	"bytes"
	"io"
	"math"
	"net/http"
	"sync"
	"testing"

	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// loseFirstCreate lets the first POST to path reach the server, keeps the response body, and
// answers the client with a 504 instead, as when the backend applied the request and the gateway
// timed out.
type loseFirstCreate struct {
	path string

	mu   sync.Mutex
	lost []byte
	sent int
}

func (l *loseFirstCreate) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil || req.Method != http.MethodPost || req.URL.Path != l.path {
		return resp, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sent++
	if l.sent > 1 {
		return resp, nil
	}
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		return nil, err
	}
	l.lost = body
	return &http.Response{
		StatusCode: http.StatusGatewayTimeout,
		Status:     "504 Gateway Timeout",
		Header:     http.Header{"Content-Type": []string{"text/plain"}},
		Body:       io.NopCloser(bytes.NewReader([]byte("upstream request timeout"))),
		Request:    req,
	}, nil
}

// TestTokenCreateGetsTheResourceOfTheLostRequest checks that a create repeated with its idempotency
// token after an applied request lost its response ends with the resource that request created, so
// the deploy does not leave a second run or set behind.
func TestTokenCreateGetsTheResourceOfTheLostRequest(t *testing.T) {
	for resourceType, path := range map[string]string{
		"job_runs":             "/api/2.2/jobs/run-now",
		"materialization_sets": "/api/2.0/feature-engineering/materialization-sets",
	} {
		t.Run(resourceType, func(t *testing.T) {
			ctx := env.Set(t.Context(), retry.IntervalMsVariable, "1")
			server := testserver.New(t)
			testserver.AddDefaultHandlers(server)
			transport := &loseFirstCreate{path: path}
			client, err := databricks.NewWorkspaceClient(&databricks.Config{
				Host:               server.URL,
				Token:              "testtoken",
				RateLimitPerSecond: math.MaxInt,
				HTTPTransport:      transport,
			})
			require.NoError(t, err)
			adapter, err := NewAdapter(SupportedResources[resourceType], resourceType, client)
			require.NoError(t, err)
			state := prepareTestState(t, resourceType, adapter, client)

			id, _, err := adapter.DoCreate(ctx, state)
			require.NoError(t, err)
			assert.Equal(t, 2, transport.sent, "the create is sent again after the lost response")
			require.NotEmpty(t, transport.lost)
			assert.Contains(t, string(transport.lost), id, "DoCreate returned %s, not what the lost request created: %s", id, transport.lost)
		})
	}
}
