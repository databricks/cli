package httptransport

import (
	"context"
	"net/http"
)

type transportKey struct{}

// WithTransport attaches an http.RoundTripper to ctx so the workspace and bundle
// SDK clients built from ctx route through it instead of the network.
func WithTransport(ctx context.Context, rt http.RoundTripper) context.Context {
	return context.WithValue(ctx, transportKey{}, rt)
}

// FromContext returns the http.RoundTripper attached to ctx via [WithTransport], or nil.
func FromContext(ctx context.Context) http.RoundTripper {
	if ctx == nil {
		return nil
	}
	rt, _ := ctx.Value(transportKey{}).(http.RoundTripper)
	return rt
}
