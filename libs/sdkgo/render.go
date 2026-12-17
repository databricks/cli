package sdkgo

import (
	"context"
	"fmt"

	"github.com/databricks/cli/libs/cmdio"
)

type responseKey struct{}

// WithResponse returns ctx with dst, where Render stores the response of a generated
// modular command. An override hook runs the command's RunE on this context to read the
// response once RunE returns, since RunE builds its sdk-go client itself. Only a command
// that renders its method's response as is calls Render: one that waits, lists or
// returns no response leaves dst nil.
func WithResponse[T any](ctx context.Context, dst **T) context.Context {
	return context.WithValue(ctx, responseKey{}, dst)
}

// Render renders response, the method's response that a generated modular command
// renders as is, with sorted keys, and stores it in the destination that WithResponse put
// in ctx, if any. It fails before
// rendering when that destination is of another type, which the compiler can't catch.
func Render[T any](ctx context.Context, response *T) error {
	if v := ctx.Value(responseKey{}); v != nil {
		dst, ok := v.(**T)
		if !ok {
			return fmt.Errorf("the destination of sdkgo.WithResponse is a %T, not a %T",
				v, &response)
		}
		*dst = response
	}
	return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
}
