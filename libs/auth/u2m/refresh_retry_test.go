package u2m

import (
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/databricks/databricks-sdk-go/experimental/api"
	"github.com/databricks/databricks-sdk-go/httpclient"
	"github.com/stretchr/testify/assert"
)

func TestRetryAfterDelay(t *testing.T) {
	now := time.Date(2026, time.December, 2, 12, 0, 0, 0, time.UTC)
	for _, testCase := range []struct {
		name  string
		value string
		want  time.Duration
	}{
		{
			name:  "seconds",
			value: "7",
			want:  7 * time.Second,
		},
		{
			name:  "zero",
			value: "0",
		},
		{
			name:  "negative",
			value: "-1",
		},
		{
			name:  "invalid",
			value: "later",
		},
		{
			name:  "future date",
			value: now.Add(10 * time.Second).Format(http.TimeFormat),
			want:  10 * time.Second,
		},
		{
			name:  "past date",
			value: now.Add(-10 * time.Second).Format(http.TimeFormat),
		},
		{
			name:  "overflow",
			value: "9223372037",
			want:  time.Duration(1<<63 - 1),
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			assert.Equal(t, testCase.want, retryAfterDelay(testCase.value, now))
		})
	}
}

func TestRefreshRetrier(t *testing.T) {
	for _, status := range []int{400, 401, 403, 429, 503, 504} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			retrier := &refreshRetrier{
				inner: api.RetryOn(api.BackoffPolicy{Initial: time.Nanosecond, Maximum: time.Nanosecond}, func(err error) bool {
					return httpclient.DefaultErrorRetriable(t.Context(), err)
				}),
			}
			err := &httpclient.HttpError{Response: &http.Response{
				StatusCode: status, Header: http.Header{"Retry-After": {"5"}},
			}}
			delay, retry := retrier.IsRetriable(err)
			if status == http.StatusTooManyRequests || status == http.StatusGatewayTimeout {
				assert.True(t, retry)
				assert.Equal(t, 5*time.Second, delay)
			} else {
				assert.False(t, retry)
			}
		})
	}
}
