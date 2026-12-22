package dresources

import (
	"testing"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/cli/libs/structs/structdiff"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go/service/zeroops"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestZeroOpsAgentRecoverCreateWithGeneratedID(t *testing.T) {
	for _, applied := range []bool{true, false} {
		name := "not_applied"
		if applied {
			name = "applied"
		}
		t.Run(name, func(t *testing.T) {
			client, transport := newFaultClient(t)
			r := (&ResourceZeroOpsAgent{}).New(client)
			transport.arm(0, applied)
			config := &resources.ZeroOpsAgentConfig{
				DisplayName:          "agent",
				AutomaticMaintenance: &zeroops.ZeroOpsAgentAutomaticMaintenance{Mode: zeroops.ZeroOpsAgentAutomaticMaintenanceModeNoAutomaticMaintenance},
				RunAs:                &zeroops.ExecutionIdentity{UserName: testserver.TestUser.UserName},
			}
			ctx := env.Set(t.Context(), retry.IntervalMsVariable, "1")
			id, remote, err := r.DoCreate(ctx, config)
			require.NoError(t, err)
			assert.Empty(t, config.ZeroOpsAgentId)
			assert.Regexp(t, "^dabs-[a-z0-9-]{0,57}[a-z0-9]$", id)
			assert.Equal(t, resources.ZeroOpsAgentNamePrefix+id, remote.Name)
			if applied {
				assert.Len(t, transport.recorded(), 1)
			} else {
				assert.Len(t, transport.recorded(), 2)
			}
		})
	}
}

func TestZeroOpsAgentUpdateWithNotifications(t *testing.T) {
	_, client := setupTestServerClient(t)
	r := (&ResourceZeroOpsAgent{}).New(client)
	config := testConfig["zero_ops_agents"].(*resources.ZeroOpsAgent).ZeroOpsAgentConfig
	initial := config
	initial.Description = ""
	initial.Notifications = nil
	id, previous, err := r.DoCreate(t.Context(), &initial)
	require.NoError(t, err)

	updated, err := r.DoUpdate(t.Context(), id, &config, &PlanEntry{
		RemoteState: previous,
		Changes: Changes{
			"description":   {Action: deployplan.Update},
			"notifications": {Action: deployplan.Update},
		},
	})
	require.NoError(t, err)
	require.NotNil(t, updated)
	assert.Equal(t, config.Description, updated.Description)
	require.Len(t, updated.Notifications, 1)
	require.Len(t, updated.Notifications[0].Receivers, 1)
	assert.Equal(t, config.Notifications[0].Receivers[0].DestinationId, updated.Notifications[0].Receivers[0].DestinationId)
	fresh, err := r.DoRead(t.Context(), id)
	require.NoError(t, err)
	assert.Equal(t, fresh, updated)
}

func TestZeroOpsNotificationsReceiverOrder(t *testing.T) {
	local := resources.ZeroOpsAgentConfig{
		Notifications: []zeroops.EventSubscription{{
			EventType: zeroops.NotificationEventTypeZeroOpsNewInsight,
			Receivers: []zeroops.Receiver{{DestinationId: "a"}, {DestinationId: "b"}},
		}},
	}
	tests := []struct {
		name      string
		receivers []zeroops.Receiver
		changed   bool
	}{
		{
			name:      "reordered receivers",
			receivers: []zeroops.Receiver{{DestinationId: "b"}, {DestinationId: "a"}},
		},
		{
			name:      "changed destination",
			receivers: []zeroops.Receiver{{DestinationId: "a"}, {DestinationId: "c"}},
			changed:   true,
		},
		{
			name:      "removed receiver",
			receivers: []zeroops.Receiver{{DestinationId: "a"}},
			changed:   true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			remote := resources.ZeroOpsAgentConfig{
				Notifications: []zeroops.EventSubscription{{
					EventType: zeroops.NotificationEventTypeZeroOpsNewInsight,
					Receivers: tt.receivers,
				}},
			}
			changes, err := structdiff.GetStructDiff(local, remote, (&ResourceZeroOpsAgent{}).KeyedSlices())
			require.NoError(t, err)
			assert.Equal(t, tt.changed, len(changes) != 0)
		})
	}
}
