package direct

import (
	"context"
	"errors"
	"time"

	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/databricks-sdk-go/retries"
)

// settleTimeout bounds a settle when DATABRICKS_BUNDLE_RESOURCE_MAX_WAIT doesn't. A resource the
// backend keeps pending leaves nothing to do but wait; this only keeps a stuck one from holding
// the deploy forever. 24h is what `bundle run` allows a job run (bundle/run/jobs.go).
const settleTimeout = 24 * time.Hour

// settle reads the resource until its Status leaves StatusPending, under MaxWait like any wait,
// and returns the remote state of the last read (nil if the wait was skipped or cut short). It
// starts from known, the remote state the create or update returned, when there is one. A read
// that fails with a transient error restarts the wait, a bounded number of times.
func (d *DeploymentUnit) settle(ctx context.Context, id string, known any, description string) (remoteState any, waited bool, err error) {
	if !d.Adapter.HasStatus() {
		return nil, false, errors.New("internal error: the resource reported it is pending, but has no Status")
	}
	remoteState, waited, err = dresources.WaitCapped(dresources.WithResourceMaxWait(ctx, d.MaxWait), description, func(ctx context.Context) (any, error) {
		remote, err := retry.With(ctx, retry.IsTransientRead, func(ctx context.Context) (any, error) {
			var last any
			_, err := retries.Poll(ctx, settleTimeout, func() (*struct{}, *retries.Err) {
				remote := known
				known = nil
				if remote == nil {
					var readErr error
					remote, readErr = d.Adapter.DoRead(ctx, id)
					if readErr != nil {
						return nil, retries.Halt(readErr)
					}
				}
				status, err := d.Adapter.Status(ctx, remote)
				switch status {
				case dresources.StatusReady:
				case dresources.StatusPending:
					return nil, retries.Continues("still " + status.String())
				case dresources.StatusFailed:
					return nil, retries.Halt(err)
				case dresources.StatusDeleting:
					return nil, retries.Halt(errors.New("it is being deleted"))
				}
				last = remote
				return &struct{}{}, nil
			})
			return last, err
		})
		return remote, err
	})
	return remoteState, waited, err
}
