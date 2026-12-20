package sandboxlifecycle

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/databricks/databricks-sdk-go/retries"
	sdk "github.com/databricks/databricks-sdk-go/service/sandbox"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeLifecycleAPI struct {
	t      *testing.T
	states []sdk.SandboxState
	gets   int
	starts int
}

func (f *fakeLifecycleAPI) GetSandbox(_ context.Context, req sdk.GetSandboxRequest) (*sdk.Sandbox, error) {
	require.Equal(f.t, "sandboxes/test", req.Name)
	require.NotEmpty(f.t, f.states, "unexpected GetSandbox")
	// The last state repeats, so a test can poll until the wait times out.
	state := f.states[min(f.gets, len(f.states)-1)]
	f.gets++
	return &sdk.Sandbox{Name: req.Name, Status: &sdk.SandboxStatus{State: state}}, nil
}

func (f *fakeLifecycleAPI) StartSandbox(_ context.Context, req sdk.StartSandboxRequest) (*sdk.Sandbox, error) {
	require.Equal(f.t, "sandboxes/test", req.Name)
	f.starts++
	return &sdk.Sandbox{Name: req.Name, Status: &sdk.SandboxStatus{State: sdk.SandboxStateSandboxStatePending}}, nil
}

func TestWaitForRunningPollsUntilRunning(t *testing.T) {
	api := &fakeLifecycleAPI{t: t, states: []sdk.SandboxState{
		sdk.SandboxStateSandboxStatePending,
		sdk.SandboxStateSandboxStatePending,
		sdk.SandboxStateSandboxStateRunning,
	}}

	got, err := WaitForRunning(t.Context(), api, "sandboxes/test", WaitOptions{})

	require.NoError(t, err)
	assert.Equal(t, sdk.SandboxStateSandboxStateRunning, got.Status.State)
	assert.Equal(t, 3, api.gets)
}

func TestWaitForRunningTimeout(t *testing.T) {
	api := &fakeLifecycleAPI{t: t, states: []sdk.SandboxState{sdk.SandboxStateSandboxStatePending}}

	_, err := WaitForRunning(t.Context(), api, "sandboxes/test", WaitOptions{Timeout: 10 * time.Millisecond})

	_, ok := errors.AsType[*retries.ErrTimedOut](err)
	assert.True(t, ok, "got %v, want *retries.ErrTimedOut", err)
}

func TestWaitForRunningStoppedAfterStart(t *testing.T) {
	api := &fakeLifecycleAPI{t: t, states: []sdk.SandboxState{
		sdk.SandboxStateSandboxStateStopped,
		sdk.SandboxStateSandboxStatePending,
		sdk.SandboxStateSandboxStateStopped,
	}}
	var progress []sdk.SandboxState

	_, err := WaitForRunning(t.Context(), api, "sandboxes/test", WaitOptions{
		StartIfStopped: true,
		OnProgress: func(sb *sdk.Sandbox) {
			progress = append(progress, sb.Status.State)
		},
	})

	assert.EqualError(t, err, "sandbox sandboxes/test stopped before becoming ready")
	assert.Equal(t, 1, api.starts)
	assert.Equal(t, 3, api.gets)
	assert.Equal(t, []sdk.SandboxState{sdk.SandboxStateSandboxStateStopped, sdk.SandboxStateSandboxStatePending}, progress)
}

func TestWaitForRunningHaltsOnInitialStatus(t *testing.T) {
	for _, tc := range []struct {
		name    string
		initial *sdk.Sandbox
		wantErr string
	}{
		{
			name:    "missing status",
			initial: &sdk.Sandbox{},
			wantErr: "sandbox sandboxes/test has no runtime status",
		},
		{
			name:    "stopped without start",
			initial: &sdk.Sandbox{Status: &sdk.SandboxStatus{State: sdk.SandboxStateSandboxStateStopped}},
			wantErr: "sandbox sandboxes/test stopped before becoming ready",
		},
		{
			name:    "unsupported state",
			initial: &sdk.Sandbox{Status: &sdk.SandboxStatus{State: "UNKNOWN"}},
			wantErr: `sandbox sandboxes/test has unsupported state "UNKNOWN"`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := &fakeLifecycleAPI{t: t}

			got, err := WaitForRunning(t.Context(), api, "sandboxes/test", WaitOptions{Initial: tc.initial})

			assert.Nil(t, got)
			assert.EqualError(t, err, tc.wantErr)
			halt, ok := errors.AsType[*retries.Err](err)
			require.True(t, ok, "got %T, want *retries.Err", err)
			assert.True(t, halt.Halt)
		})
	}
}

func TestWaitForRunningCancellation(t *testing.T) {
	api := &fakeLifecycleAPI{t: t, states: []sdk.SandboxState{sdk.SandboxStateSandboxStatePending}}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	_, err := WaitForRunning(ctx, api, "sandboxes/test", WaitOptions{
		OnProgress: func(*sdk.Sandbox) { cancel() },
	})

	assert.ErrorIs(t, err, context.Canceled)
}
