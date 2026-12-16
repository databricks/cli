package testserver

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/databricks/cli/libs/iamutil"
)

// scimResourceTypes describes each SCIM resource type that a workspace serves, by the
// last segment of its endpoint.
var scimResourceTypes = map[string]struct {
	// name is the type's name in the detail of an error.
	name string
	// schema is the schema of the type's resources.
	schema string
}{
	"Users":             {"User", "urn:ietf:params:scim:schemas:core:2.0:User"},
	"Groups":            {"Group", "urn:ietf:params:scim:schemas:core:2.0:Group"},
	"ServicePrincipals": {"ServicePrincipal", "urn:ietf:params:scim:schemas:core:2.0:ServicePrincipal"},
}

// scimResource is a SCIM resource as a JSON object, since a PATCH operation and a list
// filter address its attributes by name.
type scimResource = map[string]any

// scimError is a SCIM error response, whose status is a string.
func scimError(statusCode int, scimType, detail string) Response {
	body := map[string]any{
		"schemas": []string{"urn:ietf:params:scim:api:messages:2.0:Error"},
		"detail":  detail,
		"status":  strconv.Itoa(statusCode),
	}
	if scimType != "" {
		body["scimType"] = scimType
	}
	return Response{StatusCode: statusCode, Body: body}
}

// decodeSCIM decodes a request body that holds one JSON value into v, keeping numbers as
// json.Number so that a stored resource keeps the digits that the client sent.
func decodeSCIM(body []byte, v any) *Response {
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	if err := decoder.Decode(v); err != nil {
		return scimBadRequest("invalidSyntax", fmt.Sprintf("Request is unparsable: %s", err))
	}
	var trailing json.RawMessage
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return scimBadRequest("invalidSyntax", "Request is unparsable: data after the JSON value")
	}
	return nil
}

// newSCIMStore is the SCIM store that a workspace starts with: each identity that /Me can
// return, since a workspace serves the tokens of both. They share an ID, which is unique
// within each resource type.
func newSCIMStore() map[string]map[string]scimResource {
	return map[string]map[string]scimResource{
		"Users": {TestUser.Id: {
			"id":       TestUser.Id,
			"userName": TestUser.UserName,
			"schemas":  []any{scimResourceTypes["Users"].schema},
		}},
		"ServicePrincipals": {TestUserSP.Id: {
			"id":            TestUserSP.Id,
			"applicationId": TestUserSP.UserName,
			"schemas":       []any{scimResourceTypes["ServicePrincipals"].schema},
		}},
	}
}

// scimResources returns the resources of a type, keyed by ID. Call with s.mu held.
func (s *FakeWorkspace) scimResources(resourceType string) map[string]scimResource {
	if s.scim[resourceType] == nil {
		s.scim[resourceType] = map[string]scimResource{}
	}
	return s.scim[resourceType]
}

// scimResourceNotFound is the 404 of a request for a resource that doesn't exist.
func scimResourceNotFound(resourceType, id string) Response {
	return scimError(http.StatusNotFound, "", fmt.Sprintf("%s with id %s not found.", scimResourceTypes[resourceType].name, id))
}

// newSCIMResource decodes the body of a create or replace request into a resource with
// the given ID. Without schemas, it gets the type's schema, as the API sets it.
func newSCIMResource(resourceType, id string, body []byte) (scimResource, *Response) {
	var resource scimResource
	if errResponse := decodeSCIM(body, &resource); errResponse != nil {
		return nil, errResponse
	}
	if resource == nil {
		return nil, scimBadRequest("invalidSyntax", "Request is unparsable: the body is not an object")
	}
	resource["id"] = id
	if _, ok := resource["schemas"]; !ok {
		// A list of any, as a decoded list is, so that a PATCH add merges into it.
		resource["schemas"] = []any{scimResourceTypes[resourceType].schema}
	}
	return resource, nil
}

// SCIMCreate creates a resource with an ID of the server's, which replaces an ID in the
// request. A service principal created without an application ID gets one.
func (s *FakeWorkspace) SCIMCreate(resourceType string, req Request) Response {
	defer s.LockUnlock()()

	resource, errResponse := newSCIMResource(resourceType, strconv.FormatInt(nextID(), 10), req.Body)
	if errResponse != nil {
		return *errResponse
	}
	if _, ok := resource["applicationId"]; resourceType == "ServicePrincipals" && !ok {
		resource["applicationId"] = nextUUID()
	}
	s.scimResources(resourceType)[resource["id"].(string)] = resource
	if resourceType == "ServicePrincipals" {
		if _, ok := resource["entitlements"]; !ok {
			s.spCreatedWithoutEnts[resource["id"].(string)] = true
		}
		s.servicePrincipalCreated(resource["applicationId"].(string), req)
	}
	return Response{StatusCode: http.StatusCreated, Body: resource}
}

// servicePrincipalCreated records the creator of a new service principal, whose account
// rule set follows it, and starts its grants over: a recreated principal holds neither
// the grants of the principal it replaces nor the rule set of one it revives. See
// account_rule_sets.go.
func (s *FakeWorkspace) servicePrincipalCreated(applicationId string, req Request) {
	user, principal := iamutil.NormalizePrincipal(userForToken(req.Token).UserName, "")
	if principal != "" {
		s.spCreators[applicationId] = "servicePrincipals/" + principal
	} else {
		s.spCreators[applicationId] = "users/" + user
	}
	delete(s.ruleSets, applicationId)
	delete(s.deletedPrincipalApps, applicationId)
}

// SCIMGet returns a resource with the attributes that the request selects.
func (s *FakeWorkspace) SCIMGet(resourceType string, req Request) Response {
	defer s.LockUnlock()()

	id := req.Vars["id"]
	resource, ok := s.scimResources(resourceType)[id]
	if !ok {
		return scimResourceNotFound(resourceType, id)
	}
	if resourceType == "ServicePrincipals" {
		// The workspace answers a service principal read with its active flag, which is
		// true unless the principal was deactivated.
		if resource["active"] == nil {
			resource = maps.Clone(resource)
			resource["active"] = true
		}
		// A principal created without entitlements is granted the workspace default,
		// which an explicit empty list suppresses. A PUT replaces the record, so an
		// attribute it omits is cleared rather than defaulted.
		if _, ok := resource["entitlements"]; !ok && s.spCreatedWithoutEnts[id] {
			resource = maps.Clone(resource)
			resource["entitlements"] = []any{map[string]any{"value": "workspace-access"}}
		}
	}
	return Response{Body: projectSCIMResource(resource, req)}
}

// SCIMList returns the page of resources that the request's filter, startIndex and
// count select, in the order of their IDs, or of the string attribute that sortBy names
// when the request sets it. Its filter can test one attribute with eq.
func (s *FakeWorkspace) SCIMList(resourceType string, req Request) Response {
	defer s.LockUnlock()()

	query := req.URL.Query()
	resources := s.scimResources(resourceType)
	var matches []scimResource
	for _, id := range slices.Sorted(maps.Keys(resources)) {
		matches = append(matches, resources[id])
	}

	if filter := query.Get("filter"); filter != "" {
		attribute, value, ok := parseSCIMEqualityFilter(filter)
		if !ok {
			return scimError(http.StatusBadRequest, "invalidFilter", "Bad filter.")
		}
		// A sub-attribute or a multi-valued one would match nothing here, which a golden
		// would show as the API's answer.
		if strings.ContainsAny(attribute, ".[") || slices.ContainsFunc(matches, func(resource scimResource) bool {
			return !isSCIMScalar(resource[attribute])
		}) {
			return scimError(http.StatusBadRequest, "invalidFilter", "Filter is not modeled by the test server: "+filter)
		}
		matches = slices.DeleteFunc(matches, func(resource scimResource) bool {
			return !scimAttributeEquals(resource, attribute, value)
		})
	}

	if sortBy := query.Get("sortBy"); sortBy != "" {
		slices.SortStableFunc(matches, func(a, b scimResource) int {
			first, _ := a[sortBy].(string)
			second, _ := b[sortBy].(string)
			return strings.Compare(first, second)
		})
		if query.Get("sortOrder") == "descending" {
			slices.Reverse(matches)
		}
	}

	// startIndex is 1-based.
	startIndex, _ := strconv.Atoi(query.Get("startIndex"))
	startIndex = max(startIndex, 1)
	count := len(matches)
	if query.Has("count") {
		count, _ = strconv.Atoi(query.Get("count"))
	}
	start := min(startIndex-1, len(matches))
	page := matches[start : start+min(max(count, 0), len(matches)-start)]

	body := map[string]any{
		"schemas":      []string{"urn:ietf:params:scim:api:messages:2.0:ListResponse"},
		"totalResults": len(matches),
		"startIndex":   startIndex,
		"itemsPerPage": len(page),
	}
	// The API leaves Resources out of a page that has none.
	if len(page) > 0 {
		projected := make([]scimResource, len(page))
		for i, resource := range page {
			projected[i] = projectSCIMResource(resource, req)
		}
		body["Resources"] = projected
	}
	return Response{Body: body}
}

// parseSCIMEqualityFilter parses a filter of the form `attribute eq value`, whose value
// is a string in double or single quotes, as the CLI's bundle lookups send it, or a bare
// number or boolean.
func parseSCIMEqualityFilter(filter string) (string, string, bool) {
	attribute, rest, ok := strings.Cut(strings.TrimSpace(filter), " ")
	if !ok {
		return "", "", false
	}
	operator, value, ok := strings.Cut(strings.TrimSpace(rest), " ")
	if !ok || !strings.EqualFold(operator, "eq") {
		return "", "", false
	}
	value = strings.TrimSpace(value)
	switch {
	case strings.HasPrefix(value, `"`):
		unquoted, err := strconv.Unquote(value)
		return attribute, unquoted, err == nil
	case strings.HasPrefix(value, "'"):
		unquoted, closed := strings.CutSuffix(value[1:], "'")
		return attribute, unquoted, closed
	}
	return attribute, value, value != ""
}

// isSCIMScalar reports whether an attribute's value is missing or a single value that an eq
// filter can compare.
func isSCIMScalar(value any) bool {
	switch value.(type) {
	case nil, string, bool, json.Number:
		return true
	}
	return false
}

// scimAttributeEquals reports whether a string, number or boolean attribute has the
// value of an eq filter.
func scimAttributeEquals(fields map[string]any, attribute, value string) bool {
	switch v := fields[attribute].(type) {
	case string, bool, json.Number:
		return fmt.Sprint(v) == value
	}
	return false
}

// projectSCIMResource keeps the id and the attributes that the request's comma-separated
// attributes parameter names, then drops those other than the id that excludedAttributes
// names.
func projectSCIMResource(resource scimResource, req Request) scimResource {
	query := req.URL.Query()
	projected := maps.Clone(resource)
	if attributes := query.Get("attributes"); attributes != "" {
		kept := map[string]bool{"id": true}
		for name := range strings.SplitSeq(attributes, ",") {
			kept[strings.TrimSpace(name)] = true
		}
		for name := range projected {
			if !kept[name] {
				delete(projected, name)
			}
		}
	}
	for name := range strings.SplitSeq(query.Get("excludedAttributes"), ",") {
		// The API always returns the id.
		if name = strings.TrimSpace(name); name != "id" {
			delete(projected, name)
		}
	}
	return projected
}

// SCIMReplace replaces a resource with the request's, which keeps its ID.
func (s *FakeWorkspace) SCIMReplace(resourceType string, req Request) Response {
	defer s.LockUnlock()()

	id := req.Vars["id"]
	resources := s.scimResources(resourceType)
	if _, ok := resources[id]; !ok {
		return scimResourceNotFound(resourceType, id)
	}
	resource, errResponse := newSCIMResource(resourceType, id, req.Body)
	if errResponse != nil {
		return *errResponse
	}
	resources[id] = resource
	// A replaced record holds no workspace defaults: an attribute the request omits is
	// cleared, so a read no longer defaults the entitlements of a service principal.
	delete(s.spCreatedWithoutEnts, id)
	return Response{Body: resource}
}

// scimPatchOperation is an operation of a SCIM PATCH request.
type scimPatchOperation struct {
	Op    string `json:"op"`
	Path  string `json:"path"`
	Value any    `json:"value"`
}

// SCIMPatch applies the operations of a PATCH request to a resource. A path names a
// top-level attribute; a remove's path can also select the members of a multi-valued
// attribute with an eq filter, such as `members[value eq "123"]`. Any operation that
// fails leaves the resource as it was, and no operation changes its ID.
func (s *FakeWorkspace) SCIMPatch(resourceType string, req Request) Response {
	defer s.LockUnlock()()

	id := req.Vars["id"]
	resources := s.scimResources(resourceType)
	resource, ok := resources[id]
	if !ok {
		return scimResourceNotFound(resourceType, id)
	}

	var request struct {
		Operations []scimPatchOperation `json:"Operations"`
	}
	if errResponse := decodeSCIM(req.Body, &request); errResponse != nil {
		return *errResponse
	}

	patched := maps.Clone(resource)
	for _, operation := range request.Operations {
		// Identity-federated workspaces accept a service principal rename through the
		// workspace SCIM endpoint without applying it, since display names are managed
		// at the account level. The bundle verifies the rename after the update and
		// fails the deploy when the workspace ignored it.
		if resourceType == "ServicePrincipals" && strings.EqualFold(operation.Path, "displayName") {
			continue
		}
		if errResponse := applySCIMPatchOperation(patched, operation); errResponse != nil {
			return *errResponse
		}
	}
	patched["id"] = id
	resources[id] = patched
	return Response{StatusCode: http.StatusNoContent}
}

func applySCIMPatchOperation(resource scimResource, operation scimPatchOperation) *Response {
	switch strings.ToLower(operation.Op) {
	case "add", "replace":
		add := strings.EqualFold(operation.Op, "add")
		if operation.Path == "" {
			values, ok := operation.Value.(map[string]any)
			if !ok {
				return scimBadRequest("invalidValue", "An operation without a path needs an object value.")
			}
			for name, value := range values {
				setSCIMAttribute(resource, name, value, add)
			}
			return nil
		}
		if strings.ContainsAny(operation.Path, ".[]") {
			return scimBadRequest("invalidPath", "Path is not modeled by the test server: "+operation.Path)
		}
		setSCIMAttribute(resource, operation.Path, operation.Value, add)
		return nil
	case "remove":
		attribute, filter, hasFilter := strings.Cut(operation.Path, "[")
		if attribute == "" {
			return scimBadRequest("noTarget", "A remove operation needs a path.")
		}
		if strings.Contains(attribute, ".") {
			return scimBadRequest("invalidPath", "Path is not modeled by the test server: "+operation.Path)
		}
		if !hasFilter {
			delete(resource, attribute)
			return nil
		}
		name, value, ok := parseSCIMEqualityFilter(strings.TrimSuffix(filter, "]"))
		elements, isList := resource[attribute].([]any)
		if !ok || !strings.HasSuffix(filter, "]") || !isList {
			return scimBadRequest("invalidPath", "Path is not modeled by the test server: "+operation.Path)
		}
		resource[attribute] = slices.DeleteFunc(slices.Clone(elements), func(element any) bool {
			fields, ok := element.(map[string]any)
			return ok && scimAttributeEquals(fields, name, value)
		})
		return nil
	default:
		return scimBadRequest("invalidSyntax", "Unknown operation: "+operation.Op)
	}
}

func scimBadRequest(scimType, detail string) *Response {
	response := scimError(http.StatusBadRequest, scimType, detail)
	return &response
}

// setSCIMAttribute sets an attribute. An add puts each value of a list that the attribute's
// list doesn't hold yet into it, and the sub-attributes of an object into the attribute's
// object.
func setSCIMAttribute(resource scimResource, name string, value any, add bool) {
	if add {
		switch existing := resource[name].(type) {
		case []any:
			if values, ok := value.([]any); ok {
				merged := slices.Clone(existing)
				for _, v := range values {
					if !slices.ContainsFunc(merged, func(element any) bool { return reflect.DeepEqual(element, v) }) {
						merged = append(merged, v)
					}
				}
				resource[name] = merged
				return
			}
		case map[string]any:
			if values, ok := value.(map[string]any); ok {
				merged := maps.Clone(existing)
				maps.Copy(merged, values)
				resource[name] = merged
				return
			}
		}
	}
	resource[name] = value
}

// SCIMDelete deletes a resource.
func (s *FakeWorkspace) SCIMDelete(resourceType string, req Request) Response {
	defer s.LockUnlock()()

	id := req.Vars["id"]
	resources := s.scimResources(resourceType)
	resource, ok := resources[id]
	if !ok {
		return scimResourceNotFound(resourceType, id)
	}
	delete(resources, id)
	// A deleted service principal can no longer be granted permissions.
	if applicationId, ok := resource["applicationId"].(string); resourceType == "ServicePrincipals" && ok {
		s.deletedPrincipalApps[applicationId] = true
	}
	return Response{StatusCode: http.StatusNoContent}
}
