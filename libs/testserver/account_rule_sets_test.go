package testserver

import (
	"encoding/json"
	"net/url"
	"testing"

	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/stretchr/testify/require"
)

func TestAccountRuleSetLifecycle(t *testing.T) {
	ws := NewFakeWorkspace("http://test", "dbapi0test")
	created := ws.ServicePrincipalsCreate(Request{Body: []byte(`{"displayName":"principal"}`), Token: "dbapi0test"}).(Response)
	require.Equal(t, 0, created.StatusCode)
	sp := created.Body.(iam.ServicePrincipal)
	name := "accounts/account/servicePrincipals/" + sp.ApplicationId + "/ruleSets/default"
	request := Request{URL: &url.URL{RawQuery: url.Values{"name": {name}}.Encode()}}

	initial := ws.GetAccountRuleSet(request).(Response)
	require.Equal(t, 0, initial.StatusCode)
	ruleSet := initial.Body.(iam.RuleSetResponse)
	require.Equal(t, "1", ruleSet.Etag)
	require.Equal(t, []iam.GrantRule{{Role: "roles/servicePrincipal.manager", Principals: []string{"users/" + TestUser.UserName}}}, ruleSet.GrantRules)

	updated := iam.UpdateRuleSetRequest{Name: name, RuleSet: iam.RuleSetUpdateRequest{
		Name: name, Etag: ruleSet.Etag,
		GrantRules: []iam.GrantRule{{Role: "roles/servicePrincipal.user", Principals: []string{"groups/team"}}},
	}}
	body, err := json.Marshal(updated)
	require.NoError(t, err)
	result := ws.UpdateAccountRuleSet(Request{Body: body}).(Response)
	require.Equal(t, 0, result.StatusCode)
	require.Equal(t, "2", result.Body.(iam.RuleSetResponse).Etag)
	require.Equal(t, result.Body, ws.GetAccountRuleSet(request).(Response).Body)

	removed := ws.ServicePrincipalsDelete(Request{}, sp.Id).(Response)
	require.Equal(t, 0, removed.StatusCode)
	require.Equal(t, 404, ws.GetAccountRuleSet(request).(Response).StatusCode)
	require.Equal(t, 404, ws.UpdateAccountRuleSet(Request{Body: body}).(Response).StatusCode)
}
