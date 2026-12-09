package resources

import (
	"context"
	"net/url"

	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/workspaceurls"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/marshal"
	"github.com/databricks/databricks-sdk-go/service/postgres"
)

type PostgresProjectConfig struct {
	postgres.ProjectSpec

	// ProjectId is the user-specified ID for the project (becomes part of the hierarchical name).
	// This is specified during creation and becomes part of Name: "projects/{project_id}"
	ProjectId string `json:"project_id"`

	// PurgeOnDelete, when true, hard-deletes the project on destroy (Purge=true on
	// DeleteProject). When false or unset, the backend performs a soft delete that
	// can be undone within the project's retention window. Input-only: not
	// returned by the GET API.
	PurgeOnDelete *bool `json:"purge_on_delete,omitempty"`
}

func (c *PostgresProjectConfig) UnmarshalJSON(b []byte) error {
	return marshal.Unmarshal(b, c)
}

func (c PostgresProjectConfig) MarshalJSON() ([]byte, error) {
	return marshal.Marshal(c)
}

type PostgresProject struct {
	BaseResource
	ID string `json:"id,omitempty" bundle:"readonly"`
	PostgresProjectConfig

	Permissions []Permission `json:"permissions,omitempty"`

	// Uid holds the project's uid loaded from state, used only to build the URL: the workspace UI
	// opens a project by its uid, not by its name.
	Uid string `json:"uid,omitempty" bundle:"internal"`
}

func (p *PostgresProject) UnmarshalJSON(b []byte) error {
	return marshal.Unmarshal(b, p)
}

func (p PostgresProject) MarshalJSON() ([]byte, error) {
	return marshal.Marshal(p)
}

func (p *PostgresProject) Exists(ctx context.Context, w *databricks.WorkspaceClient, name string) (bool, error) {
	_, err := w.Postgres.GetProject(ctx, postgres.GetProjectRequest{Name: name})
	if err != nil {
		log.Debugf(ctx, "postgres project %s does not exist", name)
		return false, err
	}
	return true, nil
}

func (p *PostgresProject) ResourceDescription() ResourceDescription {
	return ResourceDescription{
		SingularName:  "postgres_project",
		PluralName:    "postgres_projects",
		SingularTitle: "Postgres project",
		PluralTitle:   "Postgres projects",
	}
}

func (p *PostgresProject) GetName() string {
	return p.DisplayName
}

// GetURL reports no URL for a project whose state has no uid yet (written by an older CLI), rather
// than showing it as not deployed; its next deploy records the uid.
func (p *PostgresProject) GetURL() (string, bool) {
	if p.ID != "" && p.Uid == "" {
		return "", false
	}
	return p.URL, true
}

func (p *PostgresProject) InitializeURL(baseURL url.URL) {
	if p.Uid == "" {
		return
	}
	p.URL = workspaceurls.PostgresProjectURL(baseURL, p.Uid)
}
