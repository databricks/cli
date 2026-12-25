package testserver

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Membership belongs to a principal, not to the workspace: a group the user joins is not one a
// service principal or a guest of the same workspace sees on the parent-groups endpoint.
func TestParentGroupsAreKeptPerPrincipal(t *testing.T) {
	server := New(t)
	AddDefaultHandlers(server)
	server.AddGroups(UserNameTokenPrefix+"u", []string{"team"}, nil)

	ws := server.getWorkspaceForToken(UserNameTokenPrefix + "u")
	names := func(token string) []string {
		resp, ok := ws.IdentityMeTransitiveParentGroups(token).(map[string]any)
		require.True(t, ok)
		var out []string
		for _, g := range resp["me_transitive_parent_groups"].([]map[string]any) {
			out = append(out, g["group_name"].(string))
		}
		return out
	}

	assert.Contains(t, names(UserNameTokenPrefix+"u"), "team")
	assert.NotContains(t, names(ServicePrincipalTokenPrefix+"sp"), "team")
	assert.NotContains(t, names(GuestServicePrincipalTokenPrefix+"g"), "team")
}
