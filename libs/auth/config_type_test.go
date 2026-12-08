package auth

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestHasUnifiedHostSignal(t *testing.T) {
	cases := []struct {
		name         string
		discoveryURL string
		want         bool
	}{
		{name: "no signal", want: false},
		{name: "account-scoped OIDC", discoveryURL: "https://spog.databricks.com/oidc/accounts/acct-123/.well-known/oauth-authorization-server", want: true},
		{name: "workspace-scoped OIDC", discoveryURL: "https://workspace.databricks.com/oidc/.well-known/oauth-authorization-server", want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, HasUnifiedHostSignal(tc.discoveryURL))
		})
	}
}
