package sdkgoparity

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/databricks/cli/libs/sdkgo"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/databricks/sdk-go/options/client"
	"github.com/stretchr/testify/require"
)

// recordedRequest is a request as the server received it. Path and Query are the raw bytes
// of the request target, before and after its "?".
type recordedRequest struct {
	Method string
	Path   string
	Query  string
	Header http.Header
	Body   []byte
}

// recorder is a server that records each request and answers it with an empty JSON object.
type recorder struct {
	*httptest.Server

	mu       sync.Mutex
	requests []recordedRequest
}

func newRecorder(t *testing.T) *recorder {
	r := &recorder{}
	r.Server = httptest.NewServer(http.HandlerFunc(r.serve))
	t.Cleanup(r.Close)
	return r
}

func (r *recorder) serve(w http.ResponseWriter, req *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	// Config resolution asks for the host's metadata, which no call under test makes.
	if strings.HasPrefix(req.URL.Path, "/.well-known/") {
		_, _ = w.Write([]byte(`{}`))
		return
	}
	body, _ := io.ReadAll(req.Body)
	header := req.Header.Clone()
	// The server moves Host and Transfer-Encoding out of the header into fields.
	header.Set("Host", req.Host)
	if len(req.TransferEncoding) > 0 {
		header.Set("Transfer-Encoding", strings.Join(req.TransferEncoding, ","))
	}
	path, query, _ := strings.Cut(req.RequestURI, "?")
	r.mu.Lock()
	r.requests = append(r.requests, recordedRequest{
		Method: req.Method,
		Path:   path,
		Query:  query,
		Header: header,
		Body:   body,
	})
	r.mu.Unlock()
	_, _ = w.Write([]byte(`{}`))
}

// record runs call and returns the requests it made.
func (r *recorder) record(call func()) []recordedRequest {
	r.mu.Lock()
	r.requests = nil
	r.mu.Unlock()
	call()
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.requests
}

// noLoader keeps a test config from reading the environment or a config file.
type noLoader struct{}

func (noLoader) Name() string                   { return "none" }
func (noLoader) Configure(*config.Config) error { return nil }

// clients holds the clients of both SDKs, pointed at one recorder.
type clients struct {
	workspace *databricks.WorkspaceClient
	account   *databricks.AccountClient

	workspaceOptions []client.Option
	accountOptions   []client.Option

	// sdkGo caches the sdk-go clients by package path, apart for workspace and account.
	sdkGo map[string]any
}

func newClients(t *testing.T, server *recorder) *clients {
	newConfig := func() *config.Config {
		return &config.Config{
			Host:  server.URL,
			Token: "test-token",
			// The classic default of 15 requests a second would slow the run down.
			RateLimitPerSecond: 1_000_000,
			Loaders:            []config.Loader{noLoader{}},
		}
	}
	workspaceConfig := newConfig()
	workspaceConfig.WorkspaceID = "1234567890"
	w, err := databricks.NewWorkspaceClient((*databricks.Config)(workspaceConfig))
	require.NoError(t, err)

	accountConfig := newConfig()
	accountConfig.AccountID = "test-account"
	// Outside tests, only an accounts host makes an account client.
	accountConfig.WithTesting()
	a, err := databricks.NewAccountClient((*databricks.Config)(accountConfig))
	require.NoError(t, err)

	workspaceOptions, err := sdkgo.Options(w.Config)
	require.NoError(t, err)
	accountOptions, err := sdkgo.Options(a.Config)
	require.NoError(t, err)
	return &clients{
		workspace:        w,
		account:          a,
		workspaceOptions: workspaceOptions,
		accountOptions:   accountOptions,
		sdkGo:            map[string]any{},
	}
}

// sdkGoClient returns the sdk-go client of package pkg, configured as the classic client
// of a workspace or an account.
func (c *clients) sdkGoClient(ctx context.Context, pkg string, account bool) (any, error) {
	key := pkg
	opts := c.workspaceOptions
	if account {
		key = "account " + pkg
		opts = c.accountOptions
	}
	if v, ok := c.sdkGo[key]; ok {
		return v, nil
	}
	newClient, ok := sdkGoClients[pkg]
	if !ok {
		return nil, errNoClient
	}
	v, err := newClient(ctx, opts...)
	if err != nil {
		return nil, err
	}
	c.sdkGo[key] = v
	return v, nil
}
