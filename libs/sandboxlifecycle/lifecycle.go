package sandboxlifecycle

import (
	"context"
	"fmt"
	"time"

	"github.com/databricks/databricks-sdk-go/retries"

	sdk "github.com/databricks/databricks-sdk-go/service/sandbox"
)

// LifecycleAPI is the subset needed to observe and start a sandbox.
type LifecycleAPI interface {
	GetSandbox(context.Context, sdk.GetSandboxRequest) (*sdk.Sandbox, error)
	StartSandbox(context.Context, sdk.StartSandboxRequest) (*sdk.Sandbox, error)
}

// WaitOptions lets create wait without restarting a failed provision.
type WaitOptions struct {
	// Initial reuses an observation the caller already fetched.
	Initial        *sdk.Sandbox
	StartIfStopped bool
	OnProgress     func(*sdk.Sandbox)
}

// WaitForRunning shares readiness and start transitions across lifecycle and SSH commands.
func WaitForRunning(ctx context.Context, api LifecycleAPI, name string, opts WaitOptions) (*sdk.Sandbox, error) {
	current := opts.Initial
	if current != nil && current.Status != nil && current.Status.State == sdk.SandboxStateSandboxStatePending {
		current = nil
	}
	started, progressed := false, false
	result, err := retries.Poll(ctx, 10*time.Minute, func() (*sdk.Sandbox, *retries.Err) {
		if err := ctx.Err(); err != nil {
			return nil, retries.Halt(err)
		}
		if current == nil {
			var err error
			current, err = api.GetSandbox(ctx, sdk.GetSandboxRequest{Name: name})
			if err != nil {
				return nil, retries.Halt(err)
			}
		}
		if current.Status == nil {
			return nil, retries.Halt(fmt.Errorf("sandbox %s has no runtime status", name))
		}
		switch current.Status.State {
		case sdk.SandboxStateSandboxStateRunning:
			return current, nil
		case sdk.SandboxStateSandboxStateStopped:
			if !opts.StartIfStopped || (started && progressed) {
				return nil, retries.Halt(fmt.Errorf("sandbox %s stopped before becoming ready", name))
			}
			if !started {
				sb, err := api.StartSandbox(ctx, sdk.StartSandboxRequest{Name: name})
				if err != nil {
					return nil, retries.Halt(err)
				}
				started = true
				if sb.Status != nil && sb.Status.State == sdk.SandboxStateSandboxStateRunning {
					return sb, nil
				}
			}
		case sdk.SandboxStateSandboxStateStopping, sdk.SandboxStateSandboxStatePending:
			progressed = started
		default:
			return nil, retries.Halt(fmt.Errorf("sandbox %s has unsupported state %q", name, current.Status.State))
		}
		if opts.OnProgress != nil {
			opts.OnProgress(current)
		}
		current = nil
		return nil, retries.Continues("waiting for sandbox " + name + " to be running")
	})
	if err != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return result, err
}
