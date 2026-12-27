package dresources

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/cli/libs/utils"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/marshal"
	"github.com/databricks/databricks-sdk-go/retries"
	"github.com/databricks/databricks-sdk-go/service/catalog"
)

// qualityMonitorReadyTimeout is how long a deploy waits for a monitor to leave
// MONITOR_STATUS_PENDING: the limit deploys had with the Terraform engine.
const qualityMonitorReadyTimeout = 15 * time.Minute

type QualityMonitorState struct {
	catalog.CreateMonitor

	// The table name is a required field but not included as a JSON field in [catalog.CreateMonitor].
	TableName string `json:"table_name"`
}

// We need to provide these custom marshaler from CreateMonitor takes over and ignores TableName field
func (s *QualityMonitorState) UnmarshalJSON(b []byte) error {
	return marshal.Unmarshal(b, s)
}

func (s QualityMonitorState) MarshalJSON() ([]byte, error) {
	return marshal.Marshal(s)
}

type ResourceQualityMonitor struct {
	client *databricks.WorkspaceClient
}

func (*ResourceQualityMonitor) New(client *databricks.WorkspaceClient) *ResourceQualityMonitor {
	return &ResourceQualityMonitor{client: client}
}

func (*ResourceQualityMonitor) PrepareState(input *resources.QualityMonitor) *QualityMonitorState {
	return &QualityMonitorState{
		CreateMonitor: input.CreateMonitor,
		TableName:     input.TableName,
	}
}

func (*ResourceQualityMonitor) RemapState(info *catalog.MonitorInfo) *QualityMonitorState {
	return &QualityMonitorState{
		CreateMonitor: catalog.CreateMonitor{
			AssetsDir:                info.AssetsDir,
			BaselineTableName:        info.BaselineTableName,
			CustomMetrics:            info.CustomMetrics,
			DataClassificationConfig: info.DataClassificationConfig,
			InferenceLog:             info.InferenceLog,
			LatestMonitorFailureMsg:  info.LatestMonitorFailureMsg,
			Notifications:            info.Notifications,
			OutputSchemaName:         info.OutputSchemaName,
			Schedule:                 info.Schedule,
			SkipBuiltinDashboard:     false,
			SlicingExprs:             info.SlicingExprs,
			Snapshot:                 info.Snapshot,
			TableName:                info.TableName,
			TimeSeries:               info.TimeSeries,
			WarehouseId:              "",
			ForceSendFields:          utils.FilterFields[catalog.CreateMonitor](info.ForceSendFields),
		},
		TableName: info.TableName,
	}
}

func (r *ResourceQualityMonitor) DoRead(ctx context.Context, id string) (*catalog.MonitorInfo, error) {
	//nolint:staticcheck // Direct quality_monitor resource still uses legacy monitor endpoints; v1 data-quality migration is separate work.
	return r.client.QualityMonitors.Get(ctx, catalog.GetQualityMonitorRequest{
		TableName: id,
	})
}

func (r *ResourceQualityMonitor) DoCreate(ctx context.Context, config *QualityMonitorState) (string, *catalog.MonitorInfo, error) {
	req := config.CreateMonitor
	req.TableName = config.TableName
	//nolint:staticcheck // Direct quality_monitor resource still uses legacy monitor endpoints; v1 data-quality migration is separate work.
	response, err := r.client.QualityMonitors.Create(ctx, req)
	if err != nil || response == nil {
		return "", nil, err
	}
	// The backend then sets the monitor up.
	Pending(ctx)
	return response.TableName, response, nil
}

func (r *ResourceQualityMonitor) DoUpdate(ctx context.Context, id string, config *QualityMonitorState, entry *PlanEntry) (*catalog.MonitorInfo, error) {
	updateRequest := catalog.UpdateMonitor{
		TableName:                id,
		BaselineTableName:        config.BaselineTableName,
		CustomMetrics:            config.CustomMetrics,
		DashboardId:              "",
		DataClassificationConfig: config.DataClassificationConfig,
		InferenceLog:             config.InferenceLog,
		LatestMonitorFailureMsg:  "",
		Notifications:            config.Notifications,
		OutputSchemaName:         config.OutputSchemaName,
		Schedule:                 config.Schedule,
		SlicingExprs:             config.SlicingExprs,
		Snapshot:                 config.Snapshot,
		TimeSeries:               config.TimeSeries,
		ForceSendFields:          utils.FilterFields[catalog.UpdateMonitor](config.ForceSendFields),
	}

	// An update of a monitor the backend is still setting up fails with 409 INVALID_STATE_TRANSITION.
	// The wait after its create covers the deploy that created it, but not one whose wait was skipped
	// (DATABRICKS_BUNDLE_RESOURCE_MAX_WAIT), interrupted, or run by a CLI without the wait. No
	// framework hook runs before an update, so DoUpdate waits, and only when the plan saw it pending.
	// DATABRICKS_BUNDLE_RESOURCE_MAX_WAIT bounds this wait like the others: 0 skips it, and once
	// the cap runs out the update goes ahead, as other resources go ahead when it cuts their
	// wait short. The backend then decides, with the 409 if the monitor is still pending.
	if timeout := qualityMonitorUpdateWait(ctx); timeout > 0 && plannedPending(entry) {
		_, err := r.waitWhilePending(ctx, id, timeout)
		// retries.Poll also reports an interrupted deploy as timed out; that one must stop.
		if _, timedOut := errors.AsType[*retries.ErrTimedOut](err); timedOut && timeout < qualityMonitorReadyTimeout && ctx.Err() == nil {
			log.Warnf(ctx, "Stopped waiting for quality monitor %s after %s (DATABRICKS_BUNDLE_RESOURCE_MAX_WAIT); updating it while it is still pending", id, timeout)
		} else if err != nil {
			return nil, err
		}
	}

	//nolint:staticcheck // Direct quality_monitor resource still uses legacy monitor endpoints; v1 data-quality migration is separate work.
	response, err := r.client.QualityMonitors.Update(ctx, updateRequest)
	if err != nil {
		return nil, err
	}

	return response, nil
}

// Status reports a monitor the backend is still setting up as pending, so a deploy that reports
// success leaves a monitor that works and that the next deploy can change.
func (*ResourceQualityMonitor) Status(_ context.Context, info *catalog.MonitorInfo) (ResourceStatus, error) {
	switch info.Status {
	case catalog.MonitorInfoStatusMonitorStatusActive:
		return StatusReady, nil
	case catalog.MonitorInfoStatusMonitorStatusPending:
		return StatusPending, nil
	case catalog.MonitorInfoStatusMonitorStatusDeletePending:
		// A create for its table fails until it is gone, so the framework waits for that first.
		return StatusDeleting, nil
	default:
		return StatusFailed, qualityMonitorStatusError(info.TableName, info)
	}
}

// qualityMonitorUpdateWait returns how long DoUpdate may wait for a pending monitor: 0 when
// DATABRICKS_BUNDLE_RESOURCE_MAX_WAIT is 0, the full timeout when no cap applies (negative).
func qualityMonitorUpdateWait(ctx context.Context) time.Duration {
	maxWait, ok := resourceMaxWait(ctx)
	if !ok || maxWait < 0 {
		return qualityMonitorReadyTimeout
	}
	return min(qualityMonitorReadyTimeout, maxWait)
}

// plannedPending reports whether the plan's read found the monitor pending.
func plannedPending(entry *PlanEntry) bool {
	remote, ok := entry.RemoteState.(*catalog.MonitorInfo)
	return ok && remote.Status == catalog.MonitorInfoStatusMonitorStatusPending
}

// waitWhilePending polls the monitor until it leaves MONITOR_STATUS_PENDING and returns it. The reads
// share the poll's deadline, so a slow read can't outlast it; a read cut off by it, or one that fails
// with a transient error, keeps the poll going until it times out. Retries around a wait that
// returned no error don't start a new one: they find the monitor active on the first read.
func (r *ResourceQualityMonitor) waitWhilePending(ctx context.Context, id string, timeout time.Duration) (*catalog.MonitorInfo, error) {
	pollCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return retries.Poll(pollCtx, timeout, func() (*catalog.MonitorInfo, *retries.Err) {
		info, err := r.DoRead(pollCtx, id)
		if err != nil && (pollCtx.Err() != nil || retry.IsTransientRead(ctx, err)) {
			return nil, retries.Continues(err.Error())
		}
		if err != nil {
			return nil, retries.Halt(err)
		}
		if info.Status == catalog.MonitorInfoStatusMonitorStatusPending {
			return nil, retries.Continues(fmt.Sprintf("quality monitor %s is %s", id, info.Status))
		}
		return info, nil
	})
}

func qualityMonitorStatusError(id string, info *catalog.MonitorInfo) error {
	if info.LatestMonitorFailureMsg != "" {
		return fmt.Errorf("quality monitor %s is %s: %s", id, info.Status, info.LatestMonitorFailureMsg)
	}
	return fmt.Errorf("quality monitor %s is %s", id, info.Status)
}

func (r *ResourceQualityMonitor) DoDelete(ctx context.Context, id string, _ *QualityMonitorState) error {
	//nolint:staticcheck // Direct quality_monitor resource still uses legacy monitor endpoints; v1 data-quality migration is separate work.
	_, err := r.client.QualityMonitors.Delete(ctx, catalog.DeleteQualityMonitorRequest{
		TableName: id,
	})
	return err
}
