package testserver

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/databricks/databricks-sdk-go/service/sharing"
)

func recipientDoesNotExist(name string) Response {
	return Response{
		StatusCode: http.StatusNotFound,
		Body: map[string]string{
			"error_code": "RESOURCE_DOES_NOT_EXIST",
			"message":    fmt.Sprintf("Recipient '%s' does not exist.", name),
		},
	}
}

// RecipientCreate creates a Delta Sharing recipient. A TOKEN recipient gets a one-time
// activation link, whose token the recipient-activation API takes.
func (s *FakeWorkspace) RecipientCreate(req Request) Response {
	var request sharing.CreateRecipient
	if err := json.Unmarshal(req.Body, &request); err != nil {
		return Response{
			StatusCode: http.StatusBadRequest,
			Body:       fmt.Sprintf("request parsing error: %s", err),
		}
	}

	defer s.LockUnlock()()

	if _, ok := s.Recipients[request.Name]; ok {
		return Response{
			StatusCode: http.StatusConflict,
			Body: map[string]string{
				"error_code": "RESOURCE_ALREADY_EXISTS",
				"message":    fmt.Sprintf("Recipient '%s' already exists.", request.Name),
			},
		}
	}

	now := req.nowMilli()
	user := s.CurrentUser().UserName
	recipient := sharing.RecipientInfo{
		Id:                             nextUUID(),
		Name:                           request.Name,
		AuthenticationType:             request.AuthenticationType,
		Comment:                        request.Comment,
		DataRecipientGlobalMetastoreId: request.DataRecipientGlobalMetastoreId,
		ExpirationTime:                 request.ExpirationTime,
		IpAccessList:                   request.IpAccessList,
		PropertiesKvpairs:              request.PropertiesKvpairs,
		Owner:                          request.Owner,
		MetastoreId:                    TestMetastore.MetastoreId,
		CreatedAt:                      now,
		CreatedBy:                      user,
		UpdatedAt:                      now,
		UpdatedBy:                      user,
	}
	// The caller owns a recipient that names no owner.
	if recipient.Owner == "" {
		recipient.Owner = user
	}
	if request.AuthenticationType == sharing.AuthenticationTypeToken {
		activationToken := nextUUID()
		recipient.ActivationUrl = s.url + "/delta_sharing/retrieve_config.html?" + activationToken
		recipient.Tokens = []sharing.RecipientTokenInfo{{
			Id:             nextUUID(),
			ActivationUrl:  recipient.ActivationUrl,
			ExpirationTime: request.ExpirationTime,
			CreatedAt:      now,
			CreatedBy:      user,
			UpdatedAt:      now,
			UpdatedBy:      user,
		}}
		s.RecipientActivationTokens[activationToken] = request.Name
	}
	s.Recipients[request.Name] = recipient
	return Response{Body: recipient}
}

// activationTokenNotFound is the backend's answer to an activation token that names no
// unused activation link, as dogfood gives it for a made-up token.
func activationTokenNotFound() Response {
	return Response{
		StatusCode: http.StatusNotFound,
		Body: map[string]string{
			"error_code": "RECIPIENT_DOES_NOT_EXIST",
			"message":    "Activation nonce not found. The activation link you used is invalid or has expired. Regenerate the activation link and try again.",
		},
	}
}

// activationWorkspace returns the workspace whose recipient has the unused activation
// link with the given token, or nil. The activation API is public: a caller with any
// credentials, or none, reaches the provider's recipient.
func (s *Server) activationWorkspace(token string) *FakeWorkspace {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, workspace := range s.fakeWorkspaces {
		workspace.mu.Lock()
		_, ok := workspace.RecipientActivationTokens[token]
		workspace.mu.Unlock()
		if ok {
			return workspace
		}
	}
	return nil
}

// activationToken returns the activation token that a request's path names. The
// backend's route takes one path segment, so a request that names more, such as a whole
// activation link, matches no API: dogfood answers a link so on both Go SDKs, and words
// the path without its /api/2.1 prefix.
func activationToken(req Request) (string, *Response) {
	token := req.Vars["activation_url"]
	if !strings.Contains(token, "/") {
		return token, nil
	}
	return "", &Response{
		StatusCode: http.StatusNotFound,
		Body: map[string]string{
			"error_code": "ENDPOINT_NOT_FOUND",
			"message":    fmt.Sprintf("No API found for '%s %s'", req.Method, strings.TrimPrefix(req.URL.Path, "/api/2.1")),
		},
	}
}

func (s *Server) RecipientActivationUrlInfo(req Request) Response {
	token, errResponse := activationToken(req)
	if errResponse != nil {
		return *errResponse
	}
	if s.activationWorkspace(token) == nil {
		return activationTokenNotFound()
	}
	return Response{Body: map[string]any{}}
}

func (s *Server) RecipientRetrieveToken(req Request) Response {
	token, errResponse := activationToken(req)
	if errResponse != nil {
		return *errResponse
	}
	workspace := s.activationWorkspace(token)
	if workspace == nil {
		return activationTokenNotFound()
	}
	return workspace.retrieveRecipientToken(token)
}

// retrieveRecipientToken hands out the recipient's credential. The link works once: the
// recipient is then activated and the link is gone.
func (s *FakeWorkspace) retrieveRecipientToken(token string) Response {
	defer s.LockUnlock()()

	name, ok := s.RecipientActivationTokens[token]
	if !ok {
		return activationTokenNotFound()
	}
	delete(s.RecipientActivationTokens, token)

	recipient := s.Recipients[name]
	recipient.Activated = true
	recipient.ActivationUrl = ""
	for i := range recipient.Tokens {
		recipient.Tokens[i].ActivationUrl = ""
	}
	s.Recipients[name] = recipient

	response := sharing.RetrieveTokenResponse{
		BearerToken:             "bearer-" + recipient.Tokens[0].Id,
		Endpoint:                fmt.Sprintf("%s/api/2.0/delta-sharing/metastores/%s", s.url, recipient.MetastoreId),
		ShareCredentialsVersion: 1,
	}
	// A token without an expiration time never expires.
	if expiration := recipient.Tokens[0].ExpirationTime; expiration != 0 {
		response.ExpirationTime = time.UnixMilli(expiration).UTC().Format(time.RFC3339Nano)
	}
	return Response{Body: response}
}

func federationPolicyKey(recipient, name string) string {
	return recipient + "/" + name
}

func federationPolicyDoesNotExist(name string) Response {
	return Response{
		StatusCode: http.StatusNotFound,
		Body: map[string]string{
			"error_code": "RESOURCE_DOES_NOT_EXIST",
			"message":    fmt.Sprintf("Federation policy '%s' does not exist.", name),
		},
	}
}

// RecipientFederationPolicyCreate adds a federation policy to an OIDC_FEDERATION
// recipient, the only kind of recipient that authenticates with one.
func (s *FakeWorkspace) RecipientFederationPolicyCreate(req Request) Response {
	var policy sharing.FederationPolicy
	if err := json.Unmarshal(req.Body, &policy); err != nil {
		return Response{
			StatusCode: http.StatusBadRequest,
			Body:       fmt.Sprintf("request parsing error: %s", err),
		}
	}

	defer s.LockUnlock()()

	recipientName := req.Vars["recipient_name"]
	recipient, ok := s.Recipients[recipientName]
	if !ok {
		return recipientDoesNotExist(recipientName)
	}
	if recipient.AuthenticationType != sharing.AuthenticationTypeOidcFederation {
		return Response{
			StatusCode: http.StatusBadRequest,
			Body: map[string]string{
				"error_code": "INVALID_PARAMETER_VALUE",
				"message":    fmt.Sprintf("Recipient '%s' does not use OIDC_FEDERATION authentication.", recipientName),
			},
		}
	}
	policy.Id = nextUUID()
	// The name is optional. The backend's name for an unnamed policy isn't pinned, so the
	// fake names it after its ID.
	if policy.Name == "" {
		policy.Name = policy.Id
	}
	key := federationPolicyKey(recipientName, policy.Name)
	if _, ok := s.RecipientFederationPolicies[key]; ok {
		return Response{
			StatusCode: http.StatusConflict,
			Body: map[string]string{
				"error_code": "RESOURCE_ALREADY_EXISTS",
				"message":    fmt.Sprintf("Federation policy '%s' already exists.", policy.Name),
			},
		}
	}

	policy.CreateTime = nextTimestamp()
	policy.UpdateTime = policy.CreateTime
	s.RecipientFederationPolicies[key] = policy
	return Response{Body: policy}
}

func (s *FakeWorkspace) RecipientFederationPolicyGet(req Request) Response {
	defer s.LockUnlock()()

	if _, ok := s.Recipients[req.Vars["recipient_name"]]; !ok {
		return recipientDoesNotExist(req.Vars["recipient_name"])
	}
	policy, ok := s.RecipientFederationPolicies[federationPolicyKey(req.Vars["recipient_name"], req.Vars["name"])]
	if !ok {
		return federationPolicyDoesNotExist(req.Vars["name"])
	}
	return Response{Body: policy}
}

func (s *FakeWorkspace) RecipientFederationPolicyList(req Request) Response {
	defer s.LockUnlock()()

	recipientName := req.Vars["recipient_name"]
	if _, ok := s.Recipients[recipientName]; !ok {
		return recipientDoesNotExist(recipientName)
	}
	prefix := federationPolicyKey(recipientName, "")
	var policies []sharing.FederationPolicy
	for _, key := range slices.Sorted(maps.Keys(s.RecipientFederationPolicies)) {
		if strings.HasPrefix(key, prefix) {
			policies = append(policies, s.RecipientFederationPolicies[key])
		}
	}
	page, nextPageToken, errResponse := pageByOffset(req, policies, "max_results")
	if errResponse != nil {
		return *errResponse
	}
	return Response{Body: sharing.ListFederationPoliciesResponse{
		Policies:      page,
		NextPageToken: nextPageToken,
	}}
}

func (s *FakeWorkspace) RecipientFederationPolicyDelete(req Request) Response {
	defer s.LockUnlock()()

	if _, ok := s.Recipients[req.Vars["recipient_name"]]; !ok {
		return recipientDoesNotExist(req.Vars["recipient_name"])
	}
	key := federationPolicyKey(req.Vars["recipient_name"], req.Vars["name"])
	if _, ok := s.RecipientFederationPolicies[key]; !ok {
		return federationPolicyDoesNotExist(req.Vars["name"])
	}
	delete(s.RecipientFederationPolicies, key)
	return Response{Body: map[string]any{}}
}
