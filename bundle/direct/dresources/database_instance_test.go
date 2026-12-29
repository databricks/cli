package dresources

import (
	"testing"

	"github.com/databricks/databricks-sdk-go/service/database"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDatabaseInstanceStatus(t *testing.T) {
	for _, tc := range []struct {
		state database.DatabaseInstanceState
		want  ResourceStatus
	}{
		{state: database.DatabaseInstanceStateAvailable, want: StatusReady},
		{state: database.DatabaseInstanceStateStarting, want: StatusPending},
		{state: database.DatabaseInstanceStateUpdating, want: StatusPending},
		{state: database.DatabaseInstanceStateFailingOver, want: StatusPending},
		// Stopped on purpose: the config can ask for it (stopped: true).
		{state: database.DatabaseInstanceStateStopped, want: StatusReady},
		// It holds its name until it is gone: a destroy counts it as deleted, and a create waits.
		{state: database.DatabaseInstanceStateDeleting, want: StatusDeleting},
	} {
		t.Run(string(tc.state), func(t *testing.T) {
			status, err := (&ResourceDatabaseInstance{}).Status(t.Context(), &database.DatabaseInstance{Name: "db", State: tc.state})
			require.NoError(t, err)
			assert.Equal(t, tc.want, status)
		})
	}
}
