package resources

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"github.com/databricks/cli/libs/log"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/marshal"
	"github.com/databricks/databricks-sdk-go/service/dataquality"
)

type DataQualityMonitor struct {
	BaseResource
	ID string `json:"id,omitempty" bundle:"readonly"`
	dataquality.Monitor
}

func (m *DataQualityMonitor) UnmarshalJSON(b []byte) error {
	return marshal.Unmarshal(b, m)
}

func (m DataQualityMonitor) MarshalJSON() ([]byte, error) {
	return marshal.Marshal(m)
}

// DataQualityMonitorID composes the engine id of a monitor. The API addresses a monitor by
// object_type and object_id together and has no single identifier.
func DataQualityMonitorID(objectType, objectID string) string {
	return objectType + "/" + objectID
}

// ParseDataQualityMonitorID splits an id built by DataQualityMonitorID.
func ParseDataQualityMonitorID(id string) (objectType, objectID string, err error) {
	objectType, objectID, ok := strings.Cut(id, "/")
	if !ok || objectType == "" || objectID == "" {
		return "", "", fmt.Errorf("invalid data quality monitor id %q, expected {object_type}/{object_id}", id)
	}
	return objectType, objectID, nil
}

func (m *DataQualityMonitor) Exists(ctx context.Context, w *databricks.WorkspaceClient, id string) (bool, error) {
	objectType, objectID, err := ParseDataQualityMonitorID(id)
	if err != nil {
		return false, err
	}
	_, err = w.DataQuality.GetMonitor(ctx, dataquality.GetMonitorRequest{
		ObjectType: objectType,
		ObjectId:   objectID,
	})
	if err != nil {
		log.Debugf(ctx, "data quality monitor %s does not exist: %v", id, err)
		if apierr.IsMissing(err) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

func (*DataQualityMonitor) ResourceDescription() ResourceDescription {
	return ResourceDescription{
		SingularName:  "data_quality_monitor",
		PluralName:    "data_quality_monitors",
		SingularTitle: "Data Quality Monitor",
		PluralTitle:   "Data Quality Monitors",
	}
}

func (m *DataQualityMonitor) GetURL() (string, bool) {
	// The UI shows a monitor on its table or schema page, which is addressed by name; the API only
	// gives us the object's UUID.
	return "", false
}

func (m *DataQualityMonitor) InitializeURL(_ url.URL) {
	// See GetURL.
}

func (m *DataQualityMonitor) GetName() string {
	return DataQualityMonitorID(m.ObjectType, m.ObjectId)
}
