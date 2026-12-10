package testserver

import (
	"net/url"
	"testing"

	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/stretchr/testify/require"
)

func TestAccountRuleSetCreator(t *testing.T) {
	ws := NewFakeWorkspace("http://workspace.test", "dbapi0test")
	created := ws.ServicePrincipalsCreate(Request{Body: []byte(`{"displayName":"principal"}`), Token: "dbapi0test"}).(Response)
	require.Equal(t, 0, created.StatusCode)
	sp := created.Body.(iam.ServicePrincipal)
	name := "accounts/account/servicePrincipals/" + sp.ApplicationId + "/ruleSets/default"
	request := Request{URL: &url.URL{RawQuery: url.Values{"name": {name}}.Encode()}}

	initial := ws.GetAccountRuleSet(request).(Response)
	require.Equal(t, 0, initial.StatusCode)
	ruleSet := initial.Body.(iam.RuleSetResponse)
	require.Equal(t, []iam.GrantRule{{Role: "roles/servicePrincipal.manager", Principals: []string{"users/" + TestUser.UserName}}}, ruleSet.GrantRules)
}
