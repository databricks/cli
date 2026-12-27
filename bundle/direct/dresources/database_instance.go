package dresources

import (
	"context"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/service/database"
)

type ResourceDatabaseInstance struct {
	client *databricks.WorkspaceClient
}

func (*ResourceDatabaseInstance) New(client *databricks.WorkspaceClient) *ResourceDatabaseInstance {
	return &ResourceDatabaseInstance{client: client}
}

func (*ResourceDatabaseInstance) PrepareState(input *resources.DatabaseInstance) *database.DatabaseInstance {
	return &input.DatabaseInstance
}

func (d *ResourceDatabaseInstance) DoRead(ctx context.Context, id string) (*database.DatabaseInstance, error) {
	return d.client.Database.GetDatabaseInstanceByName(ctx, id)
}

func (d *ResourceDatabaseInstance) DoCreate(ctx context.Context, config *database.DatabaseInstance) (string, *database.DatabaseInstance, error) {
	waiter, err := d.client.Database.CreateDatabaseInstance(ctx, database.CreateDatabaseInstanceRequest{
		DatabaseInstance: *config,
	})
	if err != nil {
		return "", nil, err
	}
	// The remote state is read back by the framework once Status finds the instance available.
	Pending(ctx)
	return waiter.Response.Name, nil, nil
}

// FindCreated finds the instance a create of config makes: the bundle chooses the instance name,
// and the API keeps it unique in the workspace. The read response names the creator. No remote
// state is returned, as after a create: the framework reads it once Status finds the instance available.
func (d *ResourceDatabaseInstance) FindCreated(ctx context.Context, config *database.DatabaseInstance) (string, *database.DatabaseInstance, Creation, error) {
	found, err := d.client.Database.GetDatabaseInstanceByName(ctx, config.Name)
	if err != nil {
		return "", nil, unknownCreation, err
	}
	return found.Name, nil, Creation{Time: rfc3339Time(found.CreationTime), HasCreator: true, By: found.Creator, ThisDeploy: false}, nil
}

// RecoveryName names the instance in recovery messages.
func (*ResourceDatabaseInstance) RecoveryName(config *database.DatabaseInstance) string {
	return "database instance " + config.Name
}

func (d *ResourceDatabaseInstance) DoUpdate(ctx context.Context, id string, config *database.DatabaseInstance, _ *PlanEntry) (*database.DatabaseInstance, error) {
	request := database.UpdateDatabaseInstanceRequest{
		DatabaseInstance: *config,
		Name:             config.Name,
		UpdateMask:       "*",
	}
	request.DatabaseInstance.Uid = id
	_, err := d.client.Database.UpdateDatabaseInstance(ctx, request)
	return nil, err
}

// Status reports an instance that is starting or changing as pending. A stopped instance is
// settled: the config can ask for it (stopped: true).
func (*ResourceDatabaseInstance) Status(_ context.Context, remote *database.DatabaseInstance) (ResourceStatus, error) {
	switch remote.State {
	case database.DatabaseInstanceStateStarting, database.DatabaseInstanceStateUpdating, database.DatabaseInstanceStateFailingOver:
		return StatusPending, nil
	case database.DatabaseInstanceStateDeleting:
		// It holds its name until it is gone, so the framework waits for that before a create.
		return StatusDeleting, nil
	default:
		return StatusReady, nil
	}
}

func (d *ResourceDatabaseInstance) DoDelete(ctx context.Context, name string, _ *database.DatabaseInstance) error {
	return d.client.Database.DeleteDatabaseInstance(ctx, database.DeleteDatabaseInstanceRequest{
		Name:            name,
		Purge:           true, //nolint:staticcheck // SA1019: purge is deprecated in the SDK; keep sending purge=true so the recorded delete request stays unchanged
		Force:           false,
		ForceSendFields: nil,
	})
}
