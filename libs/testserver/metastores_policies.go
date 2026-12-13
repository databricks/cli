package testserver

import (
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/databricks/databricks-sdk-go/service/catalog"
)

// The metastores and usage policies that metastore and usage policy lookups list. Only Assume
// makes new ones.

// UsagePolicy is a usage policy of the workspace's serverless-policy index, with the fields
// GET /api/2.0/serverless-policies returns.
type UsagePolicy struct {
	PolicyID   string `json:"policy_id"`
	PolicyName string `json:"policy_name"`
}

func addMetastoreAndPolicyHandlers(server *Server) {
	server.Handle("GET", "/api/2.1/unity-catalog/metastores", func(req Request) any {
		return req.Workspace.metastoresList(req)
	})
	server.Handle("GET", "/api/2.0/serverless-policies", func(req Request) any {
		return req.Workspace.usagePoliciesList(req)
	})
}

// metastoresList lists the metastore assigned to the workspace and then the others, in the
// order of their IDs.
func (s *FakeWorkspace) metastoresList(req Request) Response {
	defer s.LockUnlock()()

	all := []catalog.MetastoreInfo{{MetastoreId: TestMetastore.MetastoreId, Name: testMetastoreName}}
	for _, id := range slices.Sorted(maps.Keys(s.Metastores)) {
		all = append(all, s.Metastores[id])
	}
	start, end, next, bad := tokenPage(req.URL.Query(), len(all), "max_results", len(all))
	if bad != nil {
		return *bad
	}
	return Response{Body: catalog.ListMetastoresResponse{Metastores: all[start:end], NextPageToken: next}}
}

// usagePoliciesList lists the usage policies whose name contains filter_by.policy_name, ignoring
// case, as the index does. It refuses another filter.
func (s *FakeWorkspace) usagePoliciesList(req Request) Response {
	query := req.URL.Query()
	for key := range query {
		if strings.HasPrefix(key, "filter_by.") && key != "filter_by.policy_name" {
			return Response{StatusCode: http.StatusBadRequest, Body: map[string]string{
				"error_code": "INVALID_PARAMETER_VALUE",
				"message":    "the test server does not support " + key + " when listing usage policies",
			}}
		}
	}
	name := strings.ToLower(query.Get("filter_by.policy_name"))

	defer s.LockUnlock()()

	var matches []UsagePolicy
	for _, id := range slices.Sorted(maps.Keys(s.UsagePolicies)) {
		if p := s.UsagePolicies[id]; strings.Contains(strings.ToLower(p.PolicyName), name) {
			matches = append(matches, p)
		}
	}
	start, end, next, bad := tokenPage(query, len(matches), "page_size", 1000)
	if bad != nil {
		return *bad
	}
	return Response{Body: map[string]any{"policies": matches[start:end], "next_page_token": next}}
}

// addMetastore adds a metastore called name and returns its ID.
func (s *FakeWorkspace) addMetastore(name string) string {
	defer s.LockUnlock()()

	metastore := catalog.MetastoreInfo{MetastoreId: nextUUID(), Name: name, Owner: s.CurrentUser().UserName}
	if s.Metastores == nil {
		s.Metastores = map[string]catalog.MetastoreInfo{}
	}
	s.Metastores[metastore.MetastoreId] = metastore
	return metastore.MetastoreId
}

// addUsagePolicy adds a usage policy called name and returns its ID.
func (s *FakeWorkspace) addUsagePolicy(name string) string {
	defer s.LockUnlock()()

	policy := UsagePolicy{PolicyID: nextUUID(), PolicyName: name}
	if s.UsagePolicies == nil {
		s.UsagePolicies = map[string]UsagePolicy{}
	}
	s.UsagePolicies[policy.PolicyID] = policy
	return policy.PolicyID
}
