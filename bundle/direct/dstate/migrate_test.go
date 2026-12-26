package dstate

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A state written before state_version existed has version 0 and the v1 format.
// It must be migrated to v2 once: a second pass reads the v2 entries as v1 and empties them.
func TestMigrateStateWithoutVersionMigratesV1Once(t *testing.T) {
	db := &Database{
		State: map[string]ResourceEntry{
			"resources.jobs.my_job.permissions": {
				ID:    "/jobs/123",
				State: json.RawMessage(`{"object_id":"/jobs/123","permissions":[{"permission_level":"CAN_VIEW","group_name":"viewers"}]}`),
			},
			"resources.schemas.my_schema.grants": {
				ID:    "main.my_schema",
				State: json.RawMessage(`{"securable_type":"schema","full_name":"main.my_schema","grants":[{"principal":"users","privileges":["USE_SCHEMA"]}]}`),
			},
		},
	}

	require.NoError(t, migrateState(db))

	assert.Equal(t, currentStateVersion, db.StateVersion)
	assert.JSONEq(t,
		`{"object_id":"/jobs/123","__embed__":[{"level":"CAN_VIEW","group_name":"viewers"}]}`,
		string(db.State["resources.jobs.my_job.permissions"].State))
	assert.JSONEq(t,
		`{"securable_type":"schema","full_name":"main.my_schema","__embed__":[{"principal":"users","privileges":["USE_SCHEMA"]}]}`,
		string(db.State["resources.schemas.my_schema.grants"].State))
}
