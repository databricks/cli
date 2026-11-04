package dresources

import (
	"context"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/service/dataquality"
)

// Data quality monitors on Unity Catalog tables and schemas.
// API: https://docs.databricks.com/api/workspace/dataquality
// Terraform: databricks_data_quality_monitor
//
// The engine id is {object_type}/{object_id}; see resources.DataQualityMonitorID.
type ResourceDataQualityMonitor struct {
	client *databricks.WorkspaceClient
}

func (*ResourceDataQualityMonitor) New(client *databricks.WorkspaceClient) *ResourceDataQualityMonitor {
	return &ResourceDataQualityMonitor{client: client}
}

func (*ResourceDataQualityMonitor) PrepareState(input *resources.DataQualityMonitor) *dataquality.Monitor {
	return &input.Monitor
}

func (r *ResourceDataQualityMonitor) DoRead(ctx context.Context, id string) (*dataquality.Monitor, error) {
	objectType, objectID, err := resources.ParseDataQualityMonitorID(id)
	if err != nil {
		return nil, err
	}
	return r.client.DataQuality.GetMonitor(ctx, dataquality.GetMonitorRequest{
		ObjectType: objectType,
		ObjectId:   objectID,
	})
}

func (r *ResourceDataQualityMonitor) DoCreate(ctx context.Context, config *dataquality.Monitor) (string, *dataquality.Monitor, error) {
	response, err := r.client.DataQuality.CreateMonitor(ctx, dataquality.CreateMonitorRequest{
		Monitor: *config,
	})
	if err != nil {
		return "", nil, err
	}
	return resources.DataQualityMonitorID(response.ObjectType, response.ObjectId), response, nil
}

// DoUpdate sends update_mask "*", which the API documents as replacing the monitor's settings with
// the ones in the request (see AnomalyDetectionConfig.notification_settings in the SDK).
func (r *ResourceDataQualityMonitor) DoUpdate(ctx context.Context, id string, config *dataquality.Monitor, _ *PlanEntry) (*dataquality.Monitor, error) {
	objectType, objectID, err := resources.ParseDataQualityMonitorID(id)
	if err != nil {
		return nil, err
	}
	return r.client.DataQuality.UpdateMonitor(ctx, dataquality.UpdateMonitorRequest{
		ObjectType: objectType,
		ObjectId:   objectID,
		Monitor:    *config,
		UpdateMask: "*",
	})
}

// DoDelete removes the monitor. The API leaves its metric tables and dashboard in place.
func (r *ResourceDataQualityMonitor) DoDelete(ctx context.Context, id string, _ *dataquality.Monitor) error {
	objectType, objectID, err := resources.ParseDataQualityMonitorID(id)
	if err != nil {
		return err
	}
	return r.client.DataQuality.DeleteMonitor(ctx, dataquality.DeleteMonitorRequest{
		ObjectType: objectType,
		ObjectId:   objectID,
	})
}
