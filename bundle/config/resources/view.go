package resources

import (
	"context"
	"fmt"
	"net/url"

	"github.com/databricks/cli/libs/workspaceurls"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/service/catalog"
)

// ViewColumn is a column of a view as declared in its header.
type ViewColumn struct {
	Name    string `json:"name"`
	Comment string `json:"comment,omitempty"`
}

// View is a Unity Catalog view defined by a SQL query. It has no REST API; the
// direct engine manages it with SQL DDL run on warehouse_id.
type View struct {
	BaseResource
	ID string `json:"id,omitempty" bundle:"readonly"`

	CatalogName string `json:"catalog_name"`
	SchemaName  string `json:"schema_name"`
	Name        string `json:"name"`
	WarehouseId string `json:"warehouse_id"`

	Comment       string            `json:"comment,omitempty"`
	Columns       []ViewColumn      `json:"columns,omitempty"`
	SchemaBinding string            `json:"schema_binding,omitempty"`
	Properties    map[string]string `json:"properties,omitempty"`

	// Query is the SQL query of the view. Mutually exclusive with FilePath.
	Query string `json:"query,omitempty"`

	// FilePath points to a local .sql file holding the query. Mutually
	// exclusive with Query; loaded into Query during bundle initialization.
	FilePath string `json:"file_path,omitempty"`

	Grants []catalog.PrivilegeAssignment `json:"grants,omitempty"`
}

// Exists looks the view up through the Unity Catalog tables API, which needs
// no warehouse, and rejects an object of another type with the same name.
func (*View) Exists(ctx context.Context, w *databricks.WorkspaceClient, id string) (bool, error) {
	return ucViewExists(ctx, w, id, catalog.TableTypeView, "a view")
}

func ucViewExists(ctx context.Context, w *databricks.WorkspaceClient, id string, tableType catalog.TableType, kind string) (bool, error) {
	t, err := w.Tables.GetByFullName(ctx, id)
	if apierr.IsMissing(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if t.TableType != tableType {
		return false, fmt.Errorf("%s exists as %q, not %s", id, t.TableType, kind)
	}
	return true, nil
}

func (*View) ResourceDescription() ResourceDescription {
	return ResourceDescription{
		SingularName:  "view",
		PluralName:    "views",
		SingularTitle: "View",
		PluralTitle:   "Views",
	}
}

// InitializeURL uses the ID, the full name the view was deployed under,
// because the name fields can hold unresolved references.
func (v *View) InitializeURL(baseURL url.URL) {
	if v.ID == "" {
		return
	}
	v.URL = workspaceurls.ResourceURL(baseURL, "views", v.ID)
}

// GetName returns the deployed full name, which is also the name of a view
// that is removed from the config, or the full name from the config.
func (v *View) GetName() string {
	return viewFullName(v.ID, v.CatalogName, v.SchemaName, v.Name)
}

func viewFullName(id, catalogName, schemaName, name string) string {
	if id != "" {
		return id
	}
	return fmt.Sprintf("%s.%s.%s", catalogName, schemaName, name)
}
