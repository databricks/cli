package sandbox

import (
	"context"
	"fmt"
	"time"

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
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	current := opts.Initial
	initial := current != nil
	started, progressed := false, false
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if current == nil {
			var err error
			current, err = api.GetSandbox(ctx, sdk.GetSandboxRequest{Name: name})
			if err != nil {
				return nil, err
			}
		}
		if current.Status == nil {
			return nil, fmt.Errorf("sandbox %s has no runtime status", name)
		}
		switch current.Status.State {
		case sdk.SandboxStateSandboxStateRunning:
			return current, nil
		case sdk.SandboxStateSandboxStateStopped:
			if !opts.StartIfStopped || (started && progressed) {
				return nil, fmt.Errorf("sandbox %s stopped before becoming ready", name)
			}
			// A start acknowledgement can precede the observable state transition.
			if !started {
				result, err := api.StartSandbox(ctx, sdk.StartSandboxRequest{Name: name})
				if err != nil {
					return nil, err
				}
				started = true
				if result.Status != nil && result.Status.State == sdk.SandboxStateSandboxStateRunning {
					return result, nil
				}
				current = nil
				continue
			}
		case sdk.SandboxStateSandboxStateStopping, sdk.SandboxStateSandboxStatePending:
			progressed = started
		default:
			return nil, fmt.Errorf("sandbox %s has unsupported state %q", name, current.Status.State)
		}
		if opts.OnProgress != nil {
			opts.OnProgress(current)
		}
		current = nil
		if initial {
			initial = false
			continue
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Second):
		}
	}
}
