package dresources

import (
	"testing"

	"github.com/databricks/cli/bundle/config/resources"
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
				RunAs:                &zeroops.ExecutionIdentity{UserName: testserver.TestUser.UserName},
			})
			require.Error(t, err)
			assert.Empty(t, id)
			assert.Nil(t, remote)
			assert.Len(t, transport.recorded(), 1)
		})
	}
}
