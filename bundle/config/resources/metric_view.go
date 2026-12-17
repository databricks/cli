package resources

import (
	"context"
	"net/url"

	"github.com/databricks/cli/libs/workspaceurls"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/marshal"
	"github.com/databricks/databricks-sdk-go/service/catalog"
)

// MetricView is a Unity Catalog metric view. It has no REST API; the direct
// engine manages it with SQL DDL run on warehouse_id.
type MetricView struct {
	BaseResource
	ID string `json:"id,omitempty" bundle:"readonly"`

	CatalogName string `json:"catalog_name"`
	SchemaName  string `json:"schema_name"`
	Name        string `json:"name"`
	WarehouseId string `json:"warehouse_id"`

	// Comment is the view comment. A top-level comment in the definition is
	// moved here during bundle initialization.
	Comment string `json:"comment,omitempty"`

	// Properties are the table properties of the view. Properties set outside
	// the bundle that the config does not declare are left in place.
	Properties map[string]string `json:"properties,omitempty"`

	// Spec is the YAML definition of the metric view, either as a YAML string
	// or as an inline mapping. It is not modeled: every key is passed through,
	// so definitions of any version deploy as written. Mutually exclusive with
	// FilePath.
	Spec any `json:"spec,omitempty"`

	// FilePath points to a local metric view YAML file (for example
	// *.metricview.yaml). Mutually exclusive with Spec; loaded into Spec during
	// bundle initialization.
	FilePath string `json:"file_path,omitempty"`

	Grants []catalog.PrivilegeAssignment `json:"grants,omitempty"`

	// ForceSendFields keeps a comment that is set to "" through the
	// conversions of the config, so that NormalizeViewDefinitions can reject
	// it next to a comment inside the definition.
	ForceSendFields []string `json:"-" url:"-"`
}

func (m *MetricView) UnmarshalJSON(b []byte) error {
	return marshal.Unmarshal(b, m)
}

func (m MetricView) MarshalJSON() ([]byte, error) {
	return marshal.Marshal(m)
}

// Exists looks the view up through the Unity Catalog tables API, which needs
// no warehouse, and rejects an object of another type with the same name.
func (*MetricView) Exists(ctx context.Context, w *databricks.WorkspaceClient, id string) (bool, error) {
	return ucViewExists(ctx, w, id, catalog.TableTypeMetricView, "a metric view")
}

func (*MetricView) ResourceDescription() ResourceDescription {
	return ResourceDescription{
		SingularName:  "metric_view",
		PluralName:    "metric_views",
		SingularTitle: "Metric view",
		PluralTitle:   "Metric views",
	}
}

// InitializeURL uses the ID, the full name the view was deployed under,
// because the name fields can hold unresolved references.
func (m *MetricView) InitializeURL(baseURL url.URL) {
	if m.ID == "" {
		return
	}
	m.URL = workspaceurls.ResourceURL(baseURL, "metric_views", m.ID)
}

// GetName returns the deployed full name, which is also the name of a view
// that is removed from the config, or the full name from the config.
func (m *MetricView) GetName() string {
	return viewFullName(m.ID, m.CatalogName, m.SchemaName, m.Name)
}
