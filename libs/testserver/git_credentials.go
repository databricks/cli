package testserver

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/databricks/databricks-sdk-go/service/workspace"
)

// Each principal has a separate default for each provider. Keep only the fields the
// API returns, so a personal access token can never appear in a read.
type gitCredentials map[int64]workspace.CredentialInfo

func (c gitCredentials) firstForProvider(provider string) int64 {
	var first int64
	for id, info := range c {
		if strings.EqualFold(info.GitProvider, provider) && (first == 0 || id < first) {
			first = id
		}
	}
	return first
}

func (c gitCredentials) setDefault(credential workspace.CredentialInfo) {
	for id, other := range c {
		if strings.EqualFold(other.GitProvider, credential.GitProvider) {
			other.IsDefaultForProvider = id == credential.CredentialId
			c[id] = other
		}
	}
}

func (c gitCredentials) lookup(value string) (workspace.CredentialInfo, *Response) {
	id, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		resp := apiError(400, "INVALID_PARAMETER_VALUE", "Invalid credential ID.")
		return workspace.CredentialInfo{}, &resp
	}
	info, ok := c[id]
	if !ok {
		resp := apiError(http.StatusNotFound, "RESOURCE_DOES_NOT_EXIST",
			fmt.Sprintf("Git credential %d does not exist.", id))
		return info, &resp
	}
	return info, nil
}

func writeGitCredential(req Request) any {
	// POST and PATCH carry the same fields. Only PATCH names an ID in the path.
	var input workspace.UpdateCredentialsRequest
	if err := json.Unmarshal(req.Body, &input); err != nil {
		return apiError(400, "INVALID_PARAMETER_VALUE", err.Error())
	}
	if input.GitProvider == "" {
		return apiError(400, "INVALID_PARAMETER_VALUE", "A Git provider is required.")
	}
	if utf8.RuneCountInString(input.Name) > 100 {
		return apiError(400, "INVALID_PARAMETER_VALUE",
			"Credential name cannot exceed 100 characters.")
	}

	s := req.Workspace
	defer s.LockUnlock()()

	principalID := cmp.Or(input.PrincipalId, s.currentUserID())
	credentials := s.gitCredentials[principalID]
	if req.Method == http.MethodPost {
		if credentials == nil {
			credentials = gitCredentials{}
			s.gitCredentials[principalID] = credentials
		}
		first := credentials.firstForProvider(input.GitProvider) == 0
		info := workspace.CredentialInfo{
			CredentialId:         req.Workspace.nextID(),
			GitEmail:             input.GitEmail,
			GitUsername:          input.GitUsername,
			GitProvider:          input.GitProvider,
			Name:                 input.Name,
			IsDefaultForProvider: first || input.IsDefaultForProvider,
			// Non-default credentials must report false despite omitempty.
			ForceSendFields: []string{"IsDefaultForProvider"},
		}
		credentials[info.CredentialId] = info
		if info.IsDefaultForProvider {
			credentials.setDefault(info)
		}
		return info
	}

	info, errResponse := credentials.lookup(req.Vars["id"])
	if errResponse != nil {
		return *errResponse
	}
	if !strings.EqualFold(info.GitProvider, input.GitProvider) {
		return apiError(400, "INVALID_PARAMETER_VALUE", "Cannot change the Git provider.")
	}
	fields, errResponse := parseUpdateFields(req.Body)
	if errResponse != nil {
		return *errResponse
	}
	if fields["is_default_for_provider"] != nil && !input.IsDefaultForProvider {
		return apiError(400, "INVALID_PARAMETER_VALUE",
			"Make another credential the default instead.")
	}
	delete(fields, "git_provider")
	applyUpdatedFields(&info, input, fields)
	credentials[info.CredentialId] = info
	if input.IsDefaultForProvider {
		credentials.setDefault(info)
	}
	return Response{}
}

func readOrDeleteGitCredential(req Request) any {
	var principalID int64
	if value := req.URL.Query().Get("principal_id"); value != "" {
		var err error
		principalID, err = strconv.ParseInt(value, 10, 64)
		if err != nil {
			return apiError(400, "INVALID_PARAMETER_VALUE", "Invalid principal ID.")
		}
	}

	s := req.Workspace
	defer s.LockUnlock()()

	credentials := s.gitCredentials[cmp.Or(principalID, s.currentUserID())]
	if req.Vars["id"] == "" {
		var response workspace.ListCredentialsResponse
		for _, id := range slices.Sorted(maps.Keys(credentials)) {
			response.Credentials = append(response.Credentials, credentials[id])
		}
		return response
	}
	info, errResponse := credentials.lookup(req.Vars["id"])
	if errResponse != nil {
		return *errResponse
	}
	if req.Method == http.MethodGet {
		return info
	}
	delete(credentials, info.CredentialId)
	if info.IsDefaultForProvider {
		// Assume the oldest remaining credential becomes the default.
		if next := credentials.firstForProvider(info.GitProvider); next != 0 {
			credentials.setDefault(credentials[next])
		}
	}
	return Response{}
}
