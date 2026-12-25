package sdkgo

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/databricks-sdk-go/service/postgres"
	"github.com/databricks/databricks-sdk-go/useragent"
	"github.com/databricks/sdk-go/core/ops"
	"github.com/databricks/sdk-go/options/internaloptions"
	"github.com/databricks/sdk-go/options/lro"
	postgresv1 "github.com/databricks/sdk-go/postgres/v1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func operationContext(t *testing.T) context.Context {
	return cmdio.InContext(t.Context(),
		cmdio.NewTestIOWith(nil, io.Discard, io.Discard, cmdio.TestOptions{}))
}

// waitCall records what WaitOperation hands to the Wait method of an operation.
type waitCall struct {
	userAgent string
	timeout   time.Duration
}

func (c *waitCall) record(ctx context.Context, opts []lro.Option) error {
	c.userAgent = useragent.FromContext(ctx)
	var options internaloptions.LROOptions
	for _, opt := range opts {
		if err := opt(&options); err != nil {
			return err
		}
	}
	c.timeout = options.Timeout
	return nil
}

// A generated command passes the Wait method of its sdk-go operation as the wait of
// WaitOperation, or of WaitOperationDone when the operation returns nothing.
var (
	_ func(context.Context, ...lro.Option) (*postgresv1.Project, error) = (*postgresv1.CreateProjectOperation)(nil).Wait
	_ func(context.Context, ...lro.Option) error                        = (*postgresv1.DeleteProjectOperation)(nil).Wait
)

func TestWaitOperationReturnsTheResult(t *testing.T) {
	var call waitCall
	wait := func(ctx context.Context, opts ...lro.Option) (*string, error) {
		return new("project"), call.record(ctx, opts)
	}
	got, err := WaitOperation(operationContext(t), "create-project", time.Minute, wait)
	require.NoError(t, err)
	assert.Equal(t, "project", *got)
	assert.Contains(t, call.userAgent, "sdk-feature/long-running")
	assert.Equal(t, time.Minute, call.timeout)
}

func TestWaitOperationDone(t *testing.T) {
	var call waitCall
	wait := func(ctx context.Context, opts ...lro.Option) error {
		return call.record(ctx, opts)
	}
	err := WaitOperationDone(operationContext(t), "delete-project", 0, wait)
	require.NoError(t, err)
	assert.Contains(t, call.userAgent, "sdk-feature/long-running")
	assert.Zero(t, call.timeout)
}

func TestWaitOperationReturnsTheOperationError(t *testing.T) {
	failed := errors.New("operation failed: [INVALID_STATE] project is being deleted")
	wait := func(context.Context, ...lro.Option) error { return failed }
	err := WaitOperationDone(operationContext(t), "delete-project", 0, wait)
	assert.Equal(t, failed, err)
}

// rendered returns what render prints to stdout.
func rendered(t *testing.T, render func(context.Context) error) string {
	var out bytes.Buffer
	ctx := cmdio.InContext(t.Context(),
		cmdio.NewTestIOWith(nil, &out, io.Discard, cmdio.TestOptions{}))
	require.NoError(t, render(ctx))
	return out.String()
}

// TestRenderPrintsAnOperationAsClassic checks that Render, with the raw fields that cligen
// finds in postgres' operation, prints an sdk-go operation as the legacy --no-wait prints the
// classic SDK's: its keys and its error's sorted, and its metadata, response and error
// details in the order of the server's JSON.
func TestRenderPrintsAnOperationAsClassic(t *testing.T) {
	raw := RawFields{"error": {"details": nil}, "metadata": nil, "response": nil}
	testCases := []struct {
		name string
		body string
	}{
		{
			name: "a completed operation",
			body: `{"name": "projects/p/operations/op", "metadata": {"z": 1, "a": 2},
				"done": true, "response": {"uid": "u", "name": "projects/p"}}`,
		},
		{
			name: "a failed operation",
			body: `{"name": "projects/p/operations/op", "done": true,
				"error": {"message": "project is being deleted", "error_code": "INVALID_STATE"}}`,
		},
		{
			name: "a failed operation with details",
			body: `{"name": "projects/p/operations/op", "done": true,
				"error": {"message": "quota exceeded", "error_code": "RESOURCE_EXHAUSTED",
					"details": [{"@type": "type.googleapis.com/google.rpc.ErrorInfo",
						"reason": "QUOTA", "domain": "postgres", "metadata": {"z": "1", "a": "2"}}]}}`,
		},
		{
			name: "a running operation",
			body: `{"name": "projects/p/operations/op", "done": false}`,
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			var classic postgres.Operation
			require.NoError(t, json.Unmarshal([]byte(tc.body), &classic))
			var modular postgresv1.Operation
			require.NoError(t, json.Unmarshal([]byte(tc.body), &modular))

			want := rendered(t, func(ctx context.Context) error { return cmdio.Render(ctx, &classic) })
			got := rendered(t, func(ctx context.Context) error { return Render(ctx, &modular, raw) })
			assert.Equal(t, want, got)
		})
	}
}

// errStillRunning stands in for the error with which the poll of an sdk-go operation
// reports that the operation hasn't completed.
var errStillRunning = errors.New("operation is still running")

// pollUntilDeadline waits for an operation that never completes as sdk-go's Wait methods
// wait (executeWait in each module's genhelper.go), until its timeout ends the wait.
func pollUntilDeadline(ctx context.Context, opts ...lro.Option) error {
	var options internaloptions.LROOptions
	for _, opt := range opts {
		if err := opt(&options); err != nil {
			return err
		}
	}
	retrier := func() ops.Retrier {
		return ops.RetryIf(ops.BackoffPolicy{Initial: time.Millisecond}, func(err error) bool {
			return errors.Is(err, errStillRunning)
		})
	}
	poll := func(context.Context) error { return errStillRunning }
	return ops.Execute(ctx, poll, ops.WithTimeout(options.Timeout), ops.WithRetrier(retrier))
}

func TestWaitOperationTimesOutLikeClassic(t *testing.T) {
	ctx := operationContext(t)
	timeout := 20 * time.Millisecond
	require.EqualError(t, pollUntilDeadline(ctx, lro.WithTimeout(timeout)),
		"context deadline exceeded; last attempt: operation is still running")

	err := WaitOperationDone(ctx, "create-project", timeout, pollUntilDeadline)
	assert.Equal(t, context.DeadlineExceeded, err)
}
