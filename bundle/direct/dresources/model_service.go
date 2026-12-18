package dresources

import (
	"context"
	"fmt"
	"strings"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/common/types/fieldmask"
	"github.com/databricks/databricks-sdk-go/service/catalog"
)

// AI Gateway model service.
// API: https://docs.databricks.com/api/workspace/aigateway
// Terraform: databricks_ai_gateway_model_service
//
// The remote type returned by DoRead is the same bundle-local
// resources.ModelServiceConfig used for state, so RemapState is not needed.
// DoRead reconstructs the create-time identity (parent + model_service_id) from
// the server-derived resource name so those fields participate in normal drift
// detection rather than being suppressed as missing-in-remote.
// modelServiceNamePrefix is the fixed prefix of the resource name
// (model-services/{catalog}.{schema}.{model_service}). The engine tracks the id
// as the bare {catalog}.{schema}.{model_service} portion and this prefix is
// re-added when addressing the resource through the SDK.
const modelServiceNamePrefix = "model-services/"

type ResourceModelService struct {
	client *databricks.WorkspaceClient
}

func (*ResourceModelService) New(client *databricks.WorkspaceClient) *ResourceModelService {
	return &ResourceModelService{client: client}
}

func (*ResourceModelService) PrepareState(input *resources.ModelService) *resources.ModelServiceConfig {
	return &input.ModelServiceConfig
}

// modelServiceIdentityFromName reconstructs the create-time parent and leaf id
// from the server-derived resource name
// `model-services/{catalog}.{schema}.{model_service}`.
func modelServiceIdentityFromName(name string) (parent, modelServiceId string, err error) {
	rest, ok := strings.CutPrefix(name, "model-services/")
	if !ok {
		return "", "", fmt.Errorf("unexpected model service name %q (want model-services/{catalog}.{schema}.{model_service})", name)
	}
	parts := strings.Split(rest, ".")
	if len(parts) != 3 {
		return "", "", fmt.Errorf("unexpected model service name %q (want three dot-separated components)", name)
	}
	return "schemas/" + parts[0] + "." + parts[1], parts[2], nil
}

func responseToModelServiceConfig(ms *catalog.ModelService) (*resources.ModelServiceConfig, error) {
	parent, id, err := modelServiceIdentityFromName(ms.Name)
	if err != nil {
		return nil, err
	}
	return &resources.ModelServiceConfig{
		Parent:          parent,
		ModelServiceId:  id,
		Comment:         ms.Comment,
		Config:          ms.Config,
		ForceSendFields: nil,
	}, nil
}

// modelServiceBody builds the ModelService write payload from the bundle config.
// Only comment and config are client-settable; every other field is OUTPUT_ONLY
// (server-derived) and sent as its zero value.
func modelServiceBody(config *resources.ModelServiceConfig) catalog.ModelService {
	return catalog.ModelService{
		Comment:           config.Comment,
		Config:            config.Config,
		CreateTime:        nil,
		CreatedBy:         "",
		EffectiveOwner:    "",
		Etag:              "",
		MetastoreId:       "",
		Name:              "",
		SupportedApiTypes: nil,
		UpdateTime:        nil,
		UpdatedBy:         "",
		ForceSendFields:   nil,
	}
}

func (r *ResourceModelService) DoRead(ctx context.Context, id string) (*resources.ModelServiceConfig, error) {
	ms, err := r.client.AiGateway.GetModelService(ctx, catalog.GetModelServiceRequest{Name: modelServiceNamePrefix + id})
	if err != nil {
		return nil, err
	}
	return responseToModelServiceConfig(ms)
}

func (r *ResourceModelService) DoCreate(ctx context.Context, config *resources.ModelServiceConfig) (string, *resources.ModelServiceConfig, error) {
	resp, err := r.client.AiGateway.CreateModelService(ctx, catalog.CreateModelServiceRequest{
		Parent:         config.Parent,
		ModelServiceId: config.ModelServiceId,
		ModelService:   modelServiceBody(config),
	})
	if err != nil {
		return "", nil, err
	}
	state, err := responseToModelServiceConfig(resp)
	if err != nil {
		return "", nil, err
	}
	return strings.TrimPrefix(resp.Name, modelServiceNamePrefix), state, nil
}

// IDFromState returns the full name, catalog.schema.id, which the bundle chooses and is unique in
// the metastore.
func (*ResourceModelService) IDFromState(config *resources.ModelServiceConfig) string {
	return strings.TrimPrefix(config.Parent, "schemas/") + "." + config.ModelServiceId
}

// FindCreated reads the model service a create of config makes. Its remote state leaves out the
// create time, so the lookup converts the read response itself and takes the create time from it.
func (r *ResourceModelService) FindCreated(ctx context.Context, config *resources.ModelServiceConfig) (string, *resources.ModelServiceConfig, Creation, error) {
	found, err := r.client.AiGateway.GetModelService(ctx, catalog.GetModelServiceRequest{Name: modelServiceNamePrefix + r.IDFromState(config)})
	if err != nil {
		return "", nil, unknownCreation, err
	}
	state, err := responseToModelServiceConfig(found)
	if err != nil {
		return "", nil, unknownCreation, err
	}
	return strings.TrimPrefix(found.Name, modelServiceNamePrefix), state, Creation{Time: sdkTime(found.CreateTime), HasCreator: false, By: "", ThisDeploy: false}, nil
}

// DoUpdate sends update_mask "*" on every update. name, parent and
// model_service_id are immutable (recreate_on_changes in model_services.yml), so the
// wildcard replaces every client-settable field (comment + a full config
// replace), matching the mask the Terraform provider generates.
//
// Etag is intentionally left empty here and in DoDelete: an empty etag means no
// If-Match precondition (last-write-wins), matching the Terraform provider,
// which also does not send etag. We deliberately do not do optimistic
// concurrency on these resources.
func (r *ResourceModelService) DoUpdate(ctx context.Context, id string, config *resources.ModelServiceConfig, _ *PlanEntry) (*resources.ModelServiceConfig, error) {
	resp, err := r.client.AiGateway.UpdateModelService(ctx, catalog.UpdateModelServiceRequest{
		Etag:            "",
		ModelService:    modelServiceBody(config),
		Name:            modelServiceNamePrefix + id,
		UpdateMask:      fieldmask.FieldMask{Paths: []string{"*"}},
		ForceSendFields: nil,
	})
	if err != nil {
		return nil, err
	}
	return responseToModelServiceConfig(resp)
}

func (r *ResourceModelService) DoDelete(ctx context.Context, id string, _ *resources.ModelServiceConfig) error {
	return r.client.AiGateway.DeleteModelService(ctx, catalog.DeleteModelServiceRequest{
		Etag:            "",
		Name:            modelServiceNamePrefix + id,
		ForceSendFields: nil,
	})
}
