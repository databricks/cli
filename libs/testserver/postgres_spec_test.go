package testserver

import (
	"testing"

	"github.com/databricks/databricks-sdk-go/service/postgres"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEchoedSpecCreateDropsInputOnly(t *testing.T) {
	spec := echoedSpec[postgres.ProjectSpec](nil, []byte(`{"spec":{"display_name":"a","pg_version":16}}`), "", projectOneofGroups, "pg_version")
	require.NotNil(t, spec)
	assert.Equal(t, "a", spec.DisplayName)
	assert.Equal(t, 0, spec.PgVersion)
}

func TestEchoedSpecCreateKeepsExplicitFalse(t *testing.T) {
	spec := echoedSpec[postgres.BranchSpec](nil, []byte(`{"spec":{"is_protected":false,"no_expiry":true}}`), "", branchOneofGroups)
	require.NotNil(t, spec)
	assert.Contains(t, spec.ForceSendFields, "IsProtected")
	assert.True(t, spec.NoExpiry)
}

func TestEchoedSpecUpdateOneofReplacesSibling(t *testing.T) {
	stored := echoedSpec[postgres.BranchSpec](nil, []byte(`{"spec":{"is_protected":true,"no_expiry":true}}`), "", branchOneofGroups)
	spec := echoedSpec(stored, []byte(`{"spec":{"ttl":"3600s"}}`), "spec.expiration", branchOneofGroups)
	require.NotNil(t, spec)
	assert.False(t, spec.NoExpiry)
	require.NotNil(t, spec.Ttl)
	assert.True(t, spec.IsProtected, "fields outside the mask keep their stored value")
}

func TestEchoedSpecUpdateWholeSpecReplacesEcho(t *testing.T) {
	stored := echoedSpec[postgres.ProjectSpec](nil, []byte(`{"spec":{"display_name":"a","history_retention_duration":"604800s"}}`), "", projectOneofGroups)
	spec := echoedSpec(stored, []byte(`{"spec":{"display_name":"b"}}`), "spec", projectOneofGroups)
	require.NotNil(t, spec)
	assert.Equal(t, "b", spec.DisplayName)
	assert.Nil(t, spec.HistoryRetentionDuration, "the echo drops a field the body omits, though status keeps it")
}

func TestEchoedSpecUpdateMaskedButAbsentKeepsPrevious(t *testing.T) {
	stored := echoedSpec[postgres.ProjectSpec](nil, []byte(`{"spec":{"display_name":"a","history_retention_duration":"604800s"}}`), "", projectOneofGroups)
	spec := echoedSpec(stored, []byte(`{"spec":{"display_name":"b"}}`), "spec.display_name,spec.history_retention_duration", projectOneofGroups)
	require.NotNil(t, spec)
	assert.Equal(t, "b", spec.DisplayName)
	require.NotNil(t, spec.HistoryRetentionDuration)
}

func TestEchoedSpecUpdateKeepsOneofOutsideMask(t *testing.T) {
	stored := echoedSpec[postgres.BranchSpec](nil, []byte(`{"spec":{"ttl":"3600s"}}`), "", branchOneofGroups)
	spec := echoedSpec(stored, []byte(`{"spec":{"is_protected":true,"no_expiry":true}}`), "spec.is_protected", branchOneofGroups)
	require.NotNil(t, spec)
	assert.True(t, spec.IsProtected)
	assert.NotNil(t, spec.Ttl, "a oneof the mask does not cover keeps its stored member")
	assert.False(t, spec.NoExpiry)
}

func TestMaskAppliesWildcardCoversEveryField(t *testing.T) {
	body := map[string]any{"spec": map[string]any{"is_protected": true}}
	assert.True(t, maskApplies("*", body, "spec.is_protected"))
	assert.False(t, maskApplies("*", body, "spec.disabled"), "an omitted field is not written")
}

func TestApplyRoleSpecMaskWildcardIsWholeSpec(t *testing.T) {
	existing := roleStatusFromSpec(&postgres.RoleRoleSpec{Attributes: &postgres.RoleAttributes{Createdb: true}})
	desired := roleStatusFromSpec(&postgres.RoleRoleSpec{Attributes: &postgres.RoleAttributes{Createrole: true}})
	body := map[string]any{"spec": map[string]any{"attributes": map[string]any{"createrole": true}}}
	status := applyRoleSpecMask(existing, desired, []string{"*"}, body)
	assert.True(t, status.Attributes.Createrole)
	assert.True(t, status.Attributes.Createdb, "an omitted attribute keeps its value, as under spec")
}

func TestApplyDatabaseSpecMaskWildcardIsWholeSpec(t *testing.T) {
	existing := &postgres.DatabaseDatabaseStatus{PostgresDatabase: "a", Role: "r1"}
	desired := &postgres.DatabaseDatabaseStatus{PostgresDatabase: "b", Role: "r2"}
	status := applyDatabaseSpecMask(existing, desired, []string{"*"})
	assert.Equal(t, "b", status.PostgresDatabase)
	assert.Equal(t, "r2", status.Role)
}
