package testserver

import (
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/databricks/databricks-sdk-go/service/settings"
)

// The fake does not collect scopes from traffic. Explicit scopes still take
// precedence over autoscoping, and the effective scopes match the declared ones.
func setTokenScopes(info *settings.TokenInfo, scopes []string) {
	info.Scopes = scopes
	info.EffectiveScopes = scopes
	info.AutoscopeState = iam.AutoscopeStateAutoscopeStateDisabled
	if len(scopes) > 0 {
		info.AutoscopeState = iam.AutoscopeStateAutoscopeStateUserSelected
	}
}

// Writes echo an explicit false despite omitempty. GET only reports the state.
func tokenWriteResponse(
	info settings.TokenInfo, disabled bool, fields []string,
) settings.TokenInfo {
	info.DisableAutoscoping = disabled
	if slices.Contains(fields, "DisableAutoscoping") {
		info.ForceSendFields = []string{"DisableAutoscoping"}
	}
	return info
}

func createToken(req Request, onBehalf bool) any {
	// The on-behalf request adds application_id to the personal token fields.
	var input settings.CreateOboTokenRequest
	if err := json.Unmarshal(req.Body, &input); err != nil {
		return apiError(400, "INVALID_PARAMETER_VALUE", err.Error())
	}

	s := req.Workspace
	defer s.LockUnlock()()

	owner := s.currentUserID()
	if onBehalf {
		owner = 0
		for id, sp := range s.scimResources("ServicePrincipals") {
			if sp["applicationId"] == input.ApplicationId {
				owner, _ = strconv.ParseInt(id, 10, 64)
				break
			}
		}
		if owner == 0 {
			return apiError(404, "RESOURCE_DOES_NOT_EXIST",
				"Service principal not found: "+input.ApplicationId)
		}
	}

	const defaultLifetime = 2 * 365 * 24 * time.Hour
	lifetime := input.LifetimeSeconds
	if lifetime == 0 {
		lifetime = int64(defaultLifetime / time.Second)
	}
	if lifetime < 0 {
		return apiError(400, "INVALID_PARAMETER_VALUE", "Lifetime must be positive.")
	}
	now := req.nowMilli()
	info := settings.TokenInfo{
		TokenId:           nextUUID(),
		CreationTime:      now,
		ExpiryTime:        now + lifetime*1000,
		CreatedById:       s.currentUserID(),
		CreatedByUsername: s.CurrentUser().UserName,
		OwnerId:           owner,
		WorkspaceId:       TestWorkspaceID,
		Comment:           input.Comment,
	}
	setTokenScopes(&info, input.Scopes)
	// Assume the preview is available and tokens opt in to scope collection.
	optIn := input.AutoscopeEnabled ||
		slices.Contains(input.ForceSendFields, "DisableAutoscoping")
	if optIn && !input.DisableAutoscoping && len(input.Scopes) == 0 {
		info.AutoscopeState = iam.AutoscopeStateAutoscopeStateRunning
	}
	s.tokens[info.TokenId] = info
	info = tokenWriteResponse(info, input.DisableAutoscoping, input.ForceSendFields)

	// Only create returns the synthetic value, so keep it out of the stored metadata.
	value := "test-token-" + nextUUID()
	if onBehalf {
		return settings.CreateOboTokenResponse{TokenInfo: &info, TokenValue: value}
	}
	return settings.CreateTokenResponse{
		TokenValue: value,
		TokenInfo: &settings.PublicTokenInfo{
			TokenId:            info.TokenId,
			CreationTime:       info.CreationTime,
			ExpiryTime:         info.ExpiryTime,
			Comment:            info.Comment,
			Scopes:             info.Scopes,
			EffectiveScopes:    info.EffectiveScopes,
			AutoscopeState:     info.AutoscopeState,
			DisableAutoscoping: info.DisableAutoscoping,
			ForceSendFields:    info.ForceSendFields,
		},
	}
}

func getManagedToken(req Request) any {
	s := req.Workspace
	defer s.LockUnlock()()

	info, ok := s.tokens[req.Vars["id"]]
	if !ok {
		return apiError(404, "NOT_FOUND", "Token not found.")
	}
	return settings.GetTokenResponse{TokenInfo: &info}
}

func deleteToken(req Request) any {
	s := req.Workspace
	defer s.LockUnlock()()

	// A user revokes their own token by POST. An admin can DELETE any token.
	id := req.Vars["id"]
	if req.Method == http.MethodPost {
		var input settings.RevokeTokenRequest
		if err := json.Unmarshal(req.Body, &input); err != nil {
			return apiError(400, "INVALID_PARAMETER_VALUE", err.Error())
		}
		id = input.TokenId
		if s.tokens[id].OwnerId != s.currentUserID() {
			return apiError(404, "RESOURCE_DOES_NOT_EXIST", "Token not found.")
		}
	}
	if _, ok := s.tokens[id]; !ok {
		return apiError(404, "NOT_FOUND", "Token not found.")
	}
	delete(s.tokens, id)
	return Response{}
}

func updateToken(req Request, managed bool) any {
	var input settings.UpdateTokenManagementRequest
	if err := json.Unmarshal(req.Body, &input); err != nil {
		return apiError(400, "INVALID_PARAMETER_VALUE", err.Error())
	}

	s := req.Workspace
	defer s.LockUnlock()()

	// Assume the path selects the token even if the body also names one.
	id := req.Vars["id"]
	info, ok := s.tokens[id]
	if !ok || (!managed && info.OwnerId != s.currentUserID()) {
		return apiError(404, "NOT_FOUND", "Token not found.")
	}
	paths := input.UpdateMask.Paths
	if slices.Equal(paths, []string{"*"}) {
		paths = []string{"comment", "scopes"}
	}
	if len(paths) == 0 && !input.DisableAutoscoping {
		return apiError(400, "INVALID_PARAMETER_VALUE", "Missing update mask.")
	}
	for _, field := range paths {
		switch field {
		case "comment":
			info.Comment = input.Token.Comment
		case "scopes":
			setTokenScopes(&info, input.Token.Scopes)
		default:
			return apiError(400, "INVALID_PARAMETER_VALUE",
				"Cannot update token field: "+field)
		}
	}
	if input.DisableAutoscoping && len(info.Scopes) == 0 {
		info.AutoscopeState = iam.AutoscopeStateAutoscopeStateDisabled
	}
	s.tokens[id] = info
	if managed {
		return tokenWriteResponse(info, input.DisableAutoscoping, input.ForceSendFields)
	}
	return settings.UpdateTokenResponse{}
}
