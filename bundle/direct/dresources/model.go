package dresources

import (
	"context"
	"errors"
	"slices"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/utils"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/marshal"
	"github.com/databricks/databricks-sdk-go/service/ml"
)

type ResourceMlflowModel struct {
	client *databricks.WorkspaceClient
}

// MlflowModelRemote wraps the API response with the numeric model ID.
// The state ID for models is the model name (used for CRUD operations), but
// the permissions API requires the numeric ID. This wrapper exposes the numeric
// ID as model_id, analogous to ModelServingEndpointRemote.EndpointId for serving endpoints.
type MlflowModelRemote struct {
	ml.ModelDatabricks
	ModelId string `json:"model_id"`
}

// Custom marshalers needed because embedded ml.ModelDatabricks has its own
// MarshalJSON which would otherwise take over and ignore model_id.
func (s *MlflowModelRemote) UnmarshalJSON(b []byte) error {
	return marshal.Unmarshal(b, s)
}

func (s MlflowModelRemote) MarshalJSON() ([]byte, error) {
	return marshal.Marshal(s)
}

func (*ResourceMlflowModel) New(client *databricks.WorkspaceClient) *ResourceMlflowModel {
	return &ResourceMlflowModel{client: client}
}

func (*ResourceMlflowModel) PrepareState(input *resources.MlflowModel) *ml.CreateModelRequest {
	return &input.CreateModelRequest
}

func (*ResourceMlflowModel) RemapState(output *MlflowModelRemote) *ml.CreateModelRequest {
	return &ml.CreateModelRequest{
		Name:            output.Name,
		Tags:            output.Tags,
		Description:     output.Description,
		ForceSendFields: utils.FilterFields[ml.CreateModelRequest](output.ForceSendFields),
	}
}

func (r *ResourceMlflowModel) DoRead(ctx context.Context, id string) (*MlflowModelRemote, error) {
	response, err := r.client.ModelRegistry.GetModel(ctx, ml.GetModelRequest{
		Name: id,
	})
	if err != nil {
		return nil, err
	}
	return &MlflowModelRemote{
		ModelDatabricks: *response.RegisteredModelDatabricks,
		ModelId:         response.RegisteredModelDatabricks.Id,
	}, nil
}

func (r *ResourceMlflowModel) DoCreate(ctx context.Context, config *ml.CreateModelRequest) (string, *MlflowModelRemote, error) {
	response, err := r.client.ModelRegistry.CreateModel(ctx, *config)
	if err != nil {
		return "", nil, err
	}
	if response.RegisteredModel == nil {
		return "", nil, errors.New("CreateModel returned no registered_model")
	}
	// Return nil for refresh output; the engine will call DoRead to populate the full state
	// including the numeric model ID needed for permissions.
	return response.RegisteredModel.Name, nil, nil
}

func (*ResourceMlflowModel) KeyedSlices() map[string]any {
	return map[string]any{"tags": modelTagKey}
}

func modelTagKey(tag ml.ModelTag) (string, string) {
	return "key", tag.Key
}

// OverrideChangeDesc leaves alone the tags the config doesn't declare.
func (*ResourceMlflowModel) OverrideChangeDesc(_ context.Context, path *structpath.PathNode, change *ChangeDesc, _ *MlflowModelRemote) error {
	skipUnmanagedTag(path, change)
	return nil
}

func modelTagKeyValue(tag ml.ModelTag) (string, string) {
	return tag.Key, tag.Value
}

// updateTags sets every config tag whose value differs from the remote one, and deletes the tags
// the plan removes from the config that are still on the model.
func (r *ResourceMlflowModel) updateTags(ctx context.Context, name string, desired []ml.ModelTag, entry *PlanEntry) error {
	remote := entry.RemoteState.(*MlflowModelRemote).Tags
	err := setChangedTags(desired, remote, modelTagKeyValue, func(key, value string) error {
		return r.client.ModelRegistry.SetModelTag(ctx, ml.SetModelTagRequest{Name: name, Key: key, Value: value})
	})
	if err != nil {
		return err
	}

	removed, err := removedTagKeys(entry.Changes)
	if err != nil {
		return err
	}
	for _, key := range removed {
		// A key the plan saw as removed can still be in the config once references are
		// resolved at apply time.
		inConfig := slices.ContainsFunc(desired, func(tag ml.ModelTag) bool { return tag.Key == key })
		onModel := slices.ContainsFunc(remote, func(tag ml.ModelTag) bool { return tag.Key == key })
		if inConfig || !onModel {
			continue
		}
		err := r.client.ModelRegistry.DeleteModelTag(ctx, ml.DeleteModelTagRequest{Name: name, Key: key})
		if err != nil {
			return err
		}
	}
	return nil
}

func (r *ResourceMlflowModel) DoUpdate(ctx context.Context, id string, config *ml.CreateModelRequest, entry *PlanEntry) (*MlflowModelRemote, error) {
	// Tags go first, so the UpdateModel response below already carries them.
	if hasTagChange(entry.Changes) {
		err := r.updateTags(ctx, id, config.Tags, entry)
		if err != nil {
			return nil, err
		}
	}
	if !hasNonTagChange(entry.Changes) {
		return nil, nil
	}

	updateRequest := ml.UpdateModelRequest{
		Name:            id,
		Description:     config.Description,
		ForceSendFields: utils.FilterFields[ml.UpdateModelRequest](config.ForceSendFields),
	}

	response, err := r.client.ModelRegistry.UpdateModel(ctx, updateRequest)
	if err != nil {
		return nil, err
	}
	if response.RegisteredModel == nil {
		return nil, errors.New("UpdateModel returned no registered_model")
	}

	// Carry forward model_id from existing state since UpdateModelResponse doesn't include it.
	var modelId string
	if old, ok := entry.RemoteState.(*MlflowModelRemote); ok {
		modelId = old.ModelId
	}

	// Id and PermissionLevel are left empty because ml.Model (the UpdateModel
	// response) does not carry them; every other field is taken from the
	// response so references against the post-update remote state resolve to
	// real values until the next plan's DoRead.
	return &MlflowModelRemote{
		CreationTimestamp:    response.RegisteredModel.CreationTimestamp,
		Description:          response.RegisteredModel.Description,
		Id:                   "",
		LastUpdatedTimestamp: response.RegisteredModel.LastUpdatedTimestamp,
		LatestVersions:       response.RegisteredModel.LatestVersions,
		Name:                 response.RegisteredModel.Name,
		PermissionLevel:      "",
		Tags:                 response.RegisteredModel.Tags,
		UserId:               response.RegisteredModel.UserId,
		ForceSendFields:      utils.FilterFields[ml.ModelDatabricks](response.RegisteredModel.ForceSendFields, "Id", "PermissionLevel"),
		ModelId:              modelId,
	}, nil
}

func (r *ResourceMlflowModel) DoDelete(ctx context.Context, id string, _ *ml.CreateModelRequest) error {
	return r.client.ModelRegistry.DeleteModel(ctx, ml.DeleteModelRequest{
		Name: id,
	})
}
