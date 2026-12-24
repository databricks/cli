package httptransport

import (
	"context"
	"testing"

	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRepeatWithTokenRepeatsAnUncertainWriteWithTheCallersContext(t *testing.T) {
	ctx := env.Set(t.Context(), retry.IntervalMsVariable, "1")
	attempts := 0
	got, err := RepeatWithToken(ctx, func(writeCtx context.Context) (string, error) {
		attempts++
		// A waiter the write returns keeps this context for its polls, so it must not carry
		// retry.With's mark, which turns off the transport's read retries.
		assert.False(t, retry.RetriedByCaller(writeCtx))
		if attempts == 1 {
			return "", &apierr.APIError{StatusCode: 500, ErrorCode: "INTERNAL_ERROR"}
		}
		return "run", nil
	})
	require.NoError(t, err)
	assert.Equal(t, "run", got)
	assert.Equal(t, 2, attempts)
}

func TestRepeatWithTokenDoesNotRepeatARejectedWrite(t *testing.T) {
	attempts := 0
	_, err := RepeatWithToken(t.Context(), func(context.Context) (string, error) {
		attempts++
		return "", &apierr.APIError{StatusCode: 400, ErrorCode: "INVALID_PARAMETER_VALUE"}
	})
	require.Error(t, err)
	assert.Equal(t, 1, attempts)
}
