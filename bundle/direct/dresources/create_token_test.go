package dresources

import (
	"testing"

	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/retry"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestTokenCreateGetsTheResourceOfTheLostRequest checks that a create repeated with its idempotency
// token after an applied request lost its response ends with the resource that request created, so
// the deploy does not leave a second run or set behind.
func TestTokenCreateGetsTheResourceOfTheLostRequest(t *testing.T) {
	for resourceType := range createRepeatsWithToken {
		t.Run(resourceType, func(t *testing.T) {
			ctx := env.Set(t.Context(), retry.IntervalMsVariable, "1")
			client, transport := newFaultClient(t)
			adapter, err := NewAdapter(SupportedResources[resourceType], resourceType, client)
			require.NoError(t, err)
			state := prepareTestState(t, resourceType, adapter, client)
			transport.arm(0, true)

			id, _, err := adapter.DoCreate(ctx, state)
			require.NoError(t, err)
			require.NotNil(t, transport.injected)
			sent := 0
			for _, req := range transport.recorded() {
				if req == *transport.injected {
					sent++
				}
			}
			assert.Equal(t, 2, sent, "the create is sent again after the lost response")
			require.NotEmpty(t, transport.lost)
			assert.Contains(t, string(transport.lost), id, "DoCreate returned %s, not what the lost request created", id)
		})
	}
}
