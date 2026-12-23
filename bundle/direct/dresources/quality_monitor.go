package dresources

import (
	"context"
	"fmt"
	"time"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/libs/structs/structaccess"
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
	// WaitAfterCreate covers the deploy that created it, but not one whose wait was skipped
	// (DATABRICKS_BUNDLE_RESOURCE_MAX_WAIT), interrupted, or run by a CLI without the wait. No
	// framework hook runs before an update, so DoUpdate waits, and only when the plan saw it pending.
	if plannedPending(entry) {
		timeout := qualityMonitorReadyTimeout
		if maxWait, ok := resourceMaxWait(ctx); ok && maxWait > 0 {
			timeout = min(timeout, maxWait)
		}
		if _, err := r.waitWhilePending(ctx, id, timeout); err != nil {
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

// WaitAfterCreate waits until the backend has set the monitor up, so a deploy that reports success
// leaves a monitor that works and that the next deploy can change.
func (r *ResourceQualityMonitor) WaitAfterCreate(ctx context.Context, id string, _ *QualityMonitorState) (*catalog.MonitorInfo, error) {
	info, err := r.waitWhilePending(ctx, id, qualityMonitorReadyTimeout)
	if err != nil {
		return nil, err
	}
	if info.Status != catalog.MonitorInfoStatusMonitorStatusActive {
		return nil, qualityMonitorStatusError(id, info)
	}
	return info, nil
}

// plannedPending reports whether the plan's read found the monitor pending. The remote state is a
// map in a plan loaded from a file, so the status is read by name.
func plannedPending(entry *PlanEntry) bool {
	status, err := structaccess.GetByString(entry.RemoteState, "status")
	return err == nil && fmt.Sprint(status) == string(catalog.MonitorInfoStatusMonitorStatusPending)
}

// waitWhilePending polls the monitor until it leaves MONITOR_STATUS_PENDING and returns it.
func (r *ResourceQualityMonitor) waitWhilePending(ctx context.Context, id string, timeout time.Duration) (*catalog.MonitorInfo, error) {
	return retries.Poll(ctx, timeout, func() (*catalog.MonitorInfo, *retries.Err) {
		info, err := r.DoRead(ctx, id)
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
