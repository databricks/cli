package dresources

import (
	"context"
	"fmt"
	"time"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/libs/utils"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/marshal"
	"github.com/databricks/databricks-sdk-go/retries"
	"github.com/databricks/databricks-sdk-go/service/catalog"
)

// qualityMonitorReadyTimeout is how long a deploy waits for a monitor to leave
// MONITOR_STATUS_PENDING; the Terraform provider used the same limit.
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

func (r *ResourceQualityMonitor) DoUpdate(ctx context.Context, id string, config *QualityMonitorState, _ *PlanEntry) (*catalog.MonitorInfo, error) {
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

	//nolint:staticcheck // Direct quality_monitor resource still uses legacy monitor endpoints; v1 data-quality migration is separate work.
	response, err := r.client.QualityMonitors.Update(ctx, updateRequest)
	if err != nil {
		return nil, err
	}

	return response, nil
}

// WaitAfterCreate waits until the monitor is active. Create returns while the backend still sets the
// monitor up (MONITOR_STATUS_PENDING), and an update in that state fails with 409
// INVALID_STATE_TRANSITION, so the next deploy that changes the monitor would fail.
func (r *ResourceQualityMonitor) WaitAfterCreate(ctx context.Context, id string, _ *QualityMonitorState) (*catalog.MonitorInfo, error) {
	return r.waitForActive(ctx, id)
}

// WaitAfterUpdate waits until the monitor is active again: an update sends it back to
// MONITOR_STATUS_PENDING, like create.
func (r *ResourceQualityMonitor) WaitAfterUpdate(ctx context.Context, id string, _ *QualityMonitorState, _ *PlanEntry) (*catalog.MonitorInfo, error) {
	return r.waitForActive(ctx, id)
}

func (r *ResourceQualityMonitor) waitForActive(ctx context.Context, id string) (*catalog.MonitorInfo, error) {
	return retries.Poll(ctx, qualityMonitorReadyTimeout, func() (*catalog.MonitorInfo, *retries.Err) {
		info, err := r.DoRead(ctx, id)
		if err != nil {
			return nil, retries.Halt(err)
		}
		switch info.Status {
		case catalog.MonitorInfoStatusMonitorStatusActive:
			return info, nil
		case catalog.MonitorInfoStatusMonitorStatusError, catalog.MonitorInfoStatusMonitorStatusFailed:
			if info.LatestMonitorFailureMsg != "" {
				return nil, retries.Halt(fmt.Errorf("quality monitor %s is %s: %s", id, info.Status, info.LatestMonitorFailureMsg))
			}
			return nil, retries.Halt(fmt.Errorf("quality monitor %s is %s", id, info.Status))
		default:
			return nil, retries.Continues(fmt.Sprintf("quality monitor %s is %s", id, info.Status))
		}
	})
}

func (r *ResourceQualityMonitor) DoDelete(ctx context.Context, id string, _ *QualityMonitorState) error {
	//nolint:staticcheck // Direct quality_monitor resource still uses legacy monitor endpoints; v1 data-quality migration is separate work.
	_, err := r.client.QualityMonitors.Delete(ctx, catalog.DeleteQualityMonitorRequest{
		TableName: id,
	})
	return err
}
