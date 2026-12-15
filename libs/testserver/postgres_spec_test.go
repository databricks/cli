package testserver

import (
	"fmt"
	"net/url"
	"strings"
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
	spec := echoedSpec(stored, []byte(`{"spec":{"display_name":"b"}}`), "spec.display_name", projectOneofGroups)
	require.NotNil(t, spec)
	assert.Equal(t, "b", spec.DisplayName)
	require.NotNil(t, spec.HistoryRetentionDuration, "a field outside the mask keeps its stored value")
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
	body := map[string]any{"spec": map[string]any{"attributes": map[string]any{"bypassrls": false, "createdb": false, "createrole": true}}}
	status := applyRoleSpecMask(existing, desired, []string{"*"}, body)
	assert.True(t, status.Attributes.Createrole)
	assert.False(t, status.Attributes.Createdb, "* applies every attribute, which it requires in the body")
}

func TestApplyDatabaseSpecMaskPatchesFromBody(t *testing.T) {
	existing := &postgres.DatabaseDatabaseStatus{PostgresDatabase: "a", Role: "r1"}
	desired := &postgres.DatabaseDatabaseStatus{Role: "r2"}
	roleOnly := map[string]any{"spec": map[string]any{"role": "r2"}}
	for _, mask := range []string{"spec", "*", ""} {
		paths := strings.Split(mask, ",")
		if mask == "" {
			paths = nil
		}
		status := applyDatabaseSpecMask(existing, desired, paths, roleOnly)
		assert.Equal(t, "r2", status.Role, mask)
		assert.Equal(t, "a", status.PostgresDatabase, "an omitted field keeps its status, mask %q", mask)
	}
}

func maskedRequest(mask, body string) Request {
	return Request{URL: &url.URL{RawQuery: url.Values{"update_mask": {mask}}.Encode()}, Body: []byte(body)}
}

func TestMaskAppliesEmptyMaskIsWholeBody(t *testing.T) {
	body := map[string]any{"spec": map[string]any{"is_protected": true}}
	assert.True(t, maskApplies("", body, "spec.is_protected"))
	assert.False(t, maskApplies("", body, "spec.disabled"))
}

func TestMissingRoleAttribute(t *testing.T) {
	assert.Equal(t, "spec.attributes.bypassrls", missingRoleAttribute(maskedRequest("*", `{"spec":{"attributes":{"createrole":true}}}`)))
	assert.Equal(t, "spec.attributes.bypassrls", missingRoleAttribute(maskedRequest("spec.attributes", `{"spec":{"attributes":{"createdb":true,"createrole":true}}}`)))
	assert.Equal(t, "spec.attributes.createrole", missingRoleAttribute(maskedRequest("spec.attributes", `{"spec":{"attributes":{"createdb":true}}}`)), "createrole is reported first")
	assert.Equal(t, "spec.attributes.createdb", missingRoleAttribute(maskedRequest("spec.attributes.createdb", `{"spec":{}}`)))
	assert.Empty(t, missingRoleAttribute(maskedRequest("spec.attributes", `{"spec":{"attributes":{"bypassrls":false,"createdb":false,"createrole":true}}}`)))
	assert.Empty(t, missingRoleAttribute(maskedRequest("spec", `{"spec":{"attributes":{"createrole":true}}}`)), "spec keeps an omitted attribute")
}

func TestMaskAppliesEmptyMapKeepsStored(t *testing.T) {
	body := map[string]any{"spec": map[string]any{"settings": map[string]any{"pg_settings": map[string]any{}}}}
	assert.False(t, maskApplies("spec.settings.pg_settings", body, "spec.settings.pg_settings"))
	body = map[string]any{"spec": map[string]any{"settings": map[string]any{"pg_settings": map[string]any{"a": "1"}}}}
	assert.True(t, maskApplies("spec.settings.pg_settings", body, "spec.settings.pg_settings"))
}

func TestApplyDatabaseSpecMaskMatchesWholeToken(t *testing.T) {
	existing := &postgres.DatabaseDatabaseStatus{PostgresDatabase: "a", Role: "r1"}
	desired := &postgres.DatabaseDatabaseStatus{PostgresDatabase: "b"}
	status := applyDatabaseSpecMask(existing, desired, []string{"*.typo"}, nil)
	assert.Equal(t, "r1", status.Role, "a malformed path is not the wildcard")
}

func TestEchoedSpecMaskedMapOmittedLeavesEcho(t *testing.T) {
	stored := echoedSpec[postgres.EndpointSpec](nil, []byte(`{"spec":{"endpoint_type":"ENDPOINT_TYPE_READ_WRITE","settings":{"pg_settings":{"a":"1"}}}}`), "", endpointOneofGroups)
	for _, body := range []string{`{"spec":{"settings":{}}}`, `{"spec":{"settings":{"pg_settings":{}}}}`} {
		spec := echoedSpec(stored, []byte(body), "spec.settings.pg_settings", endpointOneofGroups)
		require.NotNil(t, spec)
		assert.Empty(t, spec.Settings.PgSettings, body)
		assert.Equal(t, postgres.EndpointType("ENDPOINT_TYPE_READ_WRITE"), spec.EndpointType, "fields outside the mask stay")
	}
}

func TestValidateDatabaseUpdate(t *testing.T) {
	roleOnly := `{"spec":{"role":"r"}}`
	dbOnly := `{"spec":{"postgres_database":"d"}}`
	both := `{"spec":{"postgres_database":"d","role":"r"}}`
	for _, tc := range []struct {
		mask, body string
		wantErr    string
	}{
		{
			mask: "spec",
			body: roleOnly,
		},
		{
			mask:    "spec",
			body:    dbOnly,
			wantErr: "Field 'spec.role' is required",
		},
		{
			mask:    "*",
			body:    dbOnly,
			wantErr: "Field 'spec.role' is required",
		},
		{
			mask:    "*",
			body:    roleOnly,
			wantErr: "Field 'spec.postgres_database' is in update_mask but not provided",
		},
		{
			mask: "*",
			body: both,
		},
		{
			mask:    "spec.postgres_database",
			body:    roleOnly,
			wantErr: "Field 'spec.postgres_database' is in update_mask but not provided",
		},
		{
			mask: "spec.postgres_database",
			body: dbOnly,
		},
		{
			mask:    "spec.role",
			body:    dbOnly,
			wantErr: "Field 'spec.role' is required",
		},
	} {
		resp := validateDatabaseUpdate(maskedRequest(tc.mask, tc.body))
		if tc.wantErr == "" {
			assert.Nil(t, resp, "%s %s", tc.mask, tc.body)
			continue
		}
		require.NotNil(t, resp, "%s %s", tc.mask, tc.body)
		assert.Contains(t, fmt.Sprint(resp.Body), tc.wantErr, "%s %s", tc.mask, tc.body)
	}
}

func TestMissingMaskedFieldMessageNamesRequiredChild(t *testing.T) {
	for _, body := range []string{`{"spec":{"endpoint_type":"ENDPOINT_TYPE_READ_WRITE"}}`, `{"spec":{"settings":{}}}`} {
		assert.Equal(t, "spec.settings.pg_settings", missingMaskedField(maskedRequest("spec.settings", body), nil), body)
	}
	assert.Empty(t, missingMaskedField(maskedRequest("spec.settings", `{"spec":{"settings":{"pg_settings":{"a":"1"}}}}`), nil))
}

func TestMaskPathsTrimsAndDropsEmpty(t *testing.T) {
	assert.Equal(t, []string{"spec.a", "spec.b"}, maskPaths("spec.a, spec.b,"))
	assert.Empty(t, maskPaths(""))
}
