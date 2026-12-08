package airio

import (
	"context"

	"github.com/databricks/cli/libs/cmdio"
)

// WithSpinner runs fn, showing an stderr spinner labeled msg when show is true.
// The spinner auto-degrades to nothing on a non-interactive terminal; show is
// false in JSON mode so the stdout envelope stream stays clean.
func WithSpinner(ctx context.Context, show bool, msg string, fn func() error) error {
	if !show {
		return fn()
	}
	sp := cmdio.NewSpinner(ctx)
	sp.Update(msg)
	defer sp.Close()
	return fn()
}
