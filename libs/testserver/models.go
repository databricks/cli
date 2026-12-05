package testserver

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"

	"github.com/databricks/databricks-sdk-go/service/ml"
)

func (s *FakeWorkspace) ModelRegistryCreateModel(req Request) any {
	defer s.LockUnlock()()

	var request ml.CreateModelRequest
	if err := json.Unmarshal(req.Body, &request); err != nil {
		return Response{
			StatusCode: 400,
			Body:       map[string]string{"message": fmt.Sprintf("Failed to parse request: %s", err)},
		}
	}

	// MLflow rejects an empty name; the fake would otherwise store a model under a key
	// nothing can look up.
	if request.Name == "" {
		return Response{
			StatusCode: 400,
			Body: map[string]string{
				"error_code": "INVALID_PARAMETER_VALUE",
				"message":    "Got an invalid name ''. Registered Model names cannot be empty strings.",
			},
		}
	}

	// Create the model with a numeric ID (matching real API behavior)
	modelId := strconv.FormatInt(nextID(), 10)
	model := ml.Model{
		Name:        request.Name,
		Description: request.Description,
		Tags:        request.Tags,
	}

	s.ModelRegistryModels[request.Name] = model
	s.ModelRegistryModelIDs[request.Name] = modelId

	return Response{
		Body: ml.CreateModelResponse{
			RegisteredModel: &model,
		},
	}
}

func (s *FakeWorkspace) ModelRegistryUpdateModel(req Request) any {
	defer s.LockUnlock()()

	var request ml.UpdateModelRequest
	if err := json.Unmarshal(req.Body, &request); err != nil {
		return Response{
			StatusCode: 400,
			Body:       map[string]string{"message": fmt.Sprintf("Failed to parse request: %s", err)},
		}
	}

	existingModel, ok := s.ModelRegistryModels[request.Name]
	if !ok {
		return Response{
			StatusCode: 404,
			Body:       map[string]string{"message": fmt.Sprintf("Model not found: %v", request.Name)},
		}
	}

	// Update the model
	existingModel.Description = request.Description
	s.ModelRegistryModels[request.Name] = existingModel

	return Response{
		Body: ml.UpdateModelResponse{
			RegisteredModel: &existingModel,
		},
	}
}

func (s *FakeWorkspace) ModelRegistryGetModel(req Request) any {
	defer s.LockUnlock()()

	name := req.URL.Query().Get("name")

	model, ok := s.ModelRegistryModels[name]
	if !ok {
		return Response{
			StatusCode: 404,
			Body:       map[string]string{"message": fmt.Sprintf("Model not found: %v", name)},
		}
	}

	return Response{
		Body: ml.GetModelResponse{
			RegisteredModelDatabricks: &ml.ModelDatabricks{
				Id:              s.ModelRegistryModelIDs[name],
				Name:            model.Name,
				Description:     model.Description,
				Tags:            model.Tags,
				ForceSendFields: model.ForceSendFields,
			},
		},
	}
}

func (s *FakeWorkspace) ModelRegistrySetModelTag(req Request) any {
	defer s.LockUnlock()()

	var request ml.SetModelTagRequest
	if err := json.Unmarshal(req.Body, &request); err != nil {
		return Response{
			StatusCode: 400,
			Body:       map[string]string{"message": fmt.Sprintf("Failed to parse request: %s", err)},
		}
	}

	model, ok := s.ModelRegistryModels[request.Name]
	if !ok {
		return Response{
			StatusCode: 404,
			Body:       map[string]string{"message": fmt.Sprintf("Model not found: %v", request.Name)},
		}
	}

	found := false
	for i := range model.Tags {
		if model.Tags[i].Key == request.Key {
			model.Tags[i].Value = request.Value
			found = true
		}
	}
	if !found {
		model.Tags = append(model.Tags, ml.ModelTag{Key: request.Key, Value: request.Value})
	}
	s.ModelRegistryModels[request.Name] = model
	return Response{}
}

// ModelRegistryDeleteModelTag succeeds for a key the model doesn't have, as the real API does.
func (s *FakeWorkspace) ModelRegistryDeleteModelTag(req Request) any {
	defer s.LockUnlock()()

	name := req.URL.Query().Get("name")
	key := req.URL.Query().Get("key")

	model, ok := s.ModelRegistryModels[name]
	if !ok {
		return Response{
			StatusCode: 404,
			Body:       map[string]string{"message": fmt.Sprintf("Model not found: %v", name)},
		}
	}

	model.Tags = slices.DeleteFunc(model.Tags, func(tag ml.ModelTag) bool { return tag.Key == key })
	s.ModelRegistryModels[name] = model
	return Response{}
}
