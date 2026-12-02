package statemgmt

import (
	"errors"
	"testing"

	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/stretchr/testify/assert"
)

func TestErrorWithCauseKeepsErrorTextAndCause(t *testing.T) {
	cause := &apierr.APIError{StatusCode: 500}
	err := errorWithCause{
		error: errors.New("planning failed"),
		cause: cause,
	}

	assert.EqualError(t, err, "planning failed")
	assert.Same(t, cause, err.HTTPStatusCause())
	_, exposesCause := errors.AsType[*apierr.APIError](err)
	assert.False(t, exposesCause)
}
