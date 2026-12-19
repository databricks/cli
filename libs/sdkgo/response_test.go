package sdkgo

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

type testResponse struct{ ID string }

func TestRecordResponseStoresTheResponse(t *testing.T) {
	var got *testResponse
	ctx := WithResponse(t.Context(), &got)
	want := &testResponse{ID: "u1"}

	RecordResponse(ctx, want)

	assert.Same(t, want, got)
}

func TestRecordResponseSkipsAResponseOfAnotherType(t *testing.T) {
	var got *testResponse
	ctx := WithResponse(t.Context(), &got)

	RecordResponse(ctx, new(string))

	assert.Nil(t, got)
}

func TestRecordResponseWithoutDestination(t *testing.T) {
	assert.NotPanics(t, func() { RecordResponse(t.Context(), &testResponse{}) })
}
