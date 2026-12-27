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
	create := func(ctx context.Context) (*database.DatabaseInstance, error) {
		waiter, err := d.client.Database.CreateDatabaseInstance(ctx, database.CreateDatabaseInstanceRequest{
			DatabaseInstance: *config,
		})
		if err != nil {
			return nil, err
		}
		return waiter.Response, nil
	}
	start := time.Now()
	instance, err := create(ctx)
	if err != nil {
		// The bundle chooses the instance name, and the API keeps it unique in the workspace.
		instance, err = recoverCreate(ctx, createRecovery[database.DatabaseInstance, *database.DatabaseInstance]{
			name:  "database instance " + config.Name,
			start: start,
			get: func(ctx context.Context) (*database.DatabaseInstance, error) {
				return d.client.Database.GetDatabaseInstanceByName(ctx, config.Name)
			},
			createTime:    func(found *database.DatabaseInstance) (time.Time, bool) { return rfc3339Time(found.CreationTime) },
			alreadyExists: IsAlreadyExists,
			createdBy:     func(found *database.DatabaseInstance) string { return found.Creator },
			use:           useFound[database.DatabaseInstance],
			create:        repeatCreate(create),
		}, err)
	}
	if err != nil {
		return "", nil, err
	}
	// The remote state is read back by the framework once Status finds the instance available.
	Pending(ctx)
	return instance.Name, nil, nil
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
