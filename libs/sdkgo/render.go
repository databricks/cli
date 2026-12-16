package sdkgo

import (
	"context"

	"github.com/databricks/cli/libs/cmdio"
)

type responseKey struct{}

// WithResponse returns ctx with dst, where Render stores the response of a generated
// modular command. An override hook runs the command's RunE on this context to read the
// response once RunE returns, since RunE builds its sdk-go client itself.
func WithResponse[T any](ctx context.Context, dst **T) context.Context {
	return context.WithValue(ctx, responseKey{}, dst)
}

// Render renders response, the response of a generated modular command, with sorted keys,
// and stores it in the destination of its type that WithResponse put in ctx, if any.
func Render[T any](ctx context.Context, response *T) error {
	if dst, ok := ctx.Value(responseKey{}).(**T); ok {
		*dst = response
	}
	return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
}
