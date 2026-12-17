package dresources

import (
	"context"
	"slices"
	"time"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/libs/utils"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/service/catalog"
)

type ResourceExternalLocation struct {
	client *databricks.WorkspaceClient
}

func (*ResourceExternalLocation) New(client *databricks.WorkspaceClient) *ResourceExternalLocation {
	return &ResourceExternalLocation{client: client}
}

func (*ResourceExternalLocation) PrepareState(input *resources.ExternalLocation) *catalog.CreateExternalLocation {
	return &input.CreateExternalLocation
}

func (*ResourceExternalLocation) RemapState(info *catalog.ExternalLocationInfo) *catalog.CreateExternalLocation {
	return &catalog.CreateExternalLocation{
		Comment:        info.Comment,
		CredentialName: info.CredentialName,
		// Output-only fields mirrored into state to avoid churn in remapped config.
		EffectiveEnableFileEvents: info.EffectiveEnableFileEvents,
		EffectiveFileEventQueue:   info.EffectiveFileEventQueue,
		EnableFileEvents:          info.EnableFileEvents,
		EncryptionDetails:         info.EncryptionDetails,
		Fallback:                  info.Fallback,
		FileEventQueue:            info.FileEventQueue,
		Name:                      info.Name,
		ReadOnly:                  info.ReadOnly,
		SkipValidation:            false, // This is an input-only parameter, never returned by API
		Url:                       info.Url,
		ForceSendFields:           utils.FilterFields[catalog.CreateExternalLocation](info.ForceSendFields),
	}
}

func (r *ResourceExternalLocation) DoRead(ctx context.Context, id string) (*catalog.ExternalLocationInfo, error) {
	return r.client.ExternalLocations.GetByName(ctx, id)
}

func (r *ResourceExternalLocation) DoCreate(ctx context.Context, _ *StateSaver, config *catalog.CreateExternalLocation) (string, *catalog.ExternalLocationInfo, error) {
	create := func(ctx context.Context) (*catalog.ExternalLocationInfo, error) {
		return r.client.ExternalLocations.Create(ctx, *config)
	}
	start := time.Now()
	response, err := create(ctx)
	if err != nil {
		// The name is chosen by the bundle and unique in the metastore.
		response, err = recoverCreate(ctx, createRecovery[catalog.ExternalLocationInfo, *catalog.ExternalLocationInfo]{
			name:  "external location " + config.Name,
			start: start,
			get: func(ctx context.Context) (*catalog.ExternalLocationInfo, error) {
				return r.client.ExternalLocations.GetByName(ctx, config.Name)
			},
			createTime:    func(found *catalog.ExternalLocationInfo) (time.Time, bool) { return unixMilliTime(found.CreatedAt) },
			alreadyExists: isAlreadyExists,
			createdByCaller: func(ctx context.Context, found *catalog.ExternalLocationInfo) (bool, error) {
				return createdByCurrentUser(ctx, found.CreatedBy)
			},
			use:    useFound[catalog.ExternalLocationInfo],
			create: repeatCreate(create),
		}, err)
	}
	if err != nil || response == nil {
		return "", nil, err
	}
	return response.Name, response, nil
}

// See schemaForceSend. Unlike the other four this one is not probed: an external
// location needs a storage credential with cloud IAM setup, which the test workspaces do
// not provision, so its acceptance test is local-only. Comment is carried here because it
// is the same field on the same UC PATCH family, where all four siblings clear on
// {"comment": ""}; re-probe before adding anything else.
//
// ReadOnly and Fallback are always sent, so removing read_only: true or fallback: true
// from the config sends false instead of omitting the field. The Terraform provider sends
// them when they change; a value that differs from remote is always planned as an update,
// so sending them on every update is equivalent. Not verified on a real workspace either.
// https://github.com/databricks/terraform-provider-databricks/blob/0a109f7ab7d6b057ae261a5c3bb9d186357e95b3/catalog/resource_external_location.go#L149-L153
// EnableFileEvents is not listed: UC defaults it to true, so sending false for a field the
// config does not set could turn file events off.
var externalLocationForceSend = []string{"Comment", "ReadOnly", "Fallback"}

// DoUpdate updates the external location in place and returns remote state.
func (r *ResourceExternalLocation) DoUpdate(ctx context.Context, _ *StateSaver, id string, config *catalog.CreateExternalLocation, _ *PlanEntry) (*catalog.ExternalLocationInfo, error) {
	updateRequest := catalog.UpdateExternalLocation{
		Comment:                   config.Comment,
		CredentialName:            config.CredentialName,
		EffectiveEnableFileEvents: false, // Output-only field; never sent in update payload.
		EffectiveFileEventQueue:   nil,
		EnableFileEvents:          config.EnableFileEvents,
		EncryptionDetails:         config.EncryptionDetails,
		Fallback:                  config.Fallback,
		FileEventQueue:            config.FileEventQueue,
		Force:                     false,
		IsolationMode:             "", // Not supported by DABs
		Name:                      id,
		NewName:                   "", // Only set if name actually changes (see DoUpdateWithID)
		Owner:                     "", // Not supported by DABs
		ReadOnly:                  config.ReadOnly,
		SkipValidation:            config.SkipValidation,
		Url:                       config.Url,
		ForceSendFields:           utils.FilterFields[catalog.UpdateExternalLocation](append(slices.Clone(externalLocationForceSend), config.ForceSendFields...), "IsolationMode", "Owner"),
	}

	return r.client.ExternalLocations.Update(ctx, updateRequest)
}

// DoUpdateWithID updates the external location and returns the new ID if the name changes.
func (r *ResourceExternalLocation) DoUpdateWithID(ctx context.Context, id string, config *catalog.CreateExternalLocation, _ *PlanEntry) (string, *catalog.ExternalLocationInfo, error) {
	updateRequest := catalog.UpdateExternalLocation{
		Comment:                   config.Comment,
		CredentialName:            config.CredentialName,
		EffectiveEnableFileEvents: false, // Output-only field; never sent in update payload.
		EffectiveFileEventQueue:   nil,
		EnableFileEvents:          config.EnableFileEvents,
		EncryptionDetails:         config.EncryptionDetails,
		Fallback:                  config.Fallback,
		FileEventQueue:            config.FileEventQueue,
		Force:                     false,
		IsolationMode:             "", // Not supported by DABs
		Name:                      id,
		NewName:                   "", // Initialized below if needed
		Owner:                     "", // Not supported by DABs
		ReadOnly:                  config.ReadOnly,
		SkipValidation:            config.SkipValidation,
		Url:                       config.Url,
		ForceSendFields:           utils.FilterFields[catalog.UpdateExternalLocation](append(slices.Clone(externalLocationForceSend), config.ForceSendFields...), "IsolationMode", "Owner"),
	}

	if config.Name != id {
		updateRequest.NewName = config.Name
	}

	response, err := r.client.ExternalLocations.Update(ctx, updateRequest)
	if err != nil {
		return "", nil, err
	}

	// Return the new name as the ID if it changed, otherwise return the old ID
	newID := id
	if updateRequest.NewName != "" {
		newID = updateRequest.NewName
	}

	return newID, response, nil
}

func (r *ResourceExternalLocation) DoDelete(ctx context.Context, id string, _ *catalog.CreateExternalLocation) error {
	return r.client.ExternalLocations.Delete(ctx, catalog.DeleteExternalLocationRequest{
		Name:            id,
		Force:           true,
		ForceSendFields: nil,
	})
}
