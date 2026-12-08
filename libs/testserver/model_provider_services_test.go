package testserver

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func modelProviderServicesTestRequest(test *testing.T, server *Server, method, path string, body []byte) (int, []byte) {
	test.Helper()
	request, err := http.NewRequest(method, server.URL+path, bytes.NewReader(body))
	require.NoError(test, err)
	request.Header.Set("Authorization", "Bearer dbapi-model-provider-services")
	response, err := server.Client().Do(request)
	require.NoError(test, err)
	defer response.Body.Close()
	encoded, err := io.ReadAll(response.Body)
	require.NoError(test, err)
	return response.StatusCode, encoded
}

func testModelProviderServicesResponses(test *testing.T, config, expectedConfig string) {
	test.Helper()
	server := New(test)
	AddDefaultHandlers(server)
	workspace := server.getWorkspaceForToken("dbapi-model-provider-services")

	var service catalog.ModelProviderService
	require.NoError(test, json.Unmarshal([]byte(`{"comment":"created","config":`+config+`}`), &service))
	var expected catalog.ModelProviderServiceConfig
	require.NoError(test, json.Unmarshal([]byte(expectedConfig), &expected))
	service.Config.RateLimits = []catalog.RateLimit{
		{
			Key:           "RATE_LIMIT_KEY_SERVICE",
			RenewalPeriod: "RATE_LIMIT_RENEWAL_PERIOD_MINUTE",
			Requests:      9_007_199_254_740_993,
			Tokens:        9_223_372_036_854_775_807,
		},
		{
			Key:             "RATE_LIMIT_KEY_USER",
			Principal:       "user@example.test",
			RenewalPeriod:   "RATE_LIMIT_RENEWAL_PERIOD_MINUTE",
			ForceSendFields: []string{"Requests", "Tokens"},
		},
	}
	service.Config.Pricing = &catalog.ModelProviderServiceConfigProviderPricingConfig{}
	service.Config.ForceSendFields = []string{"AllowAllTargets", "ForwardHeaders"}
	expected.RateLimits = service.Config.RateLimits
	expected.Pricing = service.Config.Pricing
	expected.ForceSendFields = service.Config.ForceSendFields
	inputJSON, err := json.Marshal(service)
	require.NoError(test, err)
	var expectedState catalog.ModelProviderService
	require.NoError(test, json.Unmarshal(inputJSON, &expectedState))

	const path = "/api/2.1/unity-catalog/model-provider-services"
	const name = "main.default.provider"
	for _, operation := range []struct {
		name   string
		method string
	}{
		{
			name:   "create",
			method: http.MethodPost,
		},
		{
			name:   "get after create",
			method: http.MethodGet,
		},
		{
			name:   "update",
			method: http.MethodPatch,
		},
		{
			name:   "get after update",
			method: http.MethodGet,
		},
	} {
		test.Run(operation.name, func(test *testing.T) {
			target := path + "/" + name
			var body []byte
			if operation.method == http.MethodPost {
				target = path + "?parent=schemas/main.default&model_provider_service_id=provider"
			}
			if operation.method == http.MethodPatch {
				service.Comment = "updated"
				expectedState.Comment = "updated"
			}
			if operation.method != http.MethodGet {
				var err error
				body, err = json.Marshal(service)
				require.NoError(test, err)
			}

			status, encoded := modelProviderServicesTestRequest(test, server, operation.method, target, body)
			require.Equal(test, http.StatusOK, status, string(encoded))
			assert.NotContains(test, string(encoded), `"plaintext"`)
			assert.NotContains(test, string(encoded), "test-provider-secret")

			stored := workspace.ModelProviderServices[name]
			assert.Equal(test, expectedState.Comment, stored.Comment)
			assert.Equal(test, expectedState.Config, stored.Config)
			assert.Equal(test, "model-provider-services/"+name, stored.Name)
			require.NotNil(test, stored.CreateTime)
			assert.NotEmpty(test, stored.CreatedBy)
			assert.NotEmpty(test, stored.MetastoreId)

			expectedService := stored
			expectedService.Config = &expected
			expectedJSON, err := json.Marshal(expectedService)
			require.NoError(test, err)
			var expectedBody, actualBody any
			expectedDecoder := json.NewDecoder(bytes.NewReader(expectedJSON))
			expectedDecoder.UseNumber()
			require.NoError(test, expectedDecoder.Decode(&expectedBody))
			actualDecoder := json.NewDecoder(bytes.NewReader(encoded))
			actualDecoder.UseNumber()
			require.NoError(test, actualDecoder.Decode(&actualBody))
			assert.Equal(test, expectedBody, actualBody)
		})
	}
}

func TestModelProviderServicesSecretResponses(test *testing.T) {
	for _, provider := range []struct {
		name   string
		config string
	}{
		{
			name:   "openai api key",
			config: `{"provider_type":"EXTERNAL_MODEL_PROVIDER_TYPE_OPENAI","openai":{"direct":{"api_key":SECRET,"base_url":"https://openai.test/v1","organization":"organization"}}}`,
		},
		{
			name:   "anthropic api key",
			config: `{"provider_type":"EXTERNAL_MODEL_PROVIDER_TYPE_ANTHROPIC","anthropic":{"direct":{"api_key":SECRET}}}`,
		},
		{
			name:   "amazon bedrock secret access key",
			config: `{"provider_type":"EXTERNAL_MODEL_PROVIDER_TYPE_AMAZON_BEDROCK","amazon_bedrock":{"direct":{"aws_access_key":{"access_key_id":"access-key-id","secret_access_key":SECRET},"region":"us-east-1"}}}`,
		},
		{
			name:   "bedrock mantle secret access key",
			config: `{"provider_type":"EXTERNAL_MODEL_PROVIDER_TYPE_BEDROCK_MANTLE","bedrock_mantle":{"direct":{"aws_access_key":{"access_key_id":"access-key-id","secret_access_key":SECRET},"region":"us-east-1"}}}`,
		},
		{
			name:   "azure openai api key",
			config: `{"provider_type":"EXTERNAL_MODEL_PROVIDER_TYPE_AZURE_OPENAI","azure_openai":{"direct":{"api_key":SECRET,"base_url":"https://azure-openai.test"}}}`,
		},
		{
			name:   "azure openai client secret",
			config: `{"provider_type":"EXTERNAL_MODEL_PROVIDER_TYPE_AZURE_OPENAI","azure_openai":{"direct":{"entra_service_principal":{"client_id":"client-id","tenant_id":"tenant-id","client_secret":SECRET},"base_url":"https://azure-openai.test"}}}`,
		},
		{
			name:   "custom api key",
			config: `{"provider_type":"EXTERNAL_MODEL_PROVIDER_TYPE_CUSTOM","custom":{"direct":{"api_key":SECRET,"base_url":"https://custom.test/v1"}}}`,
		},
		{
			name:   "custom header api key",
			config: `{"provider_type":"EXTERNAL_MODEL_PROVIDER_TYPE_CUSTOM","custom":{"direct":{"header_auth":{"api_key_name":"X-Api-Key","api_key_value":SECRET},"base_url":"https://custom.test/v1"}}}`,
		},
		{
			name:   "gemini enterprise api key",
			config: `{"provider_type":"EXTERNAL_MODEL_PROVIDER_TYPE_GEMINI_ENTERPRISE","gemini_enterprise":{"direct":{"api_key":SECRET,"project_id":"project-id","region":"us-central1"}}}`,
		},
		{
			name:   "microsoft foundry api key",
			config: `{"provider_type":"EXTERNAL_MODEL_PROVIDER_TYPE_MICROSOFT_FOUNDRY","microsoft_foundry":{"direct":{"api_key":SECRET,"base_url":"https://foundry.test"}}}`,
		},
		{
			name:   "microsoft foundry client secret",
			config: `{"provider_type":"EXTERNAL_MODEL_PROVIDER_TYPE_MICROSOFT_FOUNDRY","microsoft_foundry":{"direct":{"entra_service_principal":{"client_id":"client-id","tenant_id":"tenant-id","client_secret":SECRET},"base_url":"https://foundry.test"}}}`,
		},
	} {
		test.Run(provider.name, func(test *testing.T) {
			for _, credential := range []struct {
				name     string
				input    string
				expected string
			}{
				{
					name:     "plaintext",
					input:    `{"plaintext":"test-provider-secret"}`,
					expected: `{}`,
				},
				{
					name:     "empty plaintext",
					input:    `{"plaintext":""}`,
					expected: `{}`,
				},
				{
					name:     "configured secret",
					input:    `{}`,
					expected: `{}`,
				},
				{
					name:     "secret reference",
					input:    `{"secret_reference":{"name":"secrets/main.default.provider_secret"}}`,
					expected: `{"secret_reference":{"name":"secrets/main.default.provider_secret"}}`,
				},
			} {
				test.Run(credential.name, func(test *testing.T) {
					testModelProviderServicesResponses(test,
						strings.ReplaceAll(provider.config, "SECRET", credential.input),
						strings.ReplaceAll(provider.config, "SECRET", credential.expected))
				})
			}
		})
	}
}

func TestModelProviderServicesNonSecretResponses(test *testing.T) {
	for _, provider := range []struct {
		name   string
		config string
	}{
		{
			name:   "anthropic relayed",
			config: `{"provider_type":"EXTERNAL_MODEL_PROVIDER_TYPE_ANTHROPIC","anthropic":{"relayed":{}}}`,
		},
		{
			name:   "amazon bedrock service credential",
			config: `{"provider_type":"EXTERNAL_MODEL_PROVIDER_TYPE_AMAZON_BEDROCK","amazon_bedrock":{"direct":{"service_credential":{"name":"credentials/provider"},"region":"us-east-1"}}}`,
		},
		{
			name:   "bedrock mantle service credential",
			config: `{"provider_type":"EXTERNAL_MODEL_PROVIDER_TYPE_BEDROCK_MANTLE","bedrock_mantle":{"direct":{"service_credential":{"name":"credentials/provider"},"region":"us-east-1"}}}`,
		},
		{
			name:   "azure openai service credential",
			config: `{"provider_type":"EXTERNAL_MODEL_PROVIDER_TYPE_AZURE_OPENAI","azure_openai":{"direct":{"service_credential":{"name":"credentials/provider"},"base_url":"https://azure-openai.test"}}}`,
		},
		{
			name:   "gemini enterprise service credential",
			config: `{"provider_type":"EXTERNAL_MODEL_PROVIDER_TYPE_GEMINI_ENTERPRISE","gemini_enterprise":{"direct":{"service_credential":{"name":"credentials/provider"},"project_id":"project-id","region":"us-central1"}}}`,
		},
		{
			name:   "microsoft foundry service credential",
			config: `{"provider_type":"EXTERNAL_MODEL_PROVIDER_TYPE_MICROSOFT_FOUNDRY","microsoft_foundry":{"direct":{"service_credential":{"name":"credentials/provider"},"base_url":"https://foundry.test"}}}`,
		},
	} {
		test.Run(provider.name, func(test *testing.T) {
			testModelProviderServicesResponses(test, provider.config, provider.config)
		})
	}
}

func TestModelProviderServicesMissingResponses(test *testing.T) {
	server := New(test)
	AddDefaultHandlers(server)
	for _, method := range []string{http.MethodGet, http.MethodPatch} {
		test.Run(method, func(test *testing.T) {
			status, encoded := modelProviderServicesTestRequest(test, server, method,
				"/api/2.1/unity-catalog/model-provider-services/main.default.missing",
				[]byte(`{"config":{"openai":{"direct":{"api_key":{"plaintext":"test-provider-secret"}}}}}`))
			assert.Equal(test, http.StatusNotFound, status)
			assert.NotContains(test, string(encoded), "test-provider-secret")
			assert.Empty(test, server.getWorkspaceForToken("dbapi-model-provider-services").ModelProviderServices)
		})
	}
}
