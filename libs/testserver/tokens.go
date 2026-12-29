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

type fakeToken struct {
	settings.TokenInfo

	// Selected scopes hide the original preference until those scopes are cleared.
	autoscopeOptIn bool
}

func (t *fakeToken) updateScopeState() {
	// The fake does not collect scopes from traffic.
	t.EffectiveScopes = t.Scopes
	switch {
	case len(t.Scopes) > 0:
		t.AutoscopeState = iam.AutoscopeStateAutoscopeStateUserSelected
	case t.autoscopeOptIn:
		t.AutoscopeState = iam.AutoscopeStateAutoscopeStateRunning
	default:
		t.AutoscopeState = iam.AutoscopeStateAutoscopeStateDisabled
	}
}

// Writes echo an explicit false despite omitempty. GET only reports the state.
func (t *fakeToken) writeResponse(disabled, supplied bool) settings.TokenInfo {
	info := t.TokenInfo
	if supplied {
		info.DisableAutoscoping = disabled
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
	token := fakeToken{
		TokenId:           req.Workspace.nextUUID(),
		CreationTime:      now,
		ExpiryTime:        now + lifetime*1000,
		CreatedById:       s.currentUserID(),
		CreatedByUsername: s.CurrentUser().UserName,
		OwnerId:           owner,
		WorkspaceId:       TestWorkspaceID,
		Comment:           input.Comment,
		Scopes:            input.Scopes,
	}
	// The fake workspace supports autoscoping but leaves it off by default.
	disableSet := slices.Contains(input.ForceSendFields, "DisableAutoscoping")
	if disableSet {
		token.autoscopeOptIn = !input.DisableAutoscoping
	} else {
		//nolint:staticcheck // SA1019: The CLI still sends autoscope_enabled.
		token.autoscopeOptIn = input.AutoscopeEnabled
	}
	token.updateScopeState()
	s.tokens[token.TokenId] = token
	info := token.writeResponse(input.DisableAutoscoping, disableSet)

	// Only create returns the synthetic value, so keep it out of the stored metadata.
	value := "test-token-" + req.Workspace.nextUUID()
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

	token, ok := s.tokens[req.Vars["id"]]
	if !ok {
		return apiError(404, "NOT_FOUND", "Token not found.")
	}
	return settings.GetTokenResponse{TokenInfo: &token.TokenInfo}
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
	token, ok := s.tokens[id]
	if !ok || (!managed && token.OwnerId != s.currentUserID()) {
		return apiError(404, "NOT_FOUND", "Token not found.")
	}
	paths := input.UpdateMask.Paths
	if slices.Equal(paths, []string{"*"}) {
		paths = []string{"comment", "scopes"}
	}
	disableSet := slices.Contains(input.ForceSendFields, "DisableAutoscoping")
	if disableSet {
		// False is allowed alongside a scope change but cannot undo an opt-out.
		if input.DisableAutoscoping {
			token.autoscopeOptIn = false
		} else if !token.autoscopeOptIn && !slices.Contains(paths, "scopes") {
			return apiError(400, "INVALID_PARAMETER_VALUE",
				"Cannot re-enable autoscoping on this token.")
		}
	} else if len(paths) == 0 {
		return apiError(400, "INVALID_PARAMETER_VALUE", "Missing update mask.")
	}
	for _, field := range paths {
		switch field {
		case "comment":
			token.Comment = input.Token.Comment
		case "scopes":
			token.Scopes = input.Token.Scopes
		default:
			return apiError(400, "INVALID_PARAMETER_VALUE",
				"Cannot update token field: "+field)
		}
	}
	token.updateScopeState()
	s.tokens[id] = token
	if managed {
		return token.writeResponse(input.DisableAutoscoping, disableSet)
	}
	return settings.UpdateTokenResponse{}
}
