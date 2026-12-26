package dresources

import (
	"context"
	"time"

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
	// The remote state is read back by the framework once WaitAfterCreate finds the instance ready.
	return waiter.Response.Name, nil, nil
}

// FindCreated finds the instance a create of config makes: the bundle chooses the instance name,
// and the API keeps it unique in the workspace. The read response names the creator. No remote
// state is returned, as after a create: WaitAfterCreate reads it once the instance is ready.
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

func (d *ResourceDatabaseInstance) WaitAfterCreate(ctx context.Context, id string, config *database.DatabaseInstance) (*database.DatabaseInstance, error) {
	waiter := &database.WaitGetDatabaseInstanceDatabaseAvailable[database.DatabaseInstance]{
		Response: config,
		Name:     config.Name,
		Poll: func(timeout time.Duration, callback func(*database.DatabaseInstance)) (*database.DatabaseInstance, error) {
			return d.client.Database.WaitGetDatabaseInstanceDatabaseAvailable(ctx, config.Name, timeout, callback)
		},
	}

	// _ is remoteState, should we return it here?
	_, err := waiter.GetWithTimeout(20 * time.Minute)
	return nil, err
}

func (d *ResourceDatabaseInstance) DoDelete(ctx context.Context, name string, _ *database.DatabaseInstance) error {
	return d.client.Database.DeleteDatabaseInstance(ctx, database.DeleteDatabaseInstanceRequest{
		Name:            name,
		Purge:           true, //nolint:staticcheck // SA1019: purge is deprecated in the SDK; keep sending purge=true so the recorded delete request stays unchanged
		Force:           false,
		ForceSendFields: nil,
	})
}
