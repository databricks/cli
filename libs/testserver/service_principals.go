package testserver

import (
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/databricks/cli/libs/iamutil"
	"github.com/databricks/databricks-sdk-go/service/iam"
)

// The workspace SCIM ServicePrincipals API. A create without entitlements grants workspace-access.
// PATCH accepts but does not apply displayName, replaces active and entitlements, adds to groups, and answers 400 for any
// other operation or path. The fake accepts a caller-supplied applicationId, as a workspace with
// account-level identities does, and generates one otherwise.

// servicePrincipalDefaultEntitlement is granted on create when the request has no entitlements attribute.
const servicePrincipalDefaultEntitlement = "workspace-access"

// servicePrincipalCreateBody is the writable part of a create request. Active is a pointer so that
// an omitted flag is told apart from false.
type servicePrincipalCreateBody struct {
	DisplayName   string             `json:"displayName"`
	ApplicationId string             `json:"applicationId"`
	Active        *bool              `json:"active"`
	Entitlements  []iam.ComplexValue `json:"entitlements"`
}

func (s *FakeWorkspace) ServicePrincipalsCreate(req Request) any {
	var body servicePrincipalCreateBody
	if err := json.Unmarshal(req.Body, &body); err != nil {
		return Response{StatusCode: 400, Body: fmt.Sprintf("request parsing error: %s", err)}
	}
	if body.DisplayName == "" {
		return Response{StatusCode: 400, Body: "displayName is required"}
	}

	defer s.LockUnlock()()

	sp := iam.ServicePrincipal{
		Id:            strconv.FormatInt(nextID(), 10),
		ApplicationId: body.ApplicationId,
		DisplayName:   body.DisplayName,
		Active:        true,
	}
	if body.Active != nil {
		sp.Active = *body.Active
	}
	if sp.ApplicationId == "" {
		sp.ApplicationId = nextUUID()
	}
	if body.Entitlements != nil {
		sp.Entitlements = body.Entitlements
	} else {
		sp.Entitlements = []iam.ComplexValue{{Value: servicePrincipalDefaultEntitlement}}
	}
	s.ServicePrincipals[sp.Id] = sp
	for name := range s.ruleSets {
		if ruleSetPrincipalID(name) == sp.ApplicationId {
			delete(s.ruleSets, name)
		}
	}
	user, principal := iamutil.NormalizePrincipal(userForToken(req.Token).UserName, "")
	if principal != "" {
		s.spCreators[sp.ApplicationId] = "servicePrincipals/" + principal
	} else {
		s.spCreators[sp.ApplicationId] = "users/" + user
	}
	delete(s.deletedPrincipalApps, sp.ApplicationId)

	return Response{Body: sp}
}

func (s *FakeWorkspace) ServicePrincipalsGet(req Request, id string) any {
	defer s.LockUnlock()()

	sp, ok := s.ServicePrincipals[id]
	if !ok {
		return Response{StatusCode: 404}
	}
	return Response{Body: sp}
}

func (s *FakeWorkspace) ServicePrincipalsPatch(req Request, id string) any {
	var request iam.PatchServicePrincipalRequest
	if err := json.Unmarshal(req.Body, &request); err != nil {
		return Response{StatusCode: 400, Body: fmt.Sprintf("request parsing error: %s", err)}
	}
	if len(request.Operations) == 0 {
		return Response{StatusCode: 400, Body: "Operations must not be empty"}
	}

	defer s.LockUnlock()()

	sp, ok := s.ServicePrincipals[id]
	if !ok {
		return Response{StatusCode: 404}
	}
	for _, op := range request.Operations {
		var err error
		switch {
		case op.Op == iam.PatchOpReplace && op.Path == "displayName":
			_, err = decodePatchValue[string](op.Value)
		case op.Op == iam.PatchOpReplace && op.Path == "active":
			sp.Active, err = decodePatchValue[bool](op.Value)
		case op.Op == iam.PatchOpReplace && op.Path == "entitlements":
			sp.Entitlements, err = decodePatchValue[[]iam.ComplexValue](op.Value)
		case op.Op == iam.PatchOpAdd && op.Path == "groups":
			var added []iam.ComplexValue
			added, err = decodePatchValue[[]iam.ComplexValue](op.Value)
			sp.Groups = append(sp.Groups, added...)
		default:
			return Response{StatusCode: 400, Body: fmt.Sprintf("unsupported patch operation %q on %q", op.Op, op.Path)}
		}
		if err != nil {
			return Response{StatusCode: 400, Body: fmt.Sprintf("invalid value for %q: %s", op.Path, err)}
		}
	}
	s.ServicePrincipals[id] = sp

	return Response{}
}

func (s *FakeWorkspace) ServicePrincipalsDelete(req Request, id string) any {
	defer s.LockUnlock()()

	sp, ok := s.ServicePrincipals[id]
	if !ok {
		return Response{StatusCode: 404}
	}
	s.deletedPrincipalApps[sp.ApplicationId] = true
	delete(s.ServicePrincipals, id)

	return Response{}
}

// decodePatchValue converts an operation value, which the SDK decodes as any, into T.
func decodePatchValue[T any](value any) (T, error) {
	var out T
	data, err := json.Marshal(value)
	if err != nil {
		return out, err
	}
	err = json.Unmarshal(data, &out)
	return out, err
}
