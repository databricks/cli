package sdkgo

import (
	"context"
	"encoding/json"
	"errors"
	"iter"
	"testing"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/databricks-sdk-go/listing"
	"github.com/databricks/databricks-sdk-go/service/agentkit"
	"github.com/databricks/databricks-sdk-go/service/postgres"
	agentkitv1 "github.com/databricks/sdk-go/agentkit/v1"
	postgresv1 "github.com/databricks/sdk-go/postgres/v1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// sessionItemData repeats content and puts role first, which the classic SDK prints as is.
const sessionItemData = `{"role": "user", "content": "first", "content": "last",
	"meta": {"z": 1, "a": 2}}`

// TestRenderPrintsAsClassic checks that Render prints an sdk-go message as the legacy
// command prints the classic SDK's: with its keys sorted, and its raw fields in the order
// of the server's JSON with each repeated key.
func TestRenderPrintsAsClassic(t *testing.T) {
	testCases := []struct {
		name    string
		body    string
		classic any
		modular any
		raw     RawFields
	}{
		{
			name: "a message that holds a message with raw data",
			body: `{"item": {"item_id": "i", "data": ` + sessionItemData + `,
				"create_time": "2026-01-02T03:04:05Z"}}`,
			classic: &agentkit.PopSessionItemResponse{},
			modular: &agentkitv1.PopSessionItemResponse{},
			raw:     RawFields{"item": {"data": nil}},
		},
		{
			name: "a message that holds a list of messages with raw data",
			body: `{"session_items": [{"item_id": "i", "data": ` + sessionItemData + `},
				{"item_id": "j", "data": [{"b": 1, "a": 2}]}]}`,
			classic: &agentkit.AppendSessionItemsResponse{},
			modular: &agentkitv1.AppendSessionItemsResponse{},
			raw:     RawFields{"session_items": {"data": nil}},
		},
		{
			name: "an operation, as RenderOperation prints it",
			body: `{"name": "projects/p/operations/op", "metadata": {"z": 1, "a": 2}, "done": true,
				"error": {"message": "quota exceeded", "error_code": "RESOURCE_EXHAUSTED",
					"details": [{"reason": "QUOTA", "metadata": {"z": "1", "a": "2"}}]}}`,
			classic: &postgres.Operation{},
			modular: &postgresv1.Operation{},
			raw:     RawFields{"error": {"details": nil}, "metadata": nil, "response": nil},
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			require.NoError(t, json.Unmarshal([]byte(tc.body), tc.classic))
			require.NoError(t, json.Unmarshal([]byte(tc.body), tc.modular))

			want := rendered(t, func(ctx context.Context) error { return cmdio.Render(ctx, tc.classic) })
			got := rendered(t, func(ctx context.Context) error { return Render(ctx, tc.modular, tc.raw) })
			assert.Equal(t, want, got)
		})
	}
}

// TestRenderKeepsARepeatedKey checks the output that TestRenderPrintsAsClassic compares,
// since a repeated key is what cmdio.WithSortedKeys loses.
func TestRenderKeepsARepeatedKey(t *testing.T) {
	var modular agentkitv1.PopSessionItemResponse
	require.NoError(t, json.Unmarshal([]byte(`{"item": {"data": `+sessionItemData+`}}`), &modular))
	got := rendered(t, func(ctx context.Context) error {
		return Render(ctx, &modular, RawFields{"item": {"data": nil}})
	})
	assert.Equal(t, `{
  "item": {
    "data": {
      "role": "user",
      "content": "first",
      "content": "last",
      "meta": {
        "z": 1,
        "a": 2
      }
    }
  }
}
`, got)
}

func TestRenderSeqPrintsAsClassic(t *testing.T) {
	body := `[{"item_id": "i", "data": ` + sessionItemData + `}, {"item_id": "j", "data": "text"}]`
	var classic []agentkit.SessionItem
	require.NoError(t, json.Unmarshal([]byte(body), &classic))
	var modular []*agentkitv1.SessionItem
	require.NoError(t, json.Unmarshal([]byte(body), &modular))

	items := listing.SliceIterator[agentkit.SessionItem](classic)
	want := rendered(t, func(ctx context.Context) error { return cmdio.RenderIterator(ctx, &items) })
	got := rendered(t, func(ctx context.Context) error {
		return RenderSeq(ctx, seqOf(modular, nil), RawFields{"data": nil})
	})
	assert.Equal(t, want, got)
}

func TestRenderSeqReturnsTheSeqError(t *testing.T) {
	failed := errors.New("page 2 failed")
	items := []*agentkitv1.SessionItem{{Data: json.RawMessage(`{"b": 1, "a": 2}`)}}
	err := RenderSeq(operationContext(t), seqOf(items, failed), RawFields{"data": nil})
	assert.Equal(t, failed, err)
}

// seqOf returns a sequence of items, as an sdk-go list iterator yields them, that ends with
// err unless it is nil.
func seqOf[T any](items []T, err error) iter.Seq2[T, error] {
	return func(yield func(T, error) bool) {
		for _, item := range items {
			if !yield(item, nil) {
				return
			}
		}
		if err != nil {
			var zero T
			yield(zero, err)
		}
	}
}
