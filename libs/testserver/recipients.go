package testserver

import (
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/databricks/databricks-sdk-go/service/sharing"
)

func recipientDoesNotExist(name string) Response {
	return apiError(http.StatusNotFound, "RESOURCE_DOES_NOT_EXIST",
		fmt.Sprintf("Recipient '%s' does not exist.", name))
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
		return sharingConflict("Recipient", request.Name)
	}

	now := req.nowMilli()
	user := s.CurrentUser().UserName
	recipient := sharing.RecipientInfo{
		Id:                             s.nextUUID(),
		Name:                           request.Name,
		AuthenticationType:             request.AuthenticationType,
		Comment:                        request.Comment,
		DataRecipientGlobalMetastoreId: request.DataRecipientGlobalMetastoreId,
		Email:                          request.Email,
		SecureConnectEnablement:        request.SecureConnectEnablement,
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
	if request.AuthenticationType == sharing.AuthenticationTypeDatabricks {
		parts := strings.Split(request.DataRecipientGlobalMetastoreId, ":")
		if len(parts) == 3 {
			recipient.Cloud, recipient.Region = parts[0], parts[1]
		}
	}
	if request.AuthenticationType == sharing.AuthenticationTypeToken {
		s.issueRecipientToken(&recipient, now)
	}
	s.Recipients[request.Name] = recipient
	return Response{Body: recipient}
}

func (s *FakeWorkspace) issueRecipientToken(recipient *sharing.RecipientInfo, now int64) {
	token := s.nextUUID()
	s.RecipientActivationTokens[token] = recipient.Name
	recipient.ActivationUrl = s.url + "/delta_sharing/retrieve_config.html?" + token
	user := s.CurrentUser().UserName
	// Activation always redeems the newest token first.
	recipient.Tokens = append([]sharing.RecipientTokenInfo{{
		Id:             s.nextUUID(),
		ActivationUrl:  recipient.ActivationUrl,
		ExpirationTime: recipient.ExpirationTime,
		CreatedAt:      now,
		CreatedBy:      user,
		UpdatedAt:      now,
		UpdatedBy:      user,
	}}, recipient.Tokens...)
}

func (s *FakeWorkspace) recipientGet(req Request) Response {
	return MapGetUC(s, s.Recipients, req.Vars["name"],
		"Recipient", "RESOURCE_DOES_NOT_EXIST")
}

func (s *FakeWorkspace) recipientList(req Request) Response {
	defer s.LockUnlock()()

	query := req.URL.Query()
	id := query.Get("data_recipient_global_metastore_id")
	// The fake has no invitation flow to create child recipients.
	page, next, err := pageUC(req, s.Recipients, func(r sharing.RecipientInfo) bool {
		return query.Get("parent_recipient_name") == "" &&
			(id == "" || r.DataRecipientGlobalMetastoreId == id)
	})
	if err != nil {
		return *err
	}
	return Response{Body: sharing.ListRecipientsResponse{
		Recipients: page, NextPageToken: next,
	}}
}

// Activation links and federation policies follow their recipient on rename.
// An empty new name drops them with the recipient.
func (s *FakeWorkspace) moveRecipient(name, newName string) {
	delete(s.Recipients, name)
	for token, owner := range s.RecipientActivationTokens {
		if owner == name {
			delete(s.RecipientActivationTokens, token)
			if newName != "" {
				s.RecipientActivationTokens[token] = newName
			}
		}
	}
	for key, policy := range s.RecipientFederationPolicies {
		if strings.HasPrefix(key, federationPolicyKey(name, "")) {
			delete(s.RecipientFederationPolicies, key)
			if newName != "" {
				newKey := federationPolicyKey(newName, policy.Name)
				s.RecipientFederationPolicies[newKey] = policy
			}
		}
	}
}

func (s *FakeWorkspace) recipientUpdate(req Request) Response {
	var update sharing.UpdateRecipient
	if err := json.Unmarshal(req.Body, &update); err != nil {
		return apiError(400, "MALFORMED_REQUEST", err.Error())
	}
	fields, err := parseUCUpdate(req.Body, "UpdateRecipient")
	if err != nil {
		return *err
	}

	defer s.LockUnlock()()
	name := req.Vars["name"]
	r, ok := s.Recipients[name]
	if !ok {
		return recipientDoesNotExist(name)
	}
	if update.NewName != "" && update.NewName != name {
		if _, exists := s.Recipients[update.NewName]; exists {
			return sharingConflict("Recipient", update.NewName)
		}
		s.moveRecipient(name, update.NewName)
		r.Name = update.NewName
	}
	// The recipient ID is immutable and also identifies its share grants.
	delete(fields, "id")
	applyUpdatedFields(&r, update, fields)
	r.UpdatedAt = req.nowMilli()
	r.UpdatedBy = s.CurrentUser().UserName
	if _, ok := fields["expiration_time"]; ok && len(r.Tokens) > 0 {
		r.Tokens = slices.Clone(r.Tokens)
		r.Tokens[0].ExpirationTime = r.ExpirationTime
	}
	s.Recipients[r.Name] = r
	return Response{Body: r}
}

func (s *FakeWorkspace) recipientDelete(req Request) Response {
	defer s.LockUnlock()()

	name := req.Vars["name"]
	recipient, ok := s.Recipients[name]
	if !ok {
		return recipientDoesNotExist(name)
	}
	s.moveRecipient(name, "")
	for _, share := range s.shares {
		delete(share.grants, recipient.Id)
	}
	return Response{}
}

func recipientTokenActive(token sharing.RecipientTokenInfo, now int64) bool {
	return token.ActivationUrl == "" &&
		(token.ExpirationTime == 0 || token.ExpirationTime > now)
}

func (s *FakeWorkspace) recipientRotateToken(req Request) Response {
	var rotate sharing.RotateRecipientToken
	if err := json.Unmarshal(req.Body, &rotate); err != nil {
		return apiError(400, "MALFORMED_REQUEST", err.Error())
	}
	defer s.LockUnlock()()

	name := req.Vars["name"]
	r, ok := s.Recipients[name]
	if !ok {
		return recipientDoesNotExist(name)
	}
	if r.AuthenticationType != sharing.AuthenticationTypeToken {
		return apiError(400, "INVALID_PARAMETER_VALUE",
			"Only TOKEN recipients support token rotation.")
	}
	now := req.nowMilli()
	seconds := rotate.ExistingTokenExpireInSeconds
	if seconds < 0 || seconds > (math.MaxInt64-now)/1000 {
		return apiError(400, "INVALID_PARAMETER_VALUE",
			"Invalid existing_token_expire_in_seconds.")
	}
	expiry := now + seconds*1000
	var active []sharing.RecipientTokenInfo
	for _, token := range r.Tokens {
		if recipientTokenActive(token, now) {
			active = append(active, token)
		}
	}
	if len(active) > 1 {
		return apiError(400, "INVALID_PARAMETER_VALUE",
			"Recipient already has two active tokens.")
	}
	if len(active) == 1 {
		if active[0].ExpirationTime != 0 && expiry > active[0].ExpirationTime {
			return apiError(400, "INVALID_PARAMETER_VALUE",
				"Rotation cannot extend the token expiration time.")
		}
		active[0].ExpirationTime = expiry
	}
	if seconds == 0 {
		active = nil
	}
	_, pending, _ := strings.Cut(r.ActivationUrl, "?")
	delete(s.RecipientActivationTokens, pending)
	r.Tokens = active
	r.Activated = len(active) > 0
	r.UpdatedAt = now
	r.UpdatedBy = s.CurrentUser().UserName
	s.issueRecipientToken(&r, now)
	s.Recipients[name] = r
	return Response{Body: r}
}

// activationTokenNotFound is the backend's answer to an activation token that names no
// unused activation link, as dogfood gives it for a made-up token.
func activationTokenNotFound() Response {
	return apiError(http.StatusNotFound, "RECIPIENT_DOES_NOT_EXIST",
		"Activation nonce not found. The activation link you used is invalid or has expired. Regenerate the activation link and try again.")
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
	resp := apiError(http.StatusNotFound, "ENDPOINT_NOT_FOUND",
		fmt.Sprintf("No API found for '%s %s'", req.Method, strings.TrimPrefix(req.URL.Path, "/api/2.1")))
	return "", &resp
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
	recipient.Tokens = slices.Clone(recipient.Tokens)
	recipient.Tokens[0].ActivationUrl = ""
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
	return apiError(http.StatusNotFound, "RESOURCE_DOES_NOT_EXIST",
		fmt.Sprintf("Federation policy '%s' does not exist.", name))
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
		return apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE",
			fmt.Sprintf("Recipient '%s' does not use OIDC_FEDERATION authentication.", recipientName))
	}
	policy.Id = s.nextUUID()
	// The name is optional. The backend's name for an unnamed policy isn't pinned, so the
	// fake names it after its ID.
	if policy.Name == "" {
		policy.Name = policy.Id
	}
	key := federationPolicyKey(recipientName, policy.Name)
	if _, ok := s.RecipientFederationPolicies[key]; ok {
		return apiError(http.StatusConflict, "RESOURCE_ALREADY_EXISTS",
			fmt.Sprintf("Federation policy '%s' already exists.", policy.Name))
	}

	policy.CreateTime = s.nextTimestamp()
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
