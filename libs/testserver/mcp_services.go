package testserver

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	sdktime "github.com/databricks/databricks-sdk-go/common/types/time"
	"github.com/databricks/databricks-sdk-go/service/catalog"
)

// mcpSchemaParentPrefix prefixes the parent query parameter of the MCP services API.
const mcpSchemaParentPrefix = "schemas/"

// McpServicesCreate fakes POST /api/2.1/unity-catalog/mcp-services. See
// ModelServicesCreate for the shape: the McpService body is sent directly,
// parent and mcp_service_id are query parameters, and the map is keyed by the
// {catalog}.{schema}.{mcp_service} path segment.
func (s *FakeWorkspace) McpServicesCreate(req Request) Response {
	defer s.LockUnlock()()

	var ms catalog.McpService
	if err := json.Unmarshal(req.Body, &ms); err != nil {
		return Response{
			Body:       fmt.Sprintf("internal error: %s", err),
			StatusCode: http.StatusInternalServerError,
		}
	}

	schema := strings.TrimPrefix(req.URL.Query().Get("parent"), mcpSchemaParentPrefix)
	key := schema + "." + req.URL.Query().Get("mcp_service_id")

	if _, exists := s.McpServices[key]; exists {
		return apiError(http.StatusConflict, "ALREADY_EXISTS",
			fmt.Sprintf("McpService '%s' already exists", key))
	}

	ms.Name = "mcp-services/" + key
	ms.CreatedBy = s.CurrentUser().UserName
	ms.UpdatedBy = s.CurrentUser().UserName
	ms.EffectiveOwner = s.CurrentUser().UserName
	ms.MetastoreId = TestMetastore.MetastoreId
	ms.CreateTime = sdktime.New(time.Unix(0, s.nowNano()).UTC())

	s.McpServices[key] = ms
	return Response{
		Body: ms,
	}
}

func (s *FakeWorkspace) McpServicesUpdate(req Request, name string) Response {
	defer s.LockUnlock()()

	existing, ok := s.McpServices[name]
	if !ok {
		return Response{
			StatusCode: http.StatusNotFound,
			Body:       fmt.Sprintf("mcp service %s not found", name),
		}
	}

	var incoming catalog.McpService
	if err := json.Unmarshal(req.Body, &incoming); err != nil {
		return Response{
			Body:       fmt.Sprintf("internal error: %s", err),
			StatusCode: http.StatusInternalServerError,
		}
	}

	existing.Comment = incoming.Comment
	existing.Config = incoming.Config
	existing.UpdatedBy = s.CurrentUser().UserName

	s.McpServices[name] = existing
	return Response{
		Body: existing,
	}
}

// The BASIC view omits the source connection but keeps rate-limit principals
// in the fake.
func (s *FakeWorkspace) McpServicesList(req Request) Response {
	defer s.LockUnlock()()

	page, token, invalid := aiGatewayPage(req, s.McpServices)
	if invalid != nil {
		return *invalid
	}
	if req.URL.Query().Get("view") != string(catalog.ListMcpServicesRequestViewFull) {
		for i, service := range page {
			if service.Config != nil {
				// A later FULL read still needs the stored connection.
				config := *service.Config
				config.SourceConnection = nil
				page[i].Config = &config
			}
		}
	}
	return Response{Body: catalog.ListMcpServicesResponse{
		McpServices:   page,
		NextPageToken: token,
	}}
}

// McpUserCredentialCreate fakes POST .../mcp-services/{name}/user-credentials, which completes a
// caller's provider sign-in. Tests use it to flip a credential from absent to ACTIVE while the CLI
// polls. The login body is not checked. A service that does not exist is NOT_FOUND, as the API answers.
func (s *FakeWorkspace) McpUserCredentialCreate(service string) Response {
	defer s.LockUnlock()()

	if _, ok := s.McpServices[service]; !ok {
		return Response{
			StatusCode: http.StatusNotFound,
			Body:       fmt.Sprintf("mcp service %s not found", service),
		}
	}
	cred := catalog.McpServiceUserMappedCredential{
		ProvisioningInfo: &catalog.ProvisioningInfo{State: catalog.ProvisioningInfoStateActive},
	}
	s.McpUserCredentials[service] = cred
	return Response{
		Body: cred,
	}
}
