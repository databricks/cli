package sandboxlifecycle

import (
	"cmp"
	"context"
	"fmt"
	"time"

	"github.com/databricks/databricks-sdk-go/retries"

	sdk "github.com/databricks/databricks-sdk-go/service/sandbox"
)

const (
	defaultWaitTimeout = 10 * time.Minute

	// A start usually reaches RUNNING within a few seconds, so polling every 250 ms at first
	// avoids most of the SDK's 1 s+ backoff. Later polls use that backoff, which keeps long
	// waits well inside the service's per-workspace rate limit.
	fastPollInterval = 250 * time.Millisecond
	fastPollWindow   = 3 * time.Second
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
	// Timeout bounds the whole wait. Zero means 10 minutes.
	Timeout time.Duration
}

// WaitForRunning shares readiness and start transitions across lifecycle and SSH commands.
func WaitForRunning(ctx context.Context, api LifecycleAPI, name string, opts WaitOptions) (*sdk.Sandbox, error) {
	w := &waiter{api: api, name: name, opts: opts, current: opts.Initial}
	if w.current != nil && w.current.Status != nil && w.current.Status.State == sdk.SandboxStateSandboxStatePending {
		w.current = nil
	}
	timeout := cmp.Or(opts.Timeout, defaultWaitTimeout)
	deadline := time.Now().Add(timeout)

	fastUntil := time.Now().Add(min(fastPollWindow, timeout))
	for time.Now().Before(fastUntil) {
		sb, err := w.poll(ctx)
		if err == nil {
			return sb, nil
		}
		if err.Halt {
			return nil, waitError(ctx, err)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(fastPollInterval):
		}
	}

	// retries.Poll treats a zero timeout as its 20-minute default, so it always gets a positive one.
	result, err := retries.Poll(ctx, max(time.Until(deadline), time.Millisecond), func() (*sdk.Sandbox, *retries.Err) {
		return w.poll(ctx)
	})
	if err != nil {
		return nil, waitError(ctx, err)
	}
	return result, nil
}

// waiter keeps the observed state across polls.
type waiter struct {
	api                 LifecycleAPI
	name                string
	opts                WaitOptions
	current             *sdk.Sandbox
	started, progressed bool
}

func (w *waiter) poll(ctx context.Context) (*sdk.Sandbox, *retries.Err) {
	if err := ctx.Err(); err != nil {
		return nil, retries.Halt(err)
	}
	if w.current == nil {
		var err error
		w.current, err = w.api.GetSandbox(ctx, sdk.GetSandboxRequest{Name: w.name})
		if err != nil {
			return nil, retries.Halt(err)
		}
	}
	if w.current.Status == nil {
		return nil, retries.Halt(fmt.Errorf("sandbox %s has no runtime status", w.name))
	}
	switch w.current.Status.State {
	case sdk.SandboxStateSandboxStateRunning:
		return w.current, nil
	case sdk.SandboxStateSandboxStateStopped:
		if !w.opts.StartIfStopped || (w.started && w.progressed) {
			return nil, retries.Halt(fmt.Errorf("sandbox %s stopped before becoming ready", w.name))
		}
		if !w.started {
			sb, err := w.api.StartSandbox(ctx, sdk.StartSandboxRequest{Name: w.name})
			if err != nil {
				return nil, retries.Halt(err)
			}
			w.started = true
			if sb.Status != nil && sb.Status.State == sdk.SandboxStateSandboxStateRunning {
				return sb, nil
			}
		}
	case sdk.SandboxStateSandboxStateStopping, sdk.SandboxStateSandboxStatePending:
		w.progressed = w.started
	default:
		return nil, retries.Halt(fmt.Errorf("sandbox %s has unsupported state %q", w.name, w.current.Status.State))
	}
	if w.opts.OnProgress != nil {
		w.opts.OnProgress(w.current)
	}
	w.current = nil
	return nil, retries.Continues("waiting for sandbox " + w.name + " to be running")
}

// waitError reports cancellation as the context's error, as callers expect.
func waitError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}
