package httptransport

import (
	"context"
	"net/http"
)

// ResourceKeyHeader holds the key of the bundle node a request belongs to, such as
// resources.jobs.foo. Only the direct engine's debug mode sets it (bundle/direct.ResourceHeaderEnv),
// so that a test server can tell which node each request belongs to.
const ResourceKeyHeader = "X-Databricks-Bundle-Resource"

type resourceKeyKey struct{}

// WithResourceKey returns a copy of ctx with the given resource key. Requests sent with that
// context carry the key in ResourceKeyHeader.
func WithResourceKey(ctx context.Context, key string) context.Context {
	return context.WithValue(ctx, resourceKeyKey{}, key)
}

// ResourceKey returns the resource key in ctx, or "" if there is none.
func ResourceKey(ctx context.Context) string {
	key, _ := ctx.Value(resourceKeyKey{}).(string)
	return key
}

// ResourceKeyHeaders wraps base. If a request's context has a resource key, the wrapper sets
// ResourceKeyHeader to it. A nil base means http.DefaultTransport.
func ResourceKeyHeaders(base http.RoundTripper) http.RoundTripper {
	return &resourceKeyTransport{base: base}
}

type resourceKeyTransport struct {
	base http.RoundTripper
}

func (t *resourceKeyTransport) Unwrap() http.RoundTripper {
	return t.base
}

func (t *resourceKeyTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	base := t.base
	if base == nil {
		base = http.DefaultTransport
	}
	if key := ResourceKey(req.Context()); key != "" {
		// A RoundTripper must not modify the request it was given.
		req = req.Clone(req.Context())
		req.Header.Set(ResourceKeyHeader, key)
	}
	return base.RoundTrip(req)
}
