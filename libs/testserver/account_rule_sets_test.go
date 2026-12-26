package testserver

import (
	"net/url"
	"testing"

	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/stretchr/testify/require"
)

func TestAccountRuleSetCreator(t *testing.T) {
	ws := NewFakeWorkspace("http://workspace.test", "dbapi0test")
	created := ws.SCIMCreate("ServicePrincipals", Request{Body: []byte(`{"displayName":"principal"}`), Token: "dbapi0test"})
	require.Equal(t, 201, created.StatusCode)
	sp := created.Body.(map[string]any)
	name := "accounts/account/servicePrincipals/" + sp["applicationId"].(string) + "/ruleSets/default"
	request := Request{URL: &url.URL{RawQuery: url.Values{"name": {name}}.Encode()}}

	initial := ws.GetAccountRuleSet(request).(Response)
	require.Equal(t, 0, initial.StatusCode)
	ruleSet := initial.Body.(iam.RuleSetResponse)
	require.Equal(t, []iam.GrantRule{{Role: "roles/servicePrincipal.manager", Principals: []string{"users/" + TestUser.UserName}}}, ruleSet.GrantRules)
}
