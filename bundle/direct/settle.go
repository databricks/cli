package direct

import (
	"context"
	"errors"

	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/databricks-sdk-go/retries"
)

// settle reads the resource until its Status leaves StatusPending, under MaxWait like any wait,
// and returns the remote state of the last read (nil if the wait was skipped or cut short). A
// read that fails with a transient error restarts the wait, a bounded number of times. A resource
// without settle_timeout is not read.
func (d *DeploymentUnit) settle(ctx context.Context, id, description string) (remoteState any, waited bool, err error) {
	if !d.Adapter.Settles() {
		return nil, true, nil
	}
	timeout := d.Adapter.ResourceConfig().SettleTimeout
	remoteState, waited, err = dresources.WaitCapped(dresources.WithResourceMaxWait(ctx, d.MaxWait), description, func(ctx context.Context) (any, error) {
		remote, err := retry.With(ctx, retry.IsTransientRead, func(ctx context.Context) (any, error) {
			var last any
			_, err := retries.Poll(ctx, timeout, func() (*struct{}, *retries.Err) {
				remote, err := d.Adapter.DoRead(ctx, id)
				if err != nil {
					return nil, retries.Halt(err)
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
