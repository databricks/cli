package resources

import (
	"context"
	"net/url"

	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/workspaceurls"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/marshal"
	"github.com/databricks/databricks-sdk-go/service/apps"
)

// AppConfig represents the inline app.yaml configuration structure.
// This matches the structure of an app.yaml file that can be used to configure how the app runs.
type AppConfig struct {
	// Command specifies the command to run the app (e.g., ["streamlit", "run", "app.py"])
	Command []string `json:"command,omitempty" yaml:"command,omitempty"`

	// Env contains environment variables to set for the app
	Env []AppEnvVar `json:"env,omitempty" yaml:"env,omitempty"`
}

// AppEnvVar represents an environment variable configuration for an app
type AppEnvVar struct {
	// Name is the environment variable name
	Name string `json:"name" yaml:"name"`

	// Value is the environment variable value
	Value string `json:"value,omitempty" yaml:"value,omitempty"`

	// ValueFrom is the name of an external Databricks resource that contains the value, such as a secret or a database table.
	ValueFrom string `json:"value_from,omitempty" yaml:"value_from,omitempty"`
}

type App struct {
	BaseResource
	apps.App        //nolint:govet // apps.App.{Id,Url} and our depth-0 {ID,URL} fields carry the same json names; the depth-0 fields win
	ID       string `json:"id,omitempty" bundle:"readonly"`
	URL      string `json:"url,omitempty" bundle:"internal"`

	// Note: apps.App already includes GitRepository field from the SDK

	// Lifecycle shadows BaseResource.Lifecycle to add support for lifecycle.started.
	Lifecycle *LifecycleWithStarted `json:"lifecycle,omitempty"`

	// SourceCodePath and GitSource come from the embedded apps.App. DABs treats them as
	// deploy-only: source_code_path points at app source on local disk and is translated to
	// its workspace path, and both are passed to the Deploy API rather than sent as resource
	// attributes. Declaring them here too would duplicate their json tags and break diffing.

	// Config represents inline app.yaml configuration for the app.
	// When specified, this configuration is written to an app.yaml file in the source code path during deployment.
	// This allows users to define app configuration directly in the bundle YAML instead of maintaining a separate app.yaml file.
	Config *AppConfig `json:"config,omitempty"`

	// ThumbnailPath is the local path of a PNG or JPEG image shown for the app in the Apps UI.
	ThumbnailPath string `json:"thumbnail_path,omitempty"`

	// Thumbnail is the base64-encoded image read from ThumbnailPath (see ConfigureAppThumbnail).
	// It has the same name as in the state (dresources.AppState) and the API (apps.AppThumbnail).
	// It was thumbnail_content in v1.28.0 to v1.30.0, and keeps that field's bitmap bit.
	Thumbnail string `json:"thumbnail,omitempty" bundle:"internal" bitmap:"renamed_from=thumbnail_content"`

	// SourceCodeDigest is the content digest of the files file sync uploads to SourceCodePath,
	// set for apps the bundle may start (see ResolveAppSourceCodeDigests).
	SourceCodeDigest string `json:"source_code_digest,omitempty" bundle:"internal"`

	Permissions []AppPermission `json:"permissions,omitempty"`
}

// GetLifecycle returns the lifecycle settings, using LifecycleWithStarted.
func (a *App) GetLifecycle() LifecycleConfig {
	if a.Lifecycle == nil {
		return LifecycleWithStarted{}
	}
	return *a.Lifecycle
}

func (a *App) UnmarshalJSON(b []byte) error {
	return marshal.Unmarshal(b, a)
}

func (a App) MarshalJSON() ([]byte, error) {
	return marshal.Marshal(a)
}

func (a *App) Exists(ctx context.Context, w *databricks.WorkspaceClient, name string) (bool, error) {
	_, err := w.Apps.GetByName(ctx, name)
	if err != nil {
		log.Debugf(ctx, "app %s does not exist", name)
		return false, err
	}
	return true, nil
}

func (*App) ResourceDescription() ResourceDescription {
	return ResourceDescription{
		SingularName:  "app",
		PluralName:    "apps",
		SingularTitle: "App",
		PluralTitle:   "Apps",
	}
}

func (a *App) InitializeURL(baseURL url.URL) {
	// ID is the deployed app's name, set from the deployment state.
	if a.ID == "" {
		return
	}
	a.URL = workspaceurls.ResourceURL(baseURL, "apps", a.ID)
}

// GetURL returns App.URL: it shadows BaseResource.URL, which InitializeURL does not set.
func (a *App) GetURL() (string, bool) {
	return a.URL, true
}

func (a *App) GetName() string {
	// Prefer name from the state - that is what is actually deployed
	if a.ID != "" {
		return a.ID
	}
	return a.Name
}
