package sdkgo

import (
	"bytes"
	"io"
	"testing"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type renderedResponse struct {
	ID string `json:"id"`
}

type otherResponse struct{}

func TestRenderStoresTheResponseWhereWithResponseAsks(t *testing.T) {
	var out bytes.Buffer
	ctx := cmdio.InContext(t.Context(), cmdio.NewTestIOWith(nil, &out, io.Discard, cmdio.TestOptions{}))
	var got *renderedResponse
	response := &renderedResponse{ID: "u1"}

	require.NoError(t, Render(WithResponse(ctx, &got), response))

	assert.Same(t, response, got)
	assert.JSONEq(t, `{"id": "u1"}`, out.String())
}

func TestRenderFailsOnADestinationOfAnotherType(t *testing.T) {
	var out bytes.Buffer
	ctx := cmdio.InContext(t.Context(), cmdio.NewTestIOWith(nil, &out, io.Discard, cmdio.TestOptions{}))
	var got *otherResponse

	err := Render(WithResponse(ctx, &got), &renderedResponse{ID: "u1"})

	assert.EqualError(t, err, "the destination of sdkgo.WithResponse is a **sdkgo.otherResponse, not a **sdkgo.renderedResponse")
	assert.Nil(t, got)
	assert.Empty(t, out.String())
}

func TestRenderWithoutADestination(t *testing.T) {
	var out bytes.Buffer
	ctx := cmdio.InContext(t.Context(), cmdio.NewTestIOWith(nil, &out, io.Discard, cmdio.TestOptions{}))

	require.NoError(t, Render(ctx, &renderedResponse{ID: "u1"}))

	assert.JSONEq(t, `{"id": "u1"}`, out.String())
}
