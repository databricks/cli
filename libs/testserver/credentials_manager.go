package testserver

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/databricks/databricks-sdk-go/service/settings"
)

// CredentialsManagerExchangeToken exchanges the caller's token for one token of each
// requested type, owned by the caller and valid for an hour.
func (s *FakeWorkspace) CredentialsManagerExchangeToken(req Request) Response {
	var request settings.ExchangeTokenRequest
	if err := json.Unmarshal(req.Body, &request); err != nil {
		return Response{
			StatusCode: http.StatusBadRequest,
			Body:       fmt.Sprintf("request parsing error: %s", err),
		}
	}
	// UserID is a decimal constant, so it parses.
	ownerID, _ := strconv.ParseInt(UserID, 10, 64)
	expires := req.nowMilli() + time.Hour.Milliseconds()
	response := settings.ExchangeTokenResponse{Values: []settings.ExchangeToken{}}
	for _, tokenType := range request.TokenType {
		response.Values = append(response.Values, settings.ExchangeToken{
			Credential:        "exchanged-" + string(tokenType),
			CredentialEolTime: expires,
			OwnerId:           ownerID,
			Scopes:            request.Scopes,
			TokenType:         tokenType,
		})
	}
	return Response{Body: response}
}
