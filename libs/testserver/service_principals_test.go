package testserver

import (
	"encoding/json"
	"net/http"
	"net/url"
	"testing"

	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func listServicePrincipals(t *testing.T, e *Embedded, query url.Values) (int, iam.ListServicePrincipalResponse) {
	status, body := call(t, e, http.MethodGet, embeddedTestHost+"/api/2.0/preview/scim/v2/ServicePrincipals?"+query.Encode(), "", "")
	var resp iam.ListServicePrincipalResponse
	if status == http.StatusOK {
		require.NoError(t, json.Unmarshal([]byte(body), &resp))
	}
	return status, resp
}

func TestServicePrincipalsCreateGetList(t *testing.T) {
	e := newTestEmbedded(t)
	var created []iam.ServicePrincipal
	for _, name := range []string{"a", "b", "a"} {
		status, body := call(t, e, http.MethodPost, embeddedTestHost+"/api/2.0/preview/scim/v2/ServicePrincipals", "", `{"displayName": "`+name+`"}`)
		require.Equal(t, http.StatusOK, status, body)
		var sp iam.ServicePrincipal
		require.NoError(t, json.Unmarshal([]byte(body), &sp))
		assert.NotEmpty(t, sp.Id)
		assert.NotEmpty(t, sp.ApplicationId)
		created = append(created, sp)
	}

	status, body := call(t, e, http.MethodGet, embeddedTestHost+"/api/2.0/preview/scim/v2/ServicePrincipals/"+created[1].Id, "", "")
	require.Equal(t, http.StatusOK, status, body)
	assert.Contains(t, body, `"displayName": "b"`)

	status, _ = call(t, e, http.MethodGet, embeddedTestHost+"/api/2.0/preview/scim/v2/ServicePrincipals/nope", "", "")
	assert.Equal(t, http.StatusNotFound, status)

	status, list := listServicePrincipals(t, e, url.Values{"filter": {"displayName eq 'a'"}})
	require.Equal(t, http.StatusOK, status)
	assert.Equal(t, int64(2), list.TotalResults)
	assert.Len(t, list.Resources, 2)

	status, list = listServicePrincipals(t, e, url.Values{"filter": {`applicationId eq "` + created[1].ApplicationId + `"`}})
	require.Equal(t, http.StatusOK, status)
	require.Len(t, list.Resources, 1)
	assert.Equal(t, "b", list.Resources[0].DisplayName)

	// Pages, as the SDK walks them: past the end is an empty page.
	status, list = listServicePrincipals(t, e, url.Values{"startIndex": {"2"}, "count": {"1"}})
	require.Equal(t, http.StatusOK, status)
	assert.Len(t, list.Resources, 1)
	assert.Equal(t, int64(2), list.StartIndex)
	status, list = listServicePrincipals(t, e, url.Values{"startIndex": {"4"}})
	require.Equal(t, http.StatusOK, status)
	assert.Empty(t, list.Resources)

	status, _ = listServicePrincipals(t, e, url.Values{"filter": {"displayName co 'a'"}})
	assert.Equal(t, http.StatusBadRequest, status)
}
