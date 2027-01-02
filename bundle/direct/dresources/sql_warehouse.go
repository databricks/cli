package dresources

import (
	"context"
	"time"

	"github.com/databricks/cli/libs/retry"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/utils"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/marshal"
	"github.com/databricks/databricks-sdk-go/service/sql"
)

const sqlWarehouseWaitTimeout = 20 * time.Minute

// SqlWarehouseState is the state type for SqlWarehouse resources. It extends sql.CreateWarehouseRequest
// with lifecycle settings.
type SqlWarehouseState struct {
	sql.CreateWarehouseRequest

	Lifecycle *StateLifecycle `json:"lifecycle,omitempty"`
}

// Custom marshalers needed because embedded sql.CreateWarehouseRequest has its own MarshalJSON
// which would otherwise take over and ignore the additional fields.
func (s *SqlWarehouseState) UnmarshalJSON(b []byte) error {
	return marshal.Unmarshal(b, s)
}

func (s SqlWarehouseState) MarshalJSON() ([]byte, error) {
	return marshal.Marshal(s)
}

// SqlWarehouseRemote extends sql.GetWarehouseResponse with a synthetic Lifecycle field so that
// RemoteType satisfies TestRemoteSuperset (every field in SqlWarehouseState exists in SqlWarehouseRemote).
// Lifecycle.Started is populated by DoRead from the warehouse's running state.
type SqlWarehouseRemote struct {
	sql.GetWarehouseResponse

	Lifecycle *StateLifecycle `json:"lifecycle,omitempty"`
}

func (r *SqlWarehouseRemote) UnmarshalJSON(b []byte) error {
	return marshal.Unmarshal(b, r)
}

func (r SqlWarehouseRemote) MarshalJSON() ([]byte, error) {
	return marshal.Marshal(r)
}

type ResourceSqlWarehouse struct {
	client *databricks.WorkspaceClient
}

// New initializes a ResourceSqlWarehouse with the given client.
func (*ResourceSqlWarehouse) New(client *databricks.WorkspaceClient) *ResourceSqlWarehouse {
	return &ResourceSqlWarehouse{client: client}
}

// PrepareState converts bundle config to the SDK type.
func (*ResourceSqlWarehouse) PrepareState(input *resources.SqlWarehouse) *SqlWarehouseState {
	s := &SqlWarehouseState{
		CreateWarehouseRequest: input.CreateWarehouseRequest,
		Lifecycle:              nil,
	}
	if input.Lifecycle != nil && input.Lifecycle.Started != nil {
		s.Lifecycle = &StateLifecycle{Started: input.Lifecycle.Started}
	}
	return s
}

// RemapState maps the remote SqlWarehouseRemote to SqlWarehouseState for diff comparison.
// Started is derived from warehouse state so the planner can detect start/stop changes.
func (*ResourceSqlWarehouse) RemapState(warehouse *SqlWarehouseRemote) *SqlWarehouseState {
	return &SqlWarehouseState{
		AutoStopMins:                warehouse.AutoStopMins,
		Channel:                     warehouse.Channel,
		ClusterSize:                 warehouse.ClusterSize,
		CreatorName:                 warehouse.CreatorName,
		CustomerVersionLabel:        warehouse.CustomerVersionLabel,
		EnablePhoton:                warehouse.EnablePhoton,
		EnableServerlessCompute:     warehouse.EnableServerlessCompute,
		InstanceProfileArn:          warehouse.InstanceProfileArn,
		MaxDbu:                      warehouse.MaxDbu,
		MaxNumClusters:              warehouse.MaxNumClusters,
		MinNumClusters:              warehouse.MinNumClusters,
		Name:                        warehouse.Name,
		ReydenClusterSizeMultiplier: warehouse.ReydenClusterSizeMultiplier,
		SpotInstancePolicy:          warehouse.SpotInstancePolicy,
		StatementTimeout:            warehouse.StatementTimeout,
		Tags:                        warehouse.Tags,
		WarehouseType:               sql.CreateWarehouseRequestWarehouseType(warehouse.WarehouseType),
		ForceSendFields:             utils.FilterFields[sql.CreateWarehouseRequest](warehouse.ForceSendFields),
		Lifecycle:                   warehouse.Lifecycle,
	}
}

// DoRead reads the warehouse by id.
func (r *ResourceSqlWarehouse) DoRead(ctx context.Context, id string) (*SqlWarehouseRemote, error) {
	warehouse, err := r.client.Warehouses.GetById(ctx, id)
	if err != nil {
		return nil, err
	}
	remote := &SqlWarehouseRemote{
		GetWarehouseResponse: *warehouse,
		Lifecycle:            nil,
	}

	switch warehouse.State {
	case sql.StateRunning:
		started := true
		remote.Lifecycle = &StateLifecycle{Started: &started}
	case sql.StateStopped:
		started := false
		remote.Lifecycle = &StateLifecycle{Started: &started}
	default:
		remote.Lifecycle = nil
	}
	return remote, nil
}

// DoCreate creates the warehouse. With lifecycle.started set, it waits for the warehouse to start,
// as warehouses start on creation, and stops it if lifecycle.started=false.
func (r *ResourceSqlWarehouse) DoCreate(ctx context.Context, config *SqlWarehouseState) (string, *SqlWarehouseRemote, error) {
	waiter, err := r.client.Warehouses.Create(ctx, config.CreateWarehouseRequest)
	if err != nil {
		return "", nil, err
	}
	if config.Lifecycle == nil || config.Lifecycle.Started == nil {
		return waiter.Id, nil, nil
	}

	Progress(ctx, waiter.Id, config, "waiting for it to start")
	// Each phase is safe to repeat, so a transient error repeats it, as it did when they ran after
	// the create. The stop has its own: repeating the wait for RUNNING after it would fail.
	_, _, err = WaitCapped(ctx, "its creation", func(ctx context.Context) (struct{}, error) {
		_, err := retry.With(ctx, retry.IsTransientRead, func(ctx context.Context) (*sql.GetWarehouseResponse, error) {
			return waitWarehouseRunning(ctx, r.client.Warehouses, waiter.Id, sqlWarehouseWaitTimeout)
		})
		if err != nil || *config.Lifecycle.Started {
			return struct{}{}, err
		}
		Progress(ctx, waiter.Id, config, "stopping it")
		return retry.With(ctx, retry.IsTransientRead, func(ctx context.Context) (struct{}, error) {
			_, err := r.client.Warehouses.Stop(ctx, sql.StopRequest{Id: waiter.Id})
			if err != nil {
				return struct{}{}, err
			}
			_, err = waitWarehouseStopped(ctx, r.client.Warehouses, waiter.Id, sqlWarehouseWaitTimeout)
			return struct{}{}, err
		})
	})
	return waiter.Id, nil, err
}

// hasWarehouseChanges reports whether the plan entry contains any Update changes
// to fields that belong to the Warehouse Edit API (i.e., not lifecycle-only fields).
func hasWarehouseChanges(entry *PlanEntry) bool {
	return entry.Changes.HasChangeExcept("lifecycle", "lifecycle.started")
}

// DoUpdate updates the warehouse in place.
func (r *ResourceSqlWarehouse) DoUpdate(ctx context.Context, id string, config *SqlWarehouseState, entry *PlanEntry) (*SqlWarehouseRemote, error) {
	edited := hasWarehouseChanges(entry)
	if edited {
		request := sql.EditWarehouseRequest{
			AutoStopMins:                config.AutoStopMins,
			Channel:                     config.Channel,
			ClusterSize:                 config.ClusterSize,
			CreatorName:                 config.CreatorName,
			CustomerVersionLabel:        config.CustomerVersionLabel,
			EnablePhoton:                config.EnablePhoton,
			EnableServerlessCompute:     config.EnableServerlessCompute,
			Id:                          id,
			InstanceProfileArn:          config.InstanceProfileArn,
			MaxDbu:                      config.MaxDbu,
			MaxNumClusters:              config.MaxNumClusters,
			MinNumClusters:              config.MinNumClusters,
			Name:                        config.Name,
			ReydenClusterSizeMultiplier: config.ReydenClusterSizeMultiplier,
			SpotInstancePolicy:          config.SpotInstancePolicy,
			StatementTimeout:            config.StatementTimeout,
			Tags:                        config.Tags,
			WarehouseType:               sql.EditWarehouseRequestWarehouseType(config.WarehouseType),
			ForceSendFields:             utils.FilterFields[sql.EditWarehouseRequest](config.ForceSendFields),
		}

		waiter, err := r.client.Warehouses.Edit(ctx, request)
		if err != nil {
			return nil, err
		}

		if waiter.Id != id {
			log.Warnf(ctx, "sql_warehouses: response contains unexpected id=%#v (expected %#v)", waiter.Id, id)
		}
	}

	if config.Lifecycle == nil || config.Lifecycle.Started == nil {
		return nil, nil
	}

	desiredStarted := *config.Lifecycle.Started
	alreadyRunning := remoteWarehouseIsRunning(entry)
	if edited {
		// Edit restarts the warehouse: its long-running op waits for RUNNING
		// (SDK WaitGetWarehouseRunning), so reconcile from RUNNING, not the
		// stale pre-plan state.
		alreadyRunning = true
	}
	var err error
	if desiredStarted && !alreadyRunning {
		_, err = r.client.Warehouses.Start(ctx, sql.StartRequest{Id: id})
	} else if !desiredStarted && alreadyRunning {
		_, err = r.client.Warehouses.Stop(ctx, sql.StopRequest{Id: id})
	}
	if err != nil {
		return nil, err
	}

	// Waits even when no Start or Stop was sent: the warehouse may still be starting or stopping.
	// The update is applied: a failed wait must not send it again.
	Progress(ctx, id, config, "waiting for it to reach its lifecycle state")
	_, _, err = WaitCapped(ctx, "its update", func(ctx context.Context) (struct{}, error) {
		_, err := retry.With(ctx, retry.IsTransientRead, func(ctx context.Context) (*sql.GetWarehouseResponse, error) {
			if desiredStarted {
				return waitWarehouseRunning(ctx, r.client.Warehouses, id, sqlWarehouseWaitTimeout)
			}
			return waitWarehouseStopped(ctx, r.client.Warehouses, id, sqlWarehouseWaitTimeout)
		})
		return struct{}{}, err
	})
	return nil, err
}

func (r *ResourceSqlWarehouse) DoDelete(ctx context.Context, oldID string, _ *SqlWarehouseState) error {
	return r.client.Warehouses.DeleteById(ctx, oldID)
}

// remoteWarehouseIsRunning reads the warehouse running state from the plan entry's remote state.
func remoteWarehouseIsRunning(entry *PlanEntry) bool {
	if entry.RemoteState == nil {
		return false
	}
	remote, ok := entry.RemoteState.(*SqlWarehouseRemote)
	if !ok {
		return false
	}
	return remote.State == sql.StateRunning
}
