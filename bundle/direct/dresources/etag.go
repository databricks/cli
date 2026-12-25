package dresources

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"time"

	"github.com/databricks/cli/libs/httptransport"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/cli/libs/structs/structaccess"
	"github.com/databricks/databricks-sdk-go/apierr"
)

// RemoteEtag reads a non-empty etag from typed or decoded remote state.
func RemoteEtag(remoteState any) (string, error) {
	value, err := structaccess.GetByString(remoteState, "etag")
	if err != nil {
		return "", fmt.Errorf("could not read etag from remote state: %w", err)
	}
	etag, ok := value.(string)
	if !ok && value != nil {
		return "", fmt.Errorf("remote state etag must be a string, got %T", value)
	}
	if etag == "" {
		return "", errors.New("remote state etag is missing or empty")
	}
	return etag, nil
}

// RecordRemoteEtag sets the etag of state, a state derived from the config, from remoteState. Such a
// state has no etag, so without the remote's the next plan would see the resource as changed. It does
// nothing for a state type without an etag field, or a state that already has one.
func RecordRemoteEtag(state, remoteState any) error {
	if remoteState == nil || structaccess.ValidateByString(reflect.TypeOf(state), "etag") != nil {
		return nil
	}
	current, err := structaccess.GetByString(state, "etag")
	if err != nil {
		return err
	}
	if current != nil && current != "" {
		return nil
	}
	etag, err := RemoteEtag(remoteState)
	if err != nil {
		return err
	}
	return structaccess.SetByString(state, "etag", etag)
}

// etagRecoveryTimeout bounds the reads of one recovery as a whole, since the SDK
// can retry each read.
const etagRecoveryTimeout = 10 * time.Second

// recoverEtagWrite reads the remote after an ambiguous write failure, until
// etagRecoveryTimeout passes. It adopts remote state only when its etag is
// nonempty and the matches predicate confirms the full intended writable payload.
// An unmatched remote is re-read while it keeps originalEtag, as the write may not
// be visible yet, or while converging confirms the part of the write its etag
// covers, as the rest may become visible later. Read or token errors, any other
// unmatched remote, the deadline, or cancellation stop recovery. It never
// retries a write with a fresh token.
func recoverEtagWrite[T any](ctx context.Context, originalEtag string, updateErr error, read func(context.Context) (T, error), matches, converging func(T) bool) (T, bool) {
	var zero T
	if !isAmbiguousEtagWriteError(ctx, updateErr) {
		return zero, false
	}
	ctx, cancel := context.WithTimeout(ctx, etagRecoveryTimeout)
	defer cancel()
	for {
		remote, err := read(ctx)
		if err != nil {
			return zero, false
		}
		etag, err := RemoteEtag(remote)
		if err != nil {
			return zero, false
		}
		if matches(remote) {
			return remote, true
		}
		if etag != originalEtag && !converging(remote) {
			return zero, false
		}
		timer := time.NewTimer(retry.Interval(ctx, 500*time.Millisecond))
		select {
		case <-ctx.Done():
			timer.Stop()
			return zero, false
		case <-timer.C:
		}
	}
}

// isAmbiguousEtagWriteError includes ABORTED because an SDK retry of an applied
// conditional write can conflict with its own new etag; recovery must still prove equality.
func isAmbiguousEtagWriteError(ctx context.Context, err error) bool {
	if apiErr, ok := errors.AsType[*apierr.APIError](err); ok {
		return apiErr.StatusCode >= 500 || apiErr.StatusCode == http.StatusRequestTimeout ||
			apiErr.StatusCode == 499 ||
			(apiErr.StatusCode == http.StatusConflict && apiErr.ErrorCode == "ABORTED")
	}
	return retry.IsTransientRead(ctx, err) || httptransport.IsStreamError(err)
}

func etagUpdateError(err error) error {
	apiErr, ok := errors.AsType[*apierr.APIError](err)
	if !ok || apiErr.StatusCode != http.StatusConflict || apiErr.ErrorCode != "ABORTED" {
		return err
	}
	return fmt.Errorf("%w; inspect the remote resource and run 'bundle plan' to create a fresh plan before deploying again", err)
}
