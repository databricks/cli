package dms

import (
	"fmt"
	"path"
	"strconv"
	"strings"

	"github.com/databricks/cli/libs/structs/structdiff"
	"github.com/databricks/databricks-sdk-go/service/bundledeployments"
)

// VersionType identifies the kind of deployment a version records.
type VersionType = bundledeployments.VersionType

const (
	VersionTypeDeploy  VersionType = bundledeployments.VersionTypeVersionTypeDeploy
	VersionTypeDestroy VersionType = bundledeployments.VersionTypeVersionTypeDestroy
)

// Metadata is what a version records about the bundle, its source and where it
// landed. The service copies these onto the deployment, so they describe it as of
// its most recent version.
type Metadata struct {
	// DisplayName is the bundle's name, which the deployment is listed under.
	DisplayName string
	// TargetName is the bundle target that was deployed.
	TargetName string
	// Mode is the bundle target's mode, empty when the target sets none.
	Mode      bundledeployments.DeploymentMode
	Workspace *bundledeployments.WorkspaceInfo
}

// deploymentFields are the deployment's own metadata, in the order a mask lists them. Git is not
// among them: the service derives the deployment's from the version that carried it.
var deploymentFields = []string{"display_name", "target_name", "deployment_mode", "workspace_info"}

// CleanPath normalizes a workspace path the way the CLI's own file operations do, and leaves an
// empty path empty.
func CleanPath(p string) string {
	if p == "" {
		return ""
	}
	return path.Clean(p)
}

// cleanWorkspaceInfo returns a copy of ws with its absolute paths normalized, so the service
// records the folders the CLI actually writes to. bundle_root_path is relative and left as is.
func cleanWorkspaceInfo(ws *bundledeployments.WorkspaceInfo) *bundledeployments.WorkspaceInfo {
	if ws == nil {
		return nil
	}
	out := *ws
	out.RootPath = CleanPath(ws.RootPath)
	out.FilePath = CleanPath(ws.FilePath)
	out.GitFolderPath = CleanPath(ws.GitFolderPath)
	return &out
}

// Deployment renders the metadata the deployment owns.
func (m Metadata) Deployment() bundledeployments.Deployment {
	return bundledeployments.Deployment{
		DisplayName:    m.DisplayName,
		TargetName:     m.TargetName,
		DeploymentMode: m.Mode,
		WorkspaceInfo:  cleanWorkspaceInfo(m.Workspace),
	}
}

// StaleFields returns the mask that brings current up to m, empty when the deployment already
// says what this run would say. current is nil before the first recorded deploy.
func (m Metadata) StaleFields(current *bundledeployments.Deployment) string {
	if current == nil {
		return strings.Join(deploymentFields, ",")
	}

	want := m.Deployment()
	var stale []string
	if want.DisplayName != current.DisplayName {
		stale = append(stale, "display_name")
	}
	if want.TargetName != current.TargetName {
		stale = append(stale, "target_name")
	}
	if want.DeploymentMode != current.DeploymentMode {
		stale = append(stale, "deployment_mode")
	}
	if !structdiff.IsEqual(want.WorkspaceInfo, cleanWorkspaceInfo(current.WorkspaceInfo)) {
		stale = append(stale, "workspace_info")
	}
	return strings.Join(stale, ",")
}

// NextVersion is the version number this run will create, given the deployment's most recent
// one. lastVersionID is empty before the deployment has any version.
func NextVersion(lastVersionID string) (int, error) {
	if lastVersionID == "" {
		return 1, nil
	}
	last, err := strconv.Atoi(lastVersionID)
	if err != nil {
		return 0, fmt.Errorf("failed to parse last_version_id %q: %w", lastVersionID, err)
	}
	return last + 1, nil
}

// DeploymentNodeName is the workspace node DMS makes for each deployment.
// Keep it equal to the service's DEPLOYMENT_NODE_NAME.
const DeploymentNodeName = "resources.deployment.json"

// DeploymentName, VersionName and OperationName build the resource names the
// service uses, so callers pass only ids.
func DeploymentName(deploymentID string) string {
	return "deployments/" + deploymentID
}

func VersionName(deploymentID string, version int) string {
	return fmt.Sprintf("deployments/%s/versions/%d", deploymentID, version)
}

// OperationName drops the state prefix DMS keys don't use (see StatePrefix).
func OperationName(deploymentID string, version int, stateKey string) string {
	return VersionName(deploymentID, version) + "/operations/" + strings.TrimPrefix(stateKey, StatePrefix)
}

// DeploymentIDFromName pulls the id out of a "deployments/{id}" name.
func DeploymentIDFromName(name string) (string, error) {
	id, ok := strings.CutPrefix(name, DeploymentName(""))
	if !ok || id == "" {
		return "", fmt.Errorf("unexpected deployment name %q from the deployment history service", name)
	}
	return id, nil
}

// DeploymentUpdate builds the deployment with only the masked fields.
// A masked field must be sent even when empty (empty = clear it), so ForceSendFields stops omitempty dropping it.
func DeploymentUpdate(metadata Metadata, mask string) bundledeployments.Deployment {
	full := metadata.Deployment()
	var dep bundledeployments.Deployment
	for path := range strings.SplitSeq(mask, ",") {
		switch path {
		case "display_name":
			dep.DisplayName = full.DisplayName
			dep.ForceSendFields = append(dep.ForceSendFields, "DisplayName")
		case "target_name":
			dep.TargetName = full.TargetName
			dep.ForceSendFields = append(dep.ForceSendFields, "TargetName")
		case "deployment_mode":
			dep.DeploymentMode = full.DeploymentMode
			dep.ForceSendFields = append(dep.ForceSendFields, "DeploymentMode")
		case "workspace_info":
			dep.WorkspaceInfo = full.WorkspaceInfo
			dep.ForceSendFields = append(dep.ForceSendFields, "WorkspaceInfo")
		}
	}
	return dep
}
