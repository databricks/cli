package dresources

import (
	"context"
	"errors"
	"fmt"
	"net/http"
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

// recoverEtagWrite checks ambiguous write failures with one initial read and at
// most retry.MaxRetries additional reads. It adopts remote state only when its
// etag is nonempty and the matches predicate confirms the full intended writable
// payload. Unmatched payloads are re-read only while they retain originalEtag. Read or
// token errors, a changed unmatched token, exhaustion, or cancellation stop
// recovery. It never retries a write with a fresh token.
func recoverEtagWrite[T any](ctx context.Context, originalEtag string, updateErr error, read func(context.Context) (T, error), matches func(T) bool) (T, bool) {
	var zero T
	if !isAmbiguousEtagWriteError(ctx, updateErr) {
		return zero, false
	}
	for attempt := 0; attempt <= retry.MaxRetries; attempt++ {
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
		if etag != originalEtag || attempt == retry.MaxRetries {
			return zero, false
		}
		timer := time.NewTimer(retry.Interval(ctx, 100*time.Millisecond))
		select {
		case <-ctx.Done():
			timer.Stop()
			return zero, false
		case <-timer.C:
		}
	}
	return zero, false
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
