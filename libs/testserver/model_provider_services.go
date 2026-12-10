package testserver

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"time"

	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/convert"
	"github.com/databricks/cli/libs/structs/structaccess"
	sdktime "github.com/databricks/databricks-sdk-go/common/types/time"
	"github.com/databricks/databricks-sdk-go/service/catalog"
)

func modelProviderServiceResponse(service catalog.ModelProviderService) Response {
	value, err := convert.FromTyped(service, dyn.NilValue)
	if err != nil {
		return Response{
			Body:       fmt.Sprintf("internal error: %s", err),
			StatusCode: http.StatusInternalServerError,
		}
	}

	value, err = dyn.Walk(value, func(path dyn.Path, value dyn.Value) (dyn.Value, error) {
		if len(path) == 0 || path[len(path)-1].Key() != "plaintext" {
			return value, nil
		}
		parentType, err := structaccess.TypeAt(reflect.TypeFor[catalog.ModelProviderService](), dyn.ToStructPath(path[:len(path)-1]))
		if err != nil {
			return dyn.InvalidValue, err
		}
		if parentType == reflect.TypeFor[catalog.ModelProviderServiceConfigProviderSecret]() {
			// Plaintext is write-only; keep the enclosing object to indicate a configured secret.
			return dyn.InvalidValue, dyn.ErrDrop
		}
		return value, nil
	})
	if err != nil {
		return Response{
			Body:       fmt.Sprintf("internal error: %s", err),
			StatusCode: http.StatusInternalServerError,
		}
	}
	return Response{Body: value.AsAny()}
}

// ModelProviderServicesCreate fakes POST
// /api/2.1/unity-catalog/model-provider-services. See ModelServicesCreate for
// the shape: the ModelProviderService body is sent directly, parent and
// model_provider_service_id are query parameters, and the map is keyed by the
// {catalog}.{schema}.{model_provider_service} path segment.
func (s *FakeWorkspace) ModelProviderServicesCreate(req Request) Response {
	defer s.LockUnlock()()

	var ms catalog.ModelProviderService
	if err := json.Unmarshal(req.Body, &ms); err != nil {
		return Response{
			Body:       fmt.Sprintf("internal error: %s", err),
			StatusCode: http.StatusInternalServerError,
		}
	}

	schema := strings.TrimPrefix(req.URL.Query().Get("parent"), "schemas/")
	key := schema + "." + req.URL.Query().Get("model_provider_service_id")

	if _, exists := s.ModelProviderServices[key]; exists {
		return Response{
			StatusCode: http.StatusConflict,
			Body: map[string]string{
				"error_code": "ALREADY_EXISTS",
				"message":    fmt.Sprintf("ModelProviderService '%s' already exists", key),
			},
		}
	}

	ms.Name = "model-provider-services/" + key
	ms.CreatedBy = s.CurrentUser().UserName
	ms.UpdatedBy = s.CurrentUser().UserName
	ms.EffectiveOwner = s.CurrentUser().UserName
	ms.MetastoreId = nextUUID()
	ms.CreateTime = sdktime.New(time.Unix(0, nowNano()).UTC())

	s.ModelProviderServices[key] = ms
	return modelProviderServiceResponse(ms)
}

func (s *FakeWorkspace) ModelProviderServicesGet(name string) Response {
	response := MapGet(s, s.ModelProviderServices, name)
	if response.StatusCode != 0 {
		return response
	}
	return modelProviderServiceResponse(response.Body.(catalog.ModelProviderService))
}

func (s *FakeWorkspace) ModelProviderServicesUpdate(req Request, name string) Response {
	defer s.LockUnlock()()

	existing, ok := s.ModelProviderServices[name]
	if !ok {
		return Response{
			StatusCode: http.StatusNotFound,
			Body:       fmt.Sprintf("model provider service %s not found", name),
		}
	}

	var incoming catalog.ModelProviderService
	if err := json.Unmarshal(req.Body, &incoming); err != nil {
		return Response{
			Body:       fmt.Sprintf("internal error: %s", err),
			StatusCode: http.StatusInternalServerError,
		}
	}

	existing.Comment = incoming.Comment
	existing.Config = incoming.Config
	existing.UpdatedBy = s.CurrentUser().UserName

	s.ModelProviderServices[name] = existing
	return modelProviderServiceResponse(existing)
}
