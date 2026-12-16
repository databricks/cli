package sdkgo

import "context"

type responseKey struct{}

// WithResponse returns a context under which the modular constructor of a command that
// renders the response of its one call stores that response in *dst. An override that
// wraps the command's RunE sets this context to read the response, as a classic override
// reads it by wrapping the service of the context's client.
func WithResponse[T any](ctx context.Context, dst **T) context.Context {
	return context.WithValue(ctx, responseKey{}, dst)
}

// RecordResponse stores response in the destination of type **T that WithResponse put
// in ctx, if any.
func RecordResponse[T any](ctx context.Context, response *T) {
	if dst, ok := ctx.Value(responseKey{}).(**T); ok {
		*dst = response
	}
}
