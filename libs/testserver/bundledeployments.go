package testserver

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	sdktime "github.com/databricks/databricks-sdk-go/common/types/time"
	"github.com/databricks/databricks-sdk-go/service/bundledeployments"
	"github.com/databricks/databricks-sdk-go/service/workspace"
)

// Handlers for the Deployment Metadata Service (DMS) API under /api/2.0/bundle.

// maxOperationsPerVersion mirrors the service's compiled-in default. A bundle past it cannot
// be recorded, since the operation set is fixed when the version is created.
const maxOperationsPerVersion = 800

// operationStatusPending is what CreateVersion leaves on a staged operation. Declared here
// because the SDK enum is generated from the OpenAPI spec, which trails the service proto.
const operationStatusPending bundledeployments.OperationStatus = "OPERATION_STATUS_PENDING"

// State is kept in FakeWorkspace.DmsDeployments, keyed by deployment ID.

// dmsDeploymentNodeName is the workspace node name the service uses for deployments.
// It must match DEPLOYMENT_NODE_NAME on the service side (DeploymentWhsClient).
const dmsDeploymentNodeName = "resources.deployment.json"

// dmsUpdatableOperationFields are the update_mask paths UpdateOperation accepts. Any
// other path is rejected, and action_type in particular is fixed when the operation is
// created.
var dmsUpdatableOperationFields = []string{"state", "error_message", "resource_id", "status"}

// dmsResourceTypes lists the resource_key prefixes accepted by DMS.
// NOTE: When adding a type here, also add the corresponding enum in bundle/metadata-service/service.proto
// and prefix mapping in parser/ResourceTypes.java in Universe.
var dmsResourceTypes = []string{
	"agent_services",
	"alerts",
	"apps",
	"catalogs",
	"cluster_policies",
	"clusters",
	"dashboards",
	"data_quality_monitors",
	"database_catalogs",
	"database_instances",
	"experiments",
	"external_locations",
	"features",
	"genie_spaces",
	"instance_pools",
	"internal_immutable_folders",
	"internal_immutable_snapshots",
	"job_runs",
	"jobs",
	"materialization_sets",
	"mcp_services",
	"model_provider_services",
	"model_services",
	"model_serving_endpoints",
	"models",
	"pipelines",
	"postgres_branches",
	"postgres_catalogs",
	"postgres_databases",
	"postgres_endpoints",
	"postgres_projects",
	"postgres_roles",
	"postgres_snapshot_schedules",
	"postgres_synced_tables",
	"quality_monitors",
	"registered_models",
	"schemas",
	"secret_scopes",
	"secrets",
	"sql_warehouses",
	"synced_database_tables",
	"vector_search_endpoints",
	"vector_search_indexes",
	"volumes",
}

// DmsDeployment holds a deployment record together with the versions and
// resources recorded under it, so the read APIs (ListVersions/ListResources)
// can serve back what deploys wrote.
type DmsDeployment struct {
	Deployment bundledeployments.Deployment
	Versions   map[string]*bundledeployments.Version
	// resources is the latest resource state per resource key, updated as
	// operations are recorded.
	Resources map[string]bundledeployments.Resource
	// operations holds the recorded operations by resource name. The service keeps
	// one per resource per version, so a resource written twice in a version updates
	// its operation rather than adding another.
	Operations map[string]*bundledeployments.Operation
	// PlanEntries holds the plan entries created with BatchCreatePlanEntries, by entry name.
	PlanEntries map[string]json.RawMessage
	// lastSuccessfulVersionID is the highest version completed successfully.
	// The read path treats a non-empty value as "DMS owns the state";
	// the SDK Deployment struct does not yet carry this field.
	LastSuccessfulVersionID string
}

func (s *FakeWorkspace) CreateDeployment(req Request) Response {
	var dep bundledeployments.Deployment
	if err := json.Unmarshal(req.Body, &dep); err != nil {
		return Response{StatusCode: 400, Body: map[string]string{"message": err.Error()}}
	}
	if dep.InitialParentPath == "" {
		return apiError(400, "INVALID_PARAMETER_VALUE", "initial_parent_path is required")
	}

	defer s.LockUnlock()()

	// The service registers the deployment as a workspace node under
	// initial_parent_path and uses that node's ID as the deployment ID, so a
	// get-status on the node path is how clients look the deployment back up.
	nodePath := path.Join(dep.InitialParentPath, dmsDeploymentNodeName)
	if resp, ok := s.requireParentDirectory(nodePath); !ok {
		return resp
	}
	// Like the service, a second create in the same folder is rejected once the record exists,
	// and a node left without a record (a create that failed half-way) is finalized in place.
	var objectID int64
	if existing, ok := s.files[nodePath]; ok {
		objectID = existing.Info.ObjectId
		if _, ok := s.DmsDeployments[strconv.FormatInt(objectID, 10)]; ok {
			return apiError(409, "ALREADY_EXISTS",
				"a deployment already exists under "+dep.InitialParentPath)
		}
	} else {
		objectID = s.nextTreenodeID()
		s.files[nodePath] = FileEntry{
			Info: workspace.ObjectInfo{
				// The service registers its own node type, which get-status reports back;
				// a plain FILE is what the fake used to claim and the real API never returns.
				ObjectType: "BUNDLE_DEPLOYMENT",
				Path:       nodePath,
				ObjectId:   objectID,
			},
		}
	}

	// The record carries no version yet; last_version_id stays empty until
	// the first CreateVersion. A failed registration leaves a record with no versions.
	deploymentID := strconv.FormatInt(objectID, 10)
	s.DmsDeploymentNodes[deploymentID] = nodePath

	if resp, ok := checkWorkspaceInfo(dep.WorkspaceInfo); !ok {
		return resp
	}

	dep.Name = "deployments/" + deploymentID
	dep.Status = bundledeployments.DeploymentStatusDeploymentStatusActive
	s.DmsDeployments[deploymentID] = &DmsDeployment{
		Deployment: dep,
		Versions:   map[string]*bundledeployments.Version{},
		Resources:  map[string]bundledeployments.Resource{},
		Operations: map[string]*bundledeployments.Operation{},
	}
	return Response{Body: dep}
}

func (s *FakeWorkspace) GetDeployment(deploymentID string) Response {
	defer s.LockUnlock()()

	d, ok := s.DmsDeployments[deploymentID]
	if !ok {
		return dmsNotFound("deployment " + deploymentID)
	}

	body, err := deploymentBody(d)
	if err != nil {
		return Response{StatusCode: 500, Body: map[string]string{"message": err.Error()}}
	}
	return Response{Body: body}
}

// deploymentBody renders a deployment with last_successful_version_id, which
// the SDK struct doesn't yet carry. Embedding in a wrapper won't work because
// Deployment.MarshalJSON silently drops sibling fields.
func deploymentBody(d *DmsDeployment) (map[string]any, error) {
	raw, err := json.Marshal(d.Deployment)
	if err != nil {
		return nil, err
	}

	var body map[string]any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&body); err != nil {
		return nil, err
	}

	if d.LastSuccessfulVersionID != "" {
		body["last_successful_version_id"] = d.LastSuccessfulVersionID
	}

	// The service emits these blocks in proto field order rather than the SDK's
	// alphabetical order, and `databricks api` prints response keys verbatim.
	if gi := d.Deployment.GitInfo; gi != nil {
		body["git_info"] = dmsGitInfo{OriginUrl: gi.OriginUrl, Branch: gi.Branch, Commit: gi.Commit}
	}
	if wi := d.Deployment.WorkspaceInfo; wi != nil {
		body["workspace_info"] = dmsWorkspaceInfo{
			RootPath:       wi.RootPath,
			FilePath:       wi.FilePath,
			BundleRootPath: wi.BundleRootPath,
			GitFolderPath:  wi.GitFolderPath,
			SourceLinked:   wi.SourceLinked,
		}
	}
	return body, nil
}

// dmsGitInfo mirrors bundledeployments.GitInfo with fields in the service's key order.
type dmsGitInfo struct {
	OriginUrl string `json:"origin_url,omitempty"`
	Branch    string `json:"branch,omitempty"`
	Commit    string `json:"commit,omitempty"`
}

// dmsWorkspaceInfo mirrors bundledeployments.WorkspaceInfo with fields in the service's
// key order. Only root_path and file_path have been observed on cloud; the rest follow.
type dmsWorkspaceInfo struct {
	RootPath       string `json:"root_path,omitempty"`
	FilePath       string `json:"file_path,omitempty"`
	BundleRootPath string `json:"bundle_root_path,omitempty"`
	GitFolderPath  string `json:"git_folder_path,omitempty"`
	SourceLinked   bool   `json:"source_linked,omitempty"`
}

// dmsUpdatableDeploymentFields are the update_mask paths UpdateDeployment accepts.
var dmsUpdatableDeploymentFields = []string{"display_name", "target_name", "deployment_mode", "workspace_info"}

// checkWorkspaceInfo rejects a bundle_root_path without the git_folder_path it is relative to,
// and a root_path or file_path that is not absolute, which is what the service does.
func checkWorkspaceInfo(ws *bundledeployments.WorkspaceInfo) (Response, bool) {
	if ws != nil {
		if ws.RootPath != "" && !strings.HasPrefix(ws.RootPath, "/") {
			return dmsInvalidArgument("workspace_info.root_path must be an absolute workspace path"), false
		}
		if ws.FilePath != "" && !strings.HasPrefix(ws.FilePath, "/") {
			return dmsInvalidArgument("workspace_info.file_path must be an absolute workspace path"), false
		}
	}
	if ws != nil && (ws.GitFolderPath == "") != (ws.BundleRootPath == "") {
		return dmsInvalidArgument("workspace_info.git_folder_path and workspace_info.bundle_root_path must be set together"), false
	}
	return Response{}, true
}

func (s *FakeWorkspace) UpdateDeployment(req Request, deploymentID string) Response {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(req.Body, &raw); err != nil {
		return Response{StatusCode: 400, Body: map[string]string{"message": err.Error()}}
	}
	var dep bundledeployments.Deployment
	if err := json.Unmarshal(req.Body, &dep); err != nil {
		return Response{StatusCode: 400, Body: map[string]string{"message": err.Error()}}
	}

	updateMask := req.URL.Query().Get("update_mask")
	if updateMask == "" {
		return dmsInvalidArgument("update_mask is required")
	}
	update := map[string]bool{}
	for path := range strings.SplitSeq(updateMask, ",") {
		path = strings.TrimSpace(path)
		if !slices.Contains(dmsUpdatableDeploymentFields, path) {
			return dmsInvalidArgument("update_mask path " + path + " is not updatable")
		}
		if _, sent := raw[path]; !sent {
			// An empty value is how a field is cleared (except deployment_mode, below), so the field
			// has to be there to say so.
			return dmsInvalidArgument(path + " is required when '" + path + "' is in update_mask")
		}
		update[path] = true
	}

	// The service rejects an unset mode on update, though CreateDeployment accepts one, so a mode
	// once stored can't be cleared.
	if update["deployment_mode"] && dep.DeploymentMode == "" {
		return dmsInvalidArgument("deployment_mode is not a recognized value")
	}

	if resp, ok := checkWorkspaceInfo(dep.WorkspaceInfo); !ok {
		return resp
	}

	defer s.LockUnlock()()

	d, ok := s.DmsDeployments[deploymentID]
	if !ok {
		return dmsNotFound("deployment " + deploymentID)
	}

	// Only the masked paths are written; every other field of the body is ignored.
	if update["display_name"] {
		d.Deployment.DisplayName = dep.DisplayName
	}
	if update["target_name"] {
		d.Deployment.TargetName = dep.TargetName
	}
	if update["deployment_mode"] {
		d.Deployment.DeploymentMode = dep.DeploymentMode
	}
	if update["workspace_info"] {
		d.Deployment.WorkspaceInfo = dep.WorkspaceInfo
	}

	body, err := deploymentBody(d)
	if err != nil {
		return Response{StatusCode: 500, Body: map[string]string{"message": err.Error()}}
	}
	return Response{Body: body}
}

func (s *FakeWorkspace) DeleteDeployment(deploymentID string) Response {
	defer s.LockUnlock()()

	// The service trashes the deployment's workspace node, so a later get-status
	// on the node path reports the deployment as absent.
	if nodePath, ok := s.DmsDeploymentNodes[deploymentID]; ok {
		delete(s.files, nodePath)
	}
	delete(s.DmsDeploymentNodes, deploymentID)
	delete(s.DmsDeployments, deploymentID)
	return Response{Body: map[string]any{}}
}

func (s *FakeWorkspace) CreateVersion(req Request, deploymentID string) Response {
	versionID := req.URL.Query().Get("version_id")

	var version bundledeployments.Version
	if err := json.Unmarshal(req.Body, &version); err != nil {
		return Response{StatusCode: 400, Body: map[string]string{"message": err.Error()}}
	}

	// operations rides in the version body like every other field, but is absent from the
	// generated struct while the field is at DEVELOPMENT stage, so it is read separately.
	// Embedding Version instead would promote its own UnmarshalJSON and silently drop this
	// field. It is input only, so it is read here and never returned.
	var staged struct {
		Operations []struct {
			ResourceKey string                                `json:"resource_key"`
			ActionType  bundledeployments.OperationActionType `json:"action_type"`
		} `json:"operations"`
	}
	if err := json.Unmarshal(req.Body, &staged); err != nil {
		return Response{StatusCode: 400, Body: map[string]string{"message": err.Error()}}
	}

	defer s.LockUnlock()()

	d, ok := s.DmsDeployments[deploymentID]
	if !ok {
		return dmsNotFound("deployment " + deploymentID)
	}

	// version_id must be numerically greater than the most recent version,
	// and previous_version_id must name that version to detect concurrent deploys.
	next, err := strconv.ParseInt(versionID, 10, 64)
	if err != nil || next < 1 {
		return dmsInvalidArgument("version_id must be a positive integer, got " + versionID)
	}
	var last int64
	if d.Deployment.LastVersionId != "" {
		last, _ = strconv.ParseInt(d.Deployment.LastVersionId, 10, 64)
	}
	if next <= last {
		return dmsInvalidArgument("version_id " + versionID + " must be greater than the most recent version " + d.Deployment.LastVersionId)
	}
	if version.PreviousVersionId != d.Deployment.LastVersionId {
		return dmsAborted("previous_version_id is outdated; the deployment's most recent version is " + d.Deployment.LastVersionId)
	}

	// Note: deployment lock not modeled. Tests kill the CLI mid-apply, leaving
	// the version in-progress forever, whereas the real service lets the lease expire.

	// A version records its whole operation set up front; there is no API to add one later.
	if len(staged.Operations) > maxOperationsPerVersion {
		return apiError(429, "RESOURCE_EXHAUSTED",
			fmt.Sprintf("a version may stage at most %d operations, got %d", maxOperationsPerVersion, len(staged.Operations)))
	}
	seen := make(map[string]bool, len(staged.Operations))
	for _, staged := range staged.Operations {
		resourceType, _, hasPrefix := strings.Cut(staged.ResourceKey, ".")
		switch {
		case staged.ResourceKey == "":
			return dmsInvalidArgument("operations.resource_key is required")
		case !hasPrefix || !slices.Contains(dmsResourceTypes, resourceType):
			return dmsInvalidArgument("operations.resource_key must have a known resource type prefix (e.g. 'jobs.', 'pipelines.'): " + staged.ResourceKey)
		case staged.ActionType == "":
			return dmsInvalidArgument("operations.action_type is required and must not be UNSPECIFIED for resource " + staged.ResourceKey)
		case seen[staged.ResourceKey]:
			return dmsInvalidArgument("operations must have distinct resource_keys; duplicate: " + staged.ResourceKey)
		}
		seen[staged.ResourceKey] = true
	}

	d.Deployment.LastVersionId = versionID
	version.Name = "deployments/" + deploymentID + "/versions/" + versionID
	version.VersionId = versionID
	version.Status = bundledeployments.VersionStatusVersionStatusInProgress
	version.CreateTime = sdktime.New(time.Unix(0, s.nowNano()).UTC())
	d.Versions[versionID] = &version

	// The deployment's git provenance is derived from the version that carried it; the rest of
	// its metadata is written through CreateDeployment and UpdateDeployment.
	d.Deployment.GitInfo = version.GitInfo

	// Each staged operation starts pending at sequence 0, and the CLI fills in its outcome
	// with UpdateOperation as the resource is applied.
	for _, staged := range staged.Operations {
		opName := "deployments/" + deploymentID + "/versions/" + versionID + "/operations/" + staged.ResourceKey
		d.Operations[opName] = &bundledeployments.Operation{
			Name:        opName,
			ResourceKey: staged.ResourceKey,
			ActionType:  staged.ActionType,
			Status:      operationStatusPending,
			SequenceId:  0,
		}
	}

	return Response{Body: version}
}

func (s *FakeWorkspace) GetVersion(deploymentID, versionID string) Response {
	defer s.LockUnlock()()

	d, ok := s.DmsDeployments[deploymentID]
	if !ok {
		return dmsNotFound("deployment " + deploymentID)
	}
	v, ok := d.Versions[versionID]
	if !ok {
		return dmsNotFound("version " + versionID)
	}
	// Staged operations are input only; they are read back through the operation endpoints.
	version := *v
	version.Operations = nil
	return Response{Body: version}
}

func (s *FakeWorkspace) CompleteVersion(req Request, deploymentID, versionID string) Response {
	var completeReq bundledeployments.CompleteVersionRequest
	if err := json.Unmarshal(req.Body, &completeReq); err != nil {
		return Response{StatusCode: 400, Body: map[string]string{"message": err.Error()}}
	}

	defer s.LockUnlock()()

	d, ok := s.DmsDeployments[deploymentID]
	if !ok {
		return dmsNotFound("deployment " + deploymentID)
	}
	v, ok := d.Versions[versionID]
	if !ok {
		return dmsNotFound("version " + versionID)
	}

	v.Status = bundledeployments.VersionStatusVersionStatusCompleted
	v.CompletionReason = completeReq.CompletionReason
	if completeReq.CompletionReason == bundledeployments.VersionCompleteVersionCompleteSuccess {
		d.LastSuccessfulVersionID = versionID
	}
	return Response{Body: *v}
}

func (s *FakeWorkspace) Heartbeat() Response {
	return Response{Body: bundledeployments.HeartbeatResponse{}}
}

// operationBody renders sequence_id as a JSON string, like the real service.
// The SDK reads that string back into its int64 field, so this matches prod.
func operationBody(op *bundledeployments.Operation) (map[string]any, error) {
	raw, err := json.Marshal(op)
	if err != nil {
		return nil, err
	}

	var body map[string]any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&body); err != nil {
		return nil, err
	}

	body["sequence_id"] = strconv.FormatInt(op.SequenceId, 10)
	return body, nil
}

// dmsOperationUpdate is one operation write as the service reads it, before it looks at storage.
type dmsOperationUpdate struct {
	op bundledeployments.Operation
	// update holds the paths the mask names. Only these are written; other fields keep their
	// values, and omitting state keeps the already-recorded state.
	update map[string]bool
}

// parseOperationUpdate checks one write's body against its update_mask, which the service does
// before reading the operation it applies to.
func parseOperationUpdate(body []byte, updateMask string) (dmsOperationUpdate, Response, bool) {
	// raw tracks which fields the body sent. A masked field with no value means clear it.
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		return dmsOperationUpdate{}, Response{StatusCode: 400, Body: map[string]string{"message": err.Error()}}, false
	}
	// sequence_id comes as a number (SDK) or a string (real service). Operation reads
	// either into int64, so the whole body decodes in one shot.
	var op bundledeployments.Operation
	if err := json.Unmarshal(body, &op); err != nil {
		return dmsOperationUpdate{}, Response{StatusCode: 400, Body: map[string]string{"message": err.Error()}}, false
	}

	if updateMask == "" {
		return dmsOperationUpdate{}, dmsInvalidArgument("update_mask is required"), false
	}
	update := map[string]bool{}
	for path := range strings.SplitSeq(updateMask, ",") {
		path = strings.TrimSpace(path)
		if !slices.Contains(dmsUpdatableOperationFields, path) {
			return dmsOperationUpdate{}, dmsInvalidArgument("update_mask path " + path + " is not updatable"), false
		}
		// state is the exception: masked with no value is how the service is told the resource
		// is gone, which is what stops it being listed.
		if _, sent := raw[path]; !sent && path != "state" {
			// An empty value is how a field is cleared, so the field has to be there to say so.
			return dmsOperationUpdate{}, dmsInvalidArgument(path + " is required when '" + path + "' is in update_mask (an empty value clears it)"), false
		}
		update[path] = true
	}

	// The service parses the status as a proto enum, so a value outside the enum arrives as
	// UNSPECIFIED and is refused. Checked here too: a status the API does not have otherwise
	// passes every local test and fails only against a real workspace.
	if update["status"] {
		switch op.Status {
		case bundledeployments.OperationStatusOperationStatusSucceeded,
			bundledeployments.OperationStatusOperationStatusFailed,
			operationStatusPending:
		default:
			return dmsOperationUpdate{}, dmsInvalidArgument("status is required and must not be UNSPECIFIED when 'status' is in update_mask"), false
		}
	}

	// The service counts only a state it was given as recording one, so these ask whether a
	// value arrived rather than whether the mask names the field.
	_, stateSent := raw["state"]
	recordsState := update["state"] && stateSent

	// A resource_id can be written but not cleared, and only alongside the state it belongs to.
	if update["resource_id"] {
		if op.ResourceId == "" {
			return dmsOperationUpdate{}, dmsInvalidArgument("resource_id is required when 'resource_id' is in update_mask"), false
		}
		if !recordsState {
			return dmsOperationUpdate{}, dmsInvalidArgument("state must be in update_mask when 'resource_id' is"), false
		}
	}

	return dmsOperationUpdate{op: op, update: update}, Response{}, true
}

// checkOperationUpdate validates u against the operation it updates, without changing it.
func checkOperationUpdate(existing *bundledeployments.Operation, u dmsOperationUpdate) (Response, bool) {
	if u.op.SequenceId != existing.SequenceId {
		return dmsAborted("sequence_id is outdated; the operation is at " + strconv.FormatInt(existing.SequenceId, 10)), false
	}

	// Invariants check the operation after the update, not the request.
	// The mask leaves unspecified fields unchanged.
	after := *existing
	writeOperationFields(&after, u)

	failed := after.Status == bundledeployments.OperationStatusOperationStatusFailed
	if !failed && after.ErrorMessage != "" {
		return dmsInvalidArgument("error_message is only allowed when status is OPERATION_STATUS_FAILED"), false
	}

	if u.update["state"] && failed && after.State == "" && leavesLiveResource(after.ActionType) {
		return dmsInvalidArgument("state is required for a " + string(after.ActionType) +
			" operation, because it acts on a resource that already exists and cannot destroy it, even when it fails"), false
	}

	// An operation with state must identify its resource via resource_id,
	// even for failed operations reporting prior state.
	if after.State != "" && after.ResourceId == "" {
		return dmsInvalidArgument("resource_id is required for an operation that records state"), false
	}
	return Response{}, true
}

// writeOperationFields copies the masked fields of u onto op. Only the masked fields change;
// action_type and resource_key stay as created.
func writeOperationFields(op *bundledeployments.Operation, u dmsOperationUpdate) {
	if u.update["state"] {
		op.State = u.op.State
	}
	if u.update["error_message"] {
		op.ErrorMessage = u.op.ErrorMessage
	}
	if u.update["resource_id"] {
		op.ResourceId = u.op.ResourceId
	}
	if u.update["status"] {
		op.Status = u.op.Status
	}
}

// applyOperationUpdate writes a checked update onto existing and moves the deployment's
// resource the way the service does.
func (d *DmsDeployment) applyOperationUpdate(deploymentID, versionID, resourceKey string, existing *bundledeployments.Operation, u dmsOperationUpdate) {
	writeOperationFields(existing, u)
	existing.SequenceId++

	// Only an update that names state moves the resource: naming it with no value clears
	// it and removes the resource, and an update that leaves it out - a failure reporting
	// its outcome - must not disturb what the deployment already holds. Every version
	// stages its operations without state, so re-deriving this from the operation
	// regardless of the mask would drop a resource whose deploy failed before writing.
	if u.update["state"] {
		if existing.State == "" {
			delete(d.Resources, resourceKey)
		} else {
			d.Resources[resourceKey] = bundledeployments.Resource{
				Name:           "deployments/" + deploymentID + "/resources/" + resourceKey,
				ResourceKey:    resourceKey,
				ResourceId:     existing.ResourceId,
				ResourceType:   existing.ResourceType,
				LastActionType: existing.ActionType,
				LastVersionId:  versionID,
				State:          existing.State,
			}
		}
	} else if resource, projected := d.Resources[resourceKey]; projected && u.update["resource_id"] {
		// resource_id is mirrored too, for a resource the deployment still holds.
		resource.ResourceId = existing.ResourceId
		d.Resources[resourceKey] = resource
	}
}

// UpdateOperation applies a later write for a resource already recorded in this
// version. sequence_id is the concurrency precondition and increments on success.
func (s *FakeWorkspace) UpdateOperation(req Request, deploymentID, versionID, resourceKey string) Response {
	u, resp, ok := parseOperationUpdate(req.Body, req.URL.Query().Get("update_mask"))
	if !ok {
		return resp
	}

	defer s.LockUnlock()()

	d, ok := s.DmsDeployments[deploymentID]
	if !ok {
		return dmsNotFound("deployment " + deploymentID)
	}

	opName := "deployments/" + deploymentID + "/versions/" + versionID + "/operations/" + resourceKey
	existing, ok := d.Operations[opName]
	if !ok {
		return dmsNotFound("operation " + opName)
	}
	if resp, ok := checkOperationUpdate(existing, u); !ok {
		return resp
	}
	d.applyOperationUpdate(deploymentID, versionID, resourceKey, existing, u)

	body, err := operationBody(existing)
	if err != nil {
		return Response{StatusCode: 500, Body: map[string]string{"message": err.Error()}}
	}
	return Response{Body: body}
}

func (s *FakeWorkspace) GetOperation(deploymentID, versionID, resourceKey string) Response {
	defer s.LockUnlock()()

	d, ok := s.DmsDeployments[deploymentID]
	if !ok {
		return dmsNotFound("deployment " + deploymentID)
	}
	opName := "deployments/" + deploymentID + "/versions/" + versionID + "/operations/" + resourceKey
	op, ok := d.Operations[opName]
	if !ok {
		return dmsNotFound("operation " + opName)
	}
	body, err := operationBody(op)
	if err != nil {
		return Response{StatusCode: 500, Body: map[string]string{"message": err.Error()}}
	}
	return Response{Body: body}
}

// maxBatchOperationUpdates is the most writes one BatchUpdateOperations call carries.
const maxBatchOperationUpdates = 20

// BatchUpdateOperations applies UpdateOperation's writes for several operations of one version,
// all or none: every write is checked before any is applied, so a rejected batch changes nothing.
// Each entry names its operation in the body, and the results come back in request order.
func (s *FakeWorkspace) BatchUpdateOperations(req Request, deploymentID, versionID string) Response {
	var batch struct {
		Requests []struct {
			Operation  json.RawMessage `json:"operation"`
			UpdateMask string          `json:"update_mask"`
		} `json:"requests"`
	}
	if err := json.Unmarshal(req.Body, &batch); err != nil {
		return Response{StatusCode: 400, Body: map[string]string{"message": err.Error()}}
	}
	if len(batch.Requests) == 0 || len(batch.Requests) > maxBatchOperationUpdates {
		return dmsInvalidArgument(fmt.Sprintf("requests must hold between 1 and %d updates, got %d", maxBatchOperationUpdates, len(batch.Requests)))
	}

	parent := "deployments/" + deploymentID + "/versions/" + versionID
	updates := make([]dmsOperationUpdate, len(batch.Requests))
	keys := make([]string, len(batch.Requests))
	for i, entry := range batch.Requests {
		u, resp, ok := parseOperationUpdate(entry.Operation, entry.UpdateMask)
		if !ok {
			return resp
		}
		key, found := strings.CutPrefix(u.op.Name, parent+"/operations/")
		if !found || key == "" {
			return dmsInvalidArgument(fmt.Sprintf("requests[%d].operation.name must name an operation of %s, got %q", i, parent, u.op.Name))
		}
		if slices.Contains(keys[:i], key) {
			return dmsInvalidArgument(fmt.Sprintf("requests[%d] updates %s again; a batch updates each operation once", i, u.op.Name))
		}
		updates[i], keys[i] = u, key
	}

	defer s.LockUnlock()()

	d, ok := s.DmsDeployments[deploymentID]
	if !ok {
		return dmsNotFound("deployment " + deploymentID)
	}
	existing := make([]*bundledeployments.Operation, len(updates))
	for i, u := range updates {
		existing[i], ok = d.Operations[u.op.Name]
		if !ok {
			return dmsNotFound("operation " + u.op.Name)
		}
		if resp, ok := checkOperationUpdate(existing[i], u); !ok {
			return resp
		}
	}

	bodies := make([]map[string]any, len(updates))
	for i, u := range updates {
		d.applyOperationUpdate(deploymentID, versionID, keys[i], existing[i], u)
		body, err := operationBody(existing[i])
		if err != nil {
			return Response{StatusCode: 500, Body: map[string]string{"message": err.Error()}}
		}
		bodies[i] = body
	}
	return Response{Body: map[string]any{"operations": bodies}}
}

// The service's limits on plan entries. It measures an entry as its stored proto; the fake
// measures the JSON it was sent, which the CLI's own budget also counts.
const (
	maxPlanEntriesPerBatch   = 100
	maxPlanEntryPathBytes    = 1024
	maxPlanEntryBytes        = 256 * 1024
	maxVersionPlanEntryBytes = 1024 * 1024
)

// plannedActions are the operations that can have a plan entry: those that update the resource.
var plannedActions = []bundledeployments.OperationActionType{
	bundledeployments.OperationActionTypeOperationActionTypeUpdate,
	bundledeployments.OperationActionTypeOperationActionTypeUpdateWithId,
	bundledeployments.OperationActionTypeOperationActionTypeRecreate,
	bundledeployments.OperationActionTypeOperationActionTypeResize,
	bundledeployments.OperationActionTypeOperationActionTypeBindAndUpdate,
}

var fieldChangeActions = []string{"FIELD_CHANGE_ACTION_UPDATE", "FIELD_CHANGE_ACTION_RECREATE", "FIELD_CHANGE_ACTION_UPDATE_WITH_ID"}

// dmsTargetRecordingOff is the target name a test deploys to for the service to answer
// BatchCreatePlanEntries as it does while recording changes is turned off.
const dmsTargetRecordingOff = "recording_off"

type dmsPlanEntry struct {
	Changes []struct {
		Path          string  `json:"path"`
		Action        string  `json:"action"`
		OldValue      *string `json:"old_value"`
		NewValue      *string `json:"new_value"`
		ValuesOmitted bool    `json:"values_omitted"`
	} `json:"changes"`
	OmittedChangeCount int `json:"omitted_change_count"`
}

// checkPlanEntry applies the service's checks of one entry that need only the request.
func checkPlanEntry(field, resourceKey string, raw json.RawMessage) (Response, bool) {
	if len(raw) > maxPlanEntryBytes {
		return dmsInvalidArgument(fmt.Sprintf("%s.plan_entry: it takes %d bytes, over the %d byte limit; leave out changes and count them in omitted_change_count", field, len(raw), maxPlanEntryBytes)), false
	}
	var entry dmsPlanEntry
	if err := json.Unmarshal(raw, &entry); err != nil {
		return Response{StatusCode: 400, Body: map[string]string{"message": err.Error()}}, false
	}
	if entry.OmittedChangeCount < 0 {
		return dmsInvalidArgument(field + ".plan_entry.omitted_change_count must not be negative"), false
	}
	resourceType, _, _ := strings.Cut(resourceKey, ".")
	secret := resourceType == "secrets" || resourceType == "secret_scopes"
	paths := map[string]bool{}
	for i, change := range entry.Changes {
		changeField := fmt.Sprintf("%s.plan_entry.changes[%d]", field, i)
		hasValue := change.OldValue != nil || change.NewValue != nil
		switch {
		case change.Path == "":
			return dmsInvalidArgument(changeField + ".path is required"), false
		case len(change.Path) > maxPlanEntryPathBytes:
			return dmsInvalidArgument(fmt.Sprintf("%s.path must be at most %d bytes", changeField, maxPlanEntryPathBytes)), false
		case paths[change.Path]:
			return dmsInvalidArgument(changeField + ".path repeats the path of an earlier change"), false
		case !slices.Contains(fieldChangeActions, change.Action):
			return dmsInvalidArgument(changeField + ".action is required and must be a known value"), false
		case secret && hasValue:
			return dmsInvalidArgument(changeField + ": old_value and new_value must be unset for a secret or secret scope"), false
		case change.ValuesOmitted && hasValue:
			return dmsInvalidArgument(changeField + ": old_value and new_value must be unset when values_omitted is true"), false
		}
		paths[change.Path] = true
	}
	return Response{}, true
}

// BatchCreatePlanEntries creates the plan entries of operations of an in-progress version, all
// or none, as the service does.
func (s *FakeWorkspace) BatchCreatePlanEntries(req Request, deploymentID, versionID string) Response {
	var batch struct {
		Parent   string `json:"parent"`
		Requests []struct {
			Parent      string          `json:"parent"`
			PlanEntryID string          `json:"plan_entry_id"`
			PlanEntry   json.RawMessage `json:"plan_entry"`
		} `json:"requests"`
	}
	if err := json.Unmarshal(req.Body, &batch); err != nil {
		return Response{StatusCode: 400, Body: map[string]string{"message": err.Error()}}
	}
	parent := "deployments/" + deploymentID + "/versions/" + versionID
	if batch.Parent != parent {
		return dmsInvalidArgument("parent must name the version of the request path")
	}
	if len(batch.Requests) == 0 || len(batch.Requests) > maxPlanEntriesPerBatch {
		return dmsInvalidArgument(fmt.Sprintf("requests must contain between 1 and %d entries, got %d", maxPlanEntriesPerBatch, len(batch.Requests)))
	}
	batchBytes := 0
	keys := map[string]bool{}
	for i, entry := range batch.Requests {
		field := fmt.Sprintf("requests[%d]", i)
		switch {
		case entry.Parent != batch.Parent:
			return dmsInvalidArgument(field + ".parent must match parent")
		case entry.PlanEntryID == "":
			return dmsInvalidArgument(field + ".plan_entry_id is required")
		case entry.PlanEntry == nil:
			return dmsInvalidArgument(field + ".plan_entry is required")
		case keys[entry.PlanEntryID]:
			return dmsInvalidArgument(field + " repeats the resource of an earlier entry")
		}
		if resp, ok := checkPlanEntry(field, entry.PlanEntryID, entry.PlanEntry); !ok {
			return resp
		}
		keys[entry.PlanEntryID] = true
		batchBytes += len(entry.PlanEntry)
	}

	defer s.LockUnlock()()

	d, ok := s.DmsDeployments[deploymentID]
	if !ok {
		return dmsNotFound("deployment " + deploymentID)
	}
	v, ok := d.Versions[versionID]
	if !ok {
		return dmsNotFound("version " + versionID)
	}
	if v.Status != bundledeployments.VersionStatusVersionStatusInProgress {
		return dmsInvalidArgument("version " + versionID + " is not in progress")
	}
	if d.Deployment.TargetName == dmsTargetRecordingOff {
		return apiError(400, "FAILED_PRECONDITION", "recording changes is turned off")
	}
	for i, entry := range batch.Requests {
		op, ok := d.Operations[parent+"/operations/"+entry.PlanEntryID]
		if !ok || !slices.Contains(plannedActions, op.ActionType) {
			return dmsInvalidArgument(fmt.Sprintf("requests[%d] names no operation of the version that updates the resource", i))
		}
		if _, ok := d.PlanEntries[parent+"/plan-entries/"+entry.PlanEntryID]; ok {
			return apiError(409, "ALREADY_EXISTS", fmt.Sprintf("requests[%d]: the plan entry already exists", i))
		}
	}
	versionBytes := batchBytes
	for name, entry := range d.PlanEntries {
		if strings.HasPrefix(name, parent+"/plan-entries/") {
			versionBytes += len(entry)
		}
	}
	if versionBytes > maxVersionPlanEntryBytes {
		return apiError(429, "RESOURCE_EXHAUSTED", fmt.Sprintf("the plan entries of version %s would take %d bytes, over the %d byte limit; leave out changes and count them in omitted_change_count", versionID, versionBytes, maxVersionPlanEntryBytes))
	}

	if d.PlanEntries == nil {
		d.PlanEntries = map[string]json.RawMessage{}
	}
	entries := make([]json.RawMessage, len(batch.Requests))
	for i, entry := range batch.Requests {
		name := parent + "/plan-entries/" + entry.PlanEntryID
		d.PlanEntries[name] = entry.PlanEntry
		entries[i] = entry.PlanEntry
	}
	return Response{Body: map[string]any{"plan_entries": entries}}
}

func (s *FakeWorkspace) ListResources(deploymentID string) Response {
	defer s.LockUnlock()()

	d, ok := s.DmsDeployments[deploymentID]
	if !ok {
		return dmsNotFound("deployment " + deploymentID)
	}

	// Sort by resource key so the response order is deterministic.
	keys := make([]string, 0, len(d.Resources))
	for key := range d.Resources {
		keys = append(keys, key)
	}
	slices.Sort(keys)

	resources := make([]bundledeployments.Resource, 0, len(keys))
	for _, key := range keys {
		resources = append(resources, d.Resources[key])
	}
	return Response{Body: bundledeployments.ListResourcesResponse{Resources: resources}}
}

func (s *FakeWorkspace) ListOperations(deploymentID, versionID string) Response {
	defer s.LockUnlock()()

	d, ok := s.DmsDeployments[deploymentID]
	if !ok {
		return dmsNotFound("deployment " + deploymentID)
	}

	_, ok = d.Versions[versionID]
	if !ok {
		return dmsNotFound("version " + versionID)
	}

	// Collect operations for this version by filtering the operation name prefix.
	// Operation names are: deployments/{deployment_id}/versions/{version_id}/operations/{resource_key}
	versionPrefix := "deployments/" + deploymentID + "/versions/" + versionID + "/operations/"
	var ops []*bundledeployments.Operation
	for name, op := range d.Operations {
		if strings.HasPrefix(name, versionPrefix) {
			ops = append(ops, op)
		}
	}

	// Sort by resource key so the response order is deterministic.
	slices.SortFunc(ops, func(a, b *bundledeployments.Operation) int {
		return strings.Compare(a.ResourceKey, b.ResourceKey)
	})

	response := bundledeployments.ListOperationsResponse{
		Operations: make([]bundledeployments.Operation, len(ops)),
	}
	for i, op := range ops {
		response.Operations[i] = *op
	}
	return Response{Body: response}
}

// leavesLiveResource reports whether a failed operation of this type leaves a resource behind
// that it still has to describe. A create leaves nothing, and a recreate already deleted.
func leavesLiveResource(action bundledeployments.OperationActionType) bool {
	switch action {
	case bundledeployments.OperationActionTypeOperationActionTypeCreate,
		bundledeployments.OperationActionTypeOperationActionTypeRecreate:
		return false
	default:
		return true
	}
}

// dmsEnrollmentFeatures lists the rollout features the service knows.
var dmsEnrollmentFeatures = []string{"record_history_auto"}

// dmsCheckEnrollments answers "not enrolled" for every known feature and leaves out the rest,
// as the service does. A test that needs an enrolled workspace stubs the route.
func dmsCheckEnrollments(features []string) Response {
	if len(features) == 0 {
		return dmsInvalidArgument("features must not be empty")
	}
	enrollments := map[string]bool{}
	for _, feature := range features {
		if slices.Contains(dmsEnrollmentFeatures, feature) {
			enrollments[feature] = false
		}
	}
	return Response{Body: map[string]any{"enrollments": enrollments}}
}

// dmsNotFound returns the RESOURCE_DOES_NOT_EXIST error shape the DMS API uses,
// which the SDK maps to apierr.ErrNotFound.
func dmsNotFound(what string) Response {
	return apiError(404, "RESOURCE_DOES_NOT_EXIST", what+" does not exist")
}

// dmsInvalidArgument returns the 400 INVALID_PARAMETER_VALUE error the server uses for a
// request that fails validation.
func dmsInvalidArgument(message string) Response {
	return apiError(400, "INVALID_PARAMETER_VALUE", message)
}

// dmsAborted returns the 409 ABORTED error the server uses for the version
// optimistic-concurrency check.
func dmsAborted(message string) Response {
	return apiError(409, "ABORTED", message)
}
