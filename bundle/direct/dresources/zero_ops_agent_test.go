package dresources

import (
	"testing"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/libs/structs/structdiff"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go/service/zeroops"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestZeroOpsAgentCreateWithoutChosenIDDoesNotRetry(t *testing.T) {
	for _, applied := range []bool{true, false} {
		name := "not_applied"
		if applied {
			name = "applied"
		}
		t.Run(name, func(t *testing.T) {
			client, transport := newFaultClient(t)
			r := (&ResourceZeroOpsAgent{}).New(client)
			transport.arm(0, applied)
			id, remote, err := r.DoCreate(t.Context(), &resources.ZeroOpsAgentConfig{
				DisplayName:          "agent",
				AutomaticMaintenance: &zeroops.ZeroOpsAgentAutomaticMaintenance{Mode: zeroops.ZeroOpsAgentAutomaticMaintenanceModeNoAutomaticMaintenance},
				RunAs:                zeroops.ExecutionIdentity{UserName: testserver.TestUser.UserName},
			})
			require.Error(t, err)
			assert.Empty(t, id)
			assert.Nil(t, remote)
			assert.Len(t, transport.recorded(), 1)
		})
	}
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
