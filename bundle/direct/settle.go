package direct

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/retries"
)

// defaultSettleTimeout bounds a settle of a resource without settle_timeout, when
// DATABRICKS_BUNDLE_RESOURCE_MAX_WAIT doesn't. A resource the backend keeps pending leaves nothing
// to do but wait; this only keeps a stuck one from holding the deploy forever. 24h is what
// `bundle run` allows a job run (bundle/run/jobs.go).
const defaultSettleTimeout = 24 * time.Hour

// settleTimeout is how long a settle polls: the resource's settle_timeout, or defaultSettleTimeout.
// With DATABRICKS_BUNDLE_RESOURCE_MAX_WAIT set, its cap (WaitCapped) bounds the wait instead,
// longer or shorter than settle_timeout, so the poll only keeps the default as a ceiling. A poll
// limit equal to the cap would race it, and a poll that ran out first would fail the deploy where
// the cap warns.
func (d *DeploymentUnit) settleTimeout() time.Duration {
	if d.MaxWait > 0 {
		return defaultSettleTimeout
	}
	return d.resourceSettleTimeout()
}

// resourceSettleTimeout is the resource's settle_timeout, or defaultSettleTimeout.
func (d *DeploymentUnit) resourceSettleTimeout() time.Duration {
	if t := d.Adapter.ResourceConfig().SettleTimeout; t > 0 {
		return t
	}
	return defaultSettleTimeout
}

// settle reads the resource until its Status leaves StatusPending, under MaxWait like any wait,
// and returns the remote state of the last read (nil if the wait was skipped or cut short). It
// starts from known, the remote state the create or update returned, when there is one. A read
// that fails with a transient error restarts the wait, a bounded number of times.
func (d *DeploymentUnit) settle(ctx context.Context, id string, known any, description string) (remoteState any, waited bool, err error) {
	if !d.Adapter.HasStatus() {
		return nil, false, errors.New("internal error: the resource reported it is pending, but has no Status")
	}
	// A failure already in hand, from the create's response or the plan's read, is reported even
	// when MaxWait skips the wait: otherwise a failed resource would be reported as created, and
	// then as unchanged.
	if known != nil {
		switch status, statusErr := d.Adapter.Status(ctx, known); status {
		case dresources.StatusFailed:
			return nil, false, statusErr
		case dresources.StatusDeleting:
			return nil, false, errors.New("it is being deleted")
		case dresources.StatusReady, dresources.StatusPending:
		}
	}
	remoteState, waited, err = dresources.WaitCapped(dresources.WithResourceMaxWait(ctx, d.MaxWait), description, func(ctx context.Context) (any, error) {
		remote, err := retry.With(ctx, retry.IsTransientRead, func(ctx context.Context) (any, error) {
			var last any
			_, err := retry.Poll(ctx, d.settleTimeout(), func(ctx context.Context) (*struct{}, *retries.Err) {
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

// waitDeleted reads the resource until it is gone or its Status is no longer StatusDeleting, for up
// to its settle_timeout. A create that comes after it then has the name to itself. MaxWait does
// not cap it: a create that skipped it would only fail.
func (d *DeploymentUnit) waitDeleted(ctx context.Context, id string) error {
	_, err := retry.With(ctx, retry.IsTransientRead, func(ctx context.Context) (struct{}, error) {
		_, err := retry.Poll(ctx, d.resourceSettleTimeout(), func(ctx context.Context) (*struct{}, *retries.Err) {
			remote, err := d.Adapter.DoRead(ctx, id)
			if apierr.IsMissing(err) {
				return &struct{}{}, nil
			}
			if err != nil {
				return nil, retries.Halt(err)
			}
			status, _ := d.Adapter.Status(ctx, remote)
			switch status {
			case dresources.StatusDeleting:
				return nil, retries.Continues("still being deleted")
			case dresources.StatusReady, dresources.StatusPending, dresources.StatusFailed:
			}
			return &struct{}{}, nil
		})
		return struct{}{}, err
	})
	if err != nil {
		return fmt.Errorf("waiting for id=%s to be deleted: %w", id, err)
	}
	return nil
}

// maxNameReleases bounds how often a create is repeated after waiting for a resource being deleted
// that held the name: the backend can hold a name briefly after the resource is gone.
const maxNameReleases = 3

// waitNameReleased reports whether err rejected a create because the name is taken by a resource
// being deleted, after waiting for that resource to be gone, so the create can be repeated. Only a
// resource with a name_field can tell. A read at the name that finds nothing counts as the name
// freed once, and again only after this unit waited for a deletion (nameFreed). Any other err, a
// resource that holds the name and is not being deleted, or a read that fails, leaves err as the
// create's result. A wait that fails returns its error, which replaces err.
//
// released counts the repeats so far. Before each, it pauses a little longer, as the backend can
// hold the name for a moment after a read finds the resource gone, and logs the usual retry
// warning, whether or not it had to wait for a deletion.
func (d *DeploymentUnit) waitNameReleased(ctx context.Context, newState any, err error, released int) (bool, error) {
	name := d.Adapter.Name(newState)
	if name == "" || !dresources.IsAlreadyExists(err) {
		return false, nil
	}
	remote, readErr := d.Adapter.DoRead(ctx, name)
	switch {
	case apierr.IsMissing(readErr):
		// Gone since the create was rejected: the backend can hold a name for a moment after a
		// deletion, which may be one under another key of this deploy. That is worth one repeat; more
		// only after a deletion this unit waited for (nameFreed), since what holds the name may be no
		// such resource, as a table that holds a volume's name, and each repeat fails the same way.
		// The cost: after a deletion this unit did not wait for, a name the backend holds past the
		// repeat fails the create, and the next deploy creates it. That deletion can be under
		// another key of this deploy (a key rename; it runs in another unit), a 'bundle destroy'
		// just before, or one outside the bundle.
		if released > 0 && !d.nameFreed {
			return false, nil
		}
	case readErr != nil:
		return false, nil //nolint:nilerr // The create's rejection stays its result; the read only decides whether to repeat it.
	default:
		if status, _ := d.Adapter.Status(ctx, remote); status != dresources.StatusDeleting {
			return false, nil
		}
		// Said before the wait, which can be long. The "retrying after" prefix is what the test
		// harness filters, as for the warning that follows.
		log.Warnf(ctx, "retrying after the resource being deleted that holds its name is gone (waiting up to %s)", d.resourceSettleTimeout())
		if err := d.waitDeleted(ctx, name); err != nil {
			return false, err
		}
		d.nameFreed = true
	}
	if err := retry.PauseFor(ctx, err, retry.Interval(ctx, time.Second<<released)); err != nil {
		return false, err
	}
	return true, nil
}
