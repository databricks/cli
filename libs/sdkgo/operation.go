package sdkgo

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/databricks-sdk-go/useragent"
	"github.com/databricks/sdk-go/core/ops"
	"github.com/databricks/sdk-go/options/lro"
)

// WaitOperation returns what the long-running operation that command started returns once
// it completes, waiting through wait, the Wait method of its sdk-go operation, as the legacy
// command waits through the classic SDK's: behind a spinner, with timeout bounding the whole
// wait unless it is 0, and with the User-Agent segment sdk-feature/long-running on each poll.
func WaitOperation[T any](
	ctx context.Context,
	command string,
	timeout time.Duration,
	wait func(context.Context, ...lro.Option) (*T, error),
) (*T, error) {
	sp := cmdio.NewSpinner(ctx)
	defer sp.Close()
	sp.Update("Waiting for " + command + " to complete...")
	result, err := wait(useragent.InContext(ctx, "sdk-feature", "long-running"),
		lro.WithTimeout(timeout))
	if err != nil {
		return nil, waitError(err)
	}
	return result, nil
}

// WaitOperationDone waits as WaitOperation does for an operation that returns nothing.
func WaitOperationDone(
	ctx context.Context,
	command string,
	timeout time.Duration,
	wait func(context.Context, ...lro.Option) error,
) error {
	_, err := WaitOperation(ctx, command, timeout,
		func(ctx context.Context, opts ...lro.Option) (*struct{}, error) {
			return nil, wait(ctx, opts...)
		})
	return err
}

// RenderOperation renders operation, the sdk-go operation that a command gets with --no-wait,
// as the legacy command renders the classic SDK's: with the keys of the operation and of its
// error sorted, and its metadata and response as the server sent them, since both SDKs hold
// those as raw JSON. cmdio.WithSortedKeys would sort the keys inside them too.
func RenderOperation(ctx context.Context, operation any) error {
	b, err := json.Marshal(operation)
	if err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	err = json.Unmarshal(b, &fields)
	if err != nil {
		return err
	}
	out := make(map[string]any, len(fields))
	for key, value := range fields {
		if key == "metadata" || key == "response" {
			out[key] = value
			continue
		}
		decoder := json.NewDecoder(bytes.NewReader(value))
		decoder.UseNumber()
		var v any
		err = decoder.Decode(&v)
		if err != nil {
			return err
		}
		out[key] = v
	}
	return cmdio.Render(ctx, out)
}

// waitError returns the error of a wait as the classic SDK returns it. A wait that its time
// limit or its context ends between two polls fails on sdk-go with the context's error and
// the error of the last poll, "operation is still running", and on the classic SDK with the
// context's error alone.
func waitError(err error) error {
	if ops.LastError(err) != nil {
		return errors.Unwrap(err)
	}
	return err
}
