package testserver

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"

	"github.com/databricks/databricks-sdk-go/service/catalog"
)

// Check the target against the same UC collections that back the resource APIs.
func (s *FakeWorkspace) checkSecurable(
	kind catalog.SecurableType, name string,
) *Response {
	key := strings.ToLower(name)
	var ok bool
	label := string(kind)
	switch kind {
	case catalog.SecurableTypeMetastore:
		_, ok = s.Metastores[key]
	case catalog.SecurableTypeCatalog:
		_, ok = lookupSecurable(s.Catalogs, name)
		label = "Catalog"
	case catalog.SecurableTypeSchema:
		_, ok = lookupSecurable(s.Schemas, name)
		label = "Schema"
	case catalog.SecurableTypeTable:
		_, ok = s.Tables[key]
		label = "Table"
	case catalog.SecurableTypeVolume:
		_, ok = s.Volumes[volumeKey(name)]
	case catalog.SecurableTypeFunction:
		_, ok = s.Functions[key]
		label = "Function"
	case catalog.SecurableTypeModel, "REGISTERED_MODEL":
		_, ok = s.RegisteredModels[modelKey(name)]
	case catalog.SecurableTypeExternalLocation:
		_, ok = s.ExternalLocations[key]
		label = "External Location"
	case catalog.SecurableTypeConnection:
		_, ok = s.Connections[key]
		label = "Connection"
	case catalog.SecurableTypeModelService:
		_, ok = lookupSecurable(s.ModelServices, name)
	case catalog.SecurableTypeMcpService:
		_, ok = lookupSecurable(s.McpServices, name)
	default:
		resp := invalidParameter("Unsupported securable type: " + string(kind))
		return &resp
	}
	if ok {
		return nil
	}
	resp := ucDoesNotExist(string(kind)+"_DOES_NOT_EXIST", label, name)
	return &resp
}

func isCatalogChild(kind catalog.SecurableType) bool {
	// Dots in external location names do not indicate UC parents.
	catalogChildren := []catalog.SecurableType{
		catalog.SecurableTypeSchema, catalog.SecurableTypeTable,
		catalog.SecurableTypeVolume, catalog.SecurableTypeFunction,
		catalog.SecurableTypeModel, "REGISTERED_MODEL",
		catalog.SecurableTypeModelService, catalog.SecurableTypeMcpService,
	}
	return slices.Contains(catalogChildren, kind)
}

// Policies and access request destinations inherit from the nearest parent first.
func securableHierarchy(target catalog.Securable) []catalog.Securable {
	chain := []catalog.Securable{target}
	if target.Type == catalog.SecurableTypeMetastore {
		return chain
	}
	var parts []string
	if isCatalogChild(target.Type) {
		parts = strings.Split(target.FullName, ".")
	}
	if len(parts) == 3 {
		chain = append(chain, catalog.Securable{
			Type:     catalog.SecurableTypeSchema,
			FullName: parts[0] + "." + parts[1],
		})
	}
	if len(parts) >= 2 {
		chain = append(chain, catalog.Securable{
			Type:     catalog.SecurableTypeCatalog,
			FullName: parts[0],
		})
	}
	return append(chain, catalog.Securable{
		Type:     catalog.SecurableTypeMetastore,
		FullName: TestMetastore.MetastoreId,
	})
}

func requestSecurable(req Request) catalog.Securable {
	kind := strings.ReplaceAll(strings.ToUpper(req.Vars["type"]), "-", "_")
	return catalog.Securable{
		Type:     catalog.SecurableType(kind),
		FullName: req.Vars["name"],
	}
}

func hasPolicyOptions(p catalog.PolicyInfo) bool {
	switch p.PolicyType {
	case catalog.PolicyTypePolicyTypeColumnMask:
		return p.ColumnMask != nil && p.ColumnMask.FunctionName != ""
	case catalog.PolicyTypePolicyTypeRowFilter:
		return p.RowFilter != nil && p.RowFilter.FunctionName != ""
	case catalog.PolicyTypePolicyTypeGrant:
		return p.Grant != nil && len(p.Grant.Privileges) > 0
	case catalog.PolicyTypePolicyTypeDeny:
		return p.Deny != nil && len(p.Deny.Privileges) > 0
	case catalog.PolicyTypePolicyTypeService:
		return p.Service != nil
	}
	return false
}

func createPolicy(req Request) any {
	var policy catalog.PolicyInfo
	if err := json.Unmarshal(req.Body, &policy); err != nil {
		return invalidParameter(err.Error())
	}
	if policy.Name == "" || len(policy.ToPrincipals) == 0 ||
		policy.ForSecurableType == "" || !hasPolicyOptions(policy) {
		return invalidParameter(
			"Specify the policy name, principals, target type and options.")
	}

	s := req.Workspace
	defer s.LockUnlock()()

	kind, name := policy.OnSecurableType, policy.OnSecurableFullname
	if missing := s.checkSecurable(kind, name); missing != nil {
		return *missing
	}
	policies := s.metadataForWrite(grantsKey(string(kind), name)).policies
	if _, exists := policies[policy.Name]; exists {
		return apiError(http.StatusConflict, "RESOURCE_ALREADY_EXISTS",
			"Policy already exists: "+policy.Name)
	}
	policy.Id = nextUUID()
	policy.CreatedAt = req.nowMilli()
	policy.UpdatedAt = policy.CreatedAt
	policy.CreatedBy = s.CurrentUser().UserName
	policy.UpdatedBy = policy.CreatedBy
	policies[policy.Name] = policy
	return policy
}

func (s *FakeWorkspace) policiesFor(kind, name string) map[string]catalog.PolicyInfo {
	return valueOrZero(s.ucMetadata[grantsKey(kind, name)]).policies
}

func policyByName(req Request) any {
	s := req.Workspace
	defer s.LockUnlock()()

	name := req.Vars["policy"]
	policies := s.policiesFor(req.Vars["type"], req.Vars["name"])
	policy, ok := policies[name]
	if !ok {
		return apiError(http.StatusNotFound, "NOT_FOUND", "Policy not found: "+name)
	}
	if req.Method == http.MethodDelete {
		delete(policies, name)
		return catalog.DeletePolicyResponse{}
	}
	return policy
}

func listPolicies(req Request) any {
	s := req.Workspace
	defer s.LockUnlock()()

	target := requestSecurable(req)
	if missing := s.checkSecurable(target.Type, target.FullName); missing != nil {
		return *missing
	}
	scopes := []catalog.Securable{target}
	if req.URL.Query().Get("include_inherited") == "true" {
		scopes = securableHierarchy(target)
	}
	var policies []catalog.PolicyInfo
	for _, scope := range scopes {
		direct := s.policiesFor(string(scope.Type), scope.FullName)
		policies = append(policies, listChildren(direct, "")...)
	}
	page, next, invalid := pageUCItems(req, policies)
	if invalid != nil {
		return *invalid
	}
	return catalog.ListPoliciesResponse{Policies: page, NextPageToken: next}
}
