package u2m

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/databricks/databricks-sdk-go/experimental/api"
	"github.com/databricks/databricks-sdk-go/httpclient"
)

type refreshRetrier struct {
	inner api.Retrier
}

func (r *refreshRetrier) IsRetriable(err error) (time.Duration, bool) {
	delay, retry := r.inner.IsRetriable(err)
	if !retry {
		return delay, false
	}
	if response, ok := errors.AsType[*httpclient.HttpError](err); ok {
		delay = max(delay, retryAfterDelay(response.Header().Get("Retry-After"), time.Now()))
	}
	return delay, true
}

func retryAfterDelay(value string, now time.Time) time.Duration {
	if seconds, err := strconv.ParseInt(value, 10, 64); err == nil && seconds >= 0 {
		maxDelay := time.Duration(1<<63 - 1)
		if seconds > int64(maxDelay/time.Second) {
			return maxDelay
		}
		return time.Duration(seconds) * time.Second
	}
	if date, err := http.ParseTime(value); err == nil && date.After(now) {
		return date.Sub(now)
	}
	return 0
}
