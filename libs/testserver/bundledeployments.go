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

// maxVersionsPerDeployment mirrors the service's default cap on the versions of one deployment.
const maxVersionsPerDeployment = 250

// maxStateBytes is the service's limit on one operation's state before compression. Its limit on
// the compressed state (64 KiB of zstd) is not modeled.
const maxStateBytes = 1024 * 1024

// The service's page sizes for ListResources and ListOperations: the default when the request
// names none, and the most it returns.
const (
	dmsDefaultPageSize = 20
	dmsMaxPageSize     = 100
)

// operationStatusPending is what CreateVersion leaves on a staged operation. Declared here
// because the SDK enum is generated from the OpenAPI spec, which trails the service proto.
const operationStatusPending bundledeployments.OperationStatus = "OPERATION_STATUS_PENDING"

// dmsLeaseDuration is how long an in-progress version holds the deployment after it was created,
// its last heartbeat or its last operation write. While it holds, CreateVersion is rejected; once it
// lapses the version reads as interrupted and the next CreateVersion closes it as LEASE_EXPIRED.
// FakeWorkspace.DmsLeaseDuration overrides it.
const dmsLeaseDuration = 2 * time.Minute

// Statuses the service reads an in-progress version and its deployment as once the lease lapsed.
// Declared here because the SDK enums trail the service proto.
const (
	versionStatusInterrupted    bundledeployments.VersionStatus    = "VERSION_STATUS_INTERRUPTED"
	deploymentStatusInterrupted bundledeployments.DeploymentStatus = "DEPLOYMENT_STATUS_INTERRUPTED"
)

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

// DmsCrashPoint names a point in a DMS handler where the real service can stop with part of the
// request's writes applied, or all of them with the response lost. The service runs each RPC as one
// storage transaction, except CreateDeployment, which writes the workspace node and then the
// record with no transaction around both. So the points are the commit of each RPC's transaction,
// and for CreateDeployment also the point between the node and the record.
type DmsCrashPoint string

const (
	// DmsCrashCreateDeploymentNode: the deployment's workspace node exists, its record does not.
	// A retried create finds the node and finishes the create in place.
	DmsCrashCreateDeploymentNode DmsCrashPoint = "CreateDeployment/node"
	// The points after each RPC's transaction committed: the client sees a 500 for a change the
	// service made.
	DmsCrashCreateDeploymentCommit DmsCrashPoint = "CreateDeployment/commit"
	DmsCrashUpdateDeploymentCommit DmsCrashPoint = "UpdateDeployment/commit"
	DmsCrashDeleteDeploymentCommit DmsCrashPoint = "DeleteDeployment/commit"
	DmsCrashCreateVersionCommit    DmsCrashPoint = "CreateVersion/commit"
	DmsCrashCompleteVersionCommit  DmsCrashPoint = "CompleteVersion/commit"
	DmsCrashHeartbeatCommit        DmsCrashPoint = "Heartbeat/commit"
	DmsCrashUpdateOperationsCommit DmsCrashPoint = "UpdateOperations/commit"
)

// dmsCrashed reports whether the test makes the service die at point, with the 500 it answers.
func (s *FakeWorkspace) dmsCrashed(point DmsCrashPoint) (Response, bool) {
	if s.DmsCrash == nil || !s.DmsCrash(point) {
		return Response{}, false
	}
	return apiError(500, "INTERNAL_ERROR", "injected service crash at "+string(point)), true
}

func (s *FakeWorkspace) dmsLease() time.Duration {
	if s.DmsLeaseDuration > 0 {
		return s.DmsLeaseDuration
	}
	return dmsLeaseDuration
}

// leaseLive reports whether version is in progress and its lease has not lapsed.
func (s *FakeWorkspace) leaseLive(d *DmsDeployment, versionID string) bool {
	v, ok := d.Versions[versionID]
	if !ok || v.Status != bundledeployments.VersionStatusVersionStatusInProgress {
		return false
	}
	return d.LeaseRenewed[versionID]+int64(s.dmsLease()) > s.nowNano()
}

// ExpireDmsLeases makes the lease of every in-progress version lapse now, as if its client paused
// past the lease duration: the versions read as interrupted, and the next CreateVersion closes
// them. Leases taken afterwards last as usual.
func (s *FakeWorkspace) ExpireDmsLeases() {
	defer s.LockUnlock()()
	lapsed := s.nowNano() - int64(s.dmsLease()) - 1
	for _, d := range s.DmsDeployments {
		for versionID := range d.LeaseRenewed {
			d.LeaseRenewed[versionID] = min(d.LeaseRenewed[versionID], lapsed)
		}
	}
}

// DmsOpenVersions lists the versions that are in progress with a live lease, which hold their
// deployment, as "<deployment id>/<version id>", sorted. A trashed deployment holds nothing.
func (s *FakeWorkspace) DmsOpenVersions() []string {
	defer s.LockUnlock()()
	var out []string
	for id, d := range s.DmsDeployments {
		if s.dmsTrashed(id, d) {
			continue
		}
		for versionID := range d.Versions {
			if s.leaseLive(d, versionID) {
				out = append(out, id+"/"+versionID)
			}
		}
	}
	slices.Sort(out)
	return out
}

// DmsLiveResourceIDs lists the ids of the resources that the deployments not in Trash record,
// for the resource keys match accepts.
func (s *FakeWorkspace) DmsLiveResourceIDs(match func(resourceKey string) bool) []string {
	defer s.LockUnlock()()
	var out []string
	for id, d := range s.DmsDeployments {
		if s.dmsTrashed(id, d) {
			continue
		}
		for key, r := range d.Resources {
			if match(key) {
				out = append(out, r.ResourceId)
			}
		}
	}
	slices.Sort(out)
	return out
}

// renewLease moves the version's lease to now, never back.
func (s *FakeWorkspace) renewLease(d *DmsDeployment, versionID string) {
	if d.LeaseRenewed == nil {
		d.LeaseRenewed = map[string]int64{}
	}
	d.LeaseRenewed[versionID] = max(d.LeaseRenewed[versionID], s.nowNano())
}

// dmsTrashed reports whether the deployment's workspace node is in Trash: moved there by
// DeleteDeployment, or with its folder by a workspace delete, as destroy deletes the bundle's
// root. The service reads the deployment's status from the node, so both read as DELETED.
func (s *FakeWorkspace) dmsTrashed(deploymentID string, d *DmsDeployment) bool {
	if d.Trashed {
		return true
	}
	nodePath, ok := s.DmsDeploymentNodes[deploymentID]
	if !ok {
		return false
	}
	// A deploy after the delete makes a new node at the same path, for a new deployment.
	node, exists := s.files[nodePath]
	return !exists || strconv.FormatInt(node.Info.ObjectId, 10) != deploymentID
}

// dmsWritable returns the deployment a write may change. The service checks that the deployment's
// node is active before every write, so a trashed deployment is not found for writes, though its
// records stay readable.
func (s *FakeWorkspace) dmsWritable(deploymentID string) (*DmsDeployment, Response, bool) {
	d, ok := s.DmsDeployments[deploymentID]
	if !ok || s.dmsTrashed(deploymentID, d) {
		return nil, dmsNotFound("deployment " + deploymentID), false
	}
	return d, Response{}, true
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
	// lastSuccessfulVersionID is the highest version completed successfully.
	// The read path treats a non-empty value as "DMS owns the state";
	// the SDK Deployment struct does not yet carry this field.
	LastSuccessfulVersionID string
	// LeaseRenewed is when each in-progress version last renewed its lease (UnixNano): its
	// creation, heartbeat or operation write. Not returned by the API.
	LeaseRenewed map[string]int64
	// Trashed is set by DeleteDeployment, which trashes the deployment's node and keeps its
	// records: they stay readable, and every write is rejected as not found.
	Trashed bool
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
		if resp, crashed := s.dmsCrashed(DmsCrashCreateDeploymentNode); crashed {
			s.DmsDeploymentNodes[strconv.FormatInt(objectID, 10)] = nodePath
			return resp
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
		Deployment:   dep,
		Versions:     map[string]*bundledeployments.Version{},
		Resources:    map[string]bundledeployments.Resource{},
		Operations:   map[string]*bundledeployments.Operation{},
		LeaseRenewed: map[string]int64{},
	}
	if resp, crashed := s.dmsCrashed(DmsCrashCreateDeploymentCommit); crashed {
		return resp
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
	// The stored status stays IN_PROGRESS while the last version is open; the service reads it as
	// INTERRUPTED once that version's lease lapsed, and a trashed deployment as DELETED.
	switch {
	case s.dmsTrashed(deploymentID, d):
		body["status"] = bundledeployments.DeploymentStatusDeploymentStatusDeleted
	case d.Deployment.Status == bundledeployments.DeploymentStatusDeploymentStatusInProgress && !s.leaseLive(d, d.Deployment.LastVersionId):
		body["status"] = deploymentStatusInterrupted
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

	d, resp, ok := s.dmsWritable(deploymentID)
	if !ok {
		return resp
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
	if resp, crashed := s.dmsCrashed(DmsCrashUpdateDeploymentCommit); crashed {
		return resp
	}

	body, err := deploymentBody(d)
	if err != nil {
		return Response{StatusCode: 500, Body: map[string]string{"message": err.Error()}}
	}
	return Response{Body: body}
}

func (s *FakeWorkspace) DeleteDeployment(deploymentID string) Response {
	defer s.LockUnlock()()

	d, ok := s.DmsDeployments[deploymentID]
	nodePath, hasNode := s.DmsDeploymentNodes[deploymentID]
	if !ok && !hasNode {
		return dmsNotFound("deployment " + deploymentID)
	}
	// The service trashes the deployment's workspace node and nothing else: there is no lease
	// check, and the records stay readable until a purge. A deployment already in Trash is
	// rejected, so a retried delete whose first attempt was applied gets this error.
	if ok && s.dmsTrashed(deploymentID, d) {
		return dmsInvalidArgument("deployment " + deploymentID + " is already deleted")
	}
	// Trash moves the node out of the folder, so a get-status on its path no longer finds it and
	// a new CreateDeployment there makes a new node.
	if hasNode {
		delete(s.files, nodePath)
	}
	if ok {
		d.Trashed = true
	} else {
		// A node whose create died before the record has nothing to keep.
		delete(s.DmsDeploymentNodes, deploymentID)
	}
	if resp, crashed := s.dmsCrashed(DmsCrashDeleteDeploymentCommit); crashed {
		return resp
	}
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

	// The handler checks the staged operations before it reaches storage.
	// A version records its whole operation set up front; there is no API to add one later.
	// The service reports a hard cap as FAILED_PRECONDITION, a 400 the client doesn't retry.
	if len(staged.Operations) > maxOperationsPerVersion {
		return apiError(400, "BAD_REQUEST",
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
	next, err := strconv.ParseInt(versionID, 10, 64)
	if err != nil || next < 1 {
		return dmsInvalidArgument("version_id must be a positive integer, got " + versionID)
	}

	defer s.LockUnlock()()

	d, resp, ok := s.dmsWritable(deploymentID)
	if !ok {
		return resp
	}

	// The rest is one transaction in the service, in this order. previous_version_id must name the
	// deployment's most recent version, which is how a concurrent deploy that created one since this
	// client read the deployment is detected; version_id must be greater than it.
	if d.Deployment.LastVersionId != "" {
		last, _ := strconv.ParseInt(d.Deployment.LastVersionId, 10, 64)
		if version.PreviousVersionId != d.Deployment.LastVersionId {
			return dmsInvalidArgument(fmt.Sprintf("previous_version_id is outdated; the deployment's most recent version is %d. Retry with previous_version_id %d.", last, last))
		}
		if next <= last {
			return dmsInvalidArgument(fmt.Sprintf("version_id must be greater than the deployment's most recent version %d, got: %d", last, next))
		}
	} else if version.PreviousVersionId != "" {
		return dmsInvalidArgument("previous_version_id is " + version.PreviousVersionId + ", but this deployment has no versions yet. Omit previous_version_id when creating the first version.")
	}

	if len(d.Versions) >= maxVersionsPerDeployment {
		return apiError(400, "BAD_REQUEST", fmt.Sprintf("deployment %s has reached the maximum of %d versions; create a new deployment or contact support to increase the limit", deploymentID, maxVersionsPerDeployment))
	}

	// The deployment lock: an in-progress last version whose lease holds rejects the create. One
	// whose lease lapsed is closed as LEASE_EXPIRED in the same transaction.
	if last, ok := d.Versions[d.Deployment.LastVersionId]; ok && last.Status == bundledeployments.VersionStatusVersionStatusInProgress {
		if s.leaseLive(d, d.Deployment.LastVersionId) {
			expires := time.Unix(0, d.LeaseRenewed[d.Deployment.LastVersionId]+int64(s.dmsLease())).UTC()
			return dmsInvalidArgument(fmt.Sprintf("deployment %s is locked by version %s (lock expires at %s)", deploymentID, d.Deployment.LastVersionId, expires.Format(time.RFC3339Nano)))
		}
		last.Status = bundledeployments.VersionStatusVersionStatusCompleted
		last.CompletionReason = bundledeployments.VersionCompleteVersionCompleteLeaseExpired
		last.CompleteTime = sdktime.New(time.Unix(0, s.nowNano()).UTC())
		delete(d.LeaseRenewed, d.Deployment.LastVersionId)
	}

	d.Deployment.LastVersionId = versionID
	version.Name = "deployments/" + deploymentID + "/versions/" + versionID
	version.VersionId = versionID
	version.Status = bundledeployments.VersionStatusVersionStatusInProgress
	version.CreateTime = sdktime.New(time.Unix(0, s.nowNano()).UTC())
	d.Versions[versionID] = &version
	d.Deployment.Status = bundledeployments.DeploymentStatusDeploymentStatusInProgress
	// Creation is the version's first write, so its lease starts now.
	s.renewLease(d, versionID)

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

	if resp, crashed := s.dmsCrashed(DmsCrashCreateVersionCommit); crashed {
		return resp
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
	// A stored IN_PROGRESS version whose lease lapsed reads as INTERRUPTED.
	if version.Status == bundledeployments.VersionStatusVersionStatusInProgress && !s.leaseLive(d, versionID) {
		version.Status = versionStatusInterrupted
	}
	return Response{Body: version}
}

func (s *FakeWorkspace) CompleteVersion(req Request, deploymentID, versionID string) Response {
	var completeReq bundledeployments.CompleteVersionRequest
	if err := json.Unmarshal(req.Body, &completeReq); err != nil {
		return Response{StatusCode: 400, Body: map[string]string{"message": err.Error()}}
	}

	defer s.LockUnlock()()

	d, resp, ok := s.dmsWritable(deploymentID)
	if !ok {
		return resp
	}
	v, ok := d.Versions[versionID]
	if !ok {
		return dmsNotFound("version " + versionID)
	}

	// A closed version can't be completed again, except with the reason it was closed with, which
	// answers OK without a write: the retry of a completion whose response was lost. A version
	// closed as LEASE_EXPIRED by the next CreateVersion rejects the late completion of its client.
	if v.Status != bundledeployments.VersionStatusVersionStatusInProgress {
		if v.CompletionReason == completeReq.CompletionReason {
			return Response{Body: *v}
		}
		return dmsInvalidArgument(fmt.Sprintf("version %s for deployment %s is already completed with reason %s; cannot re-complete with reason %s",
			versionID, deploymentID, v.CompletionReason, completeReq.CompletionReason))
	}

	v.Status = bundledeployments.VersionStatusVersionStatusCompleted
	v.CompletionReason = completeReq.CompletionReason
	v.CompleteTime = sdktime.New(time.Unix(0, s.nowNano()).UTC())
	delete(d.LeaseRenewed, versionID)
	if completeReq.CompletionReason == bundledeployments.VersionCompleteVersionCompleteSuccess {
		d.LastSuccessfulVersionID = versionID
		d.Deployment.Status = bundledeployments.DeploymentStatusDeploymentStatusActive
	} else {
		d.Deployment.Status = bundledeployments.DeploymentStatusDeploymentStatusFailed
	}
	if resp, crashed := s.dmsCrashed(DmsCrashCompleteVersionCommit); crashed {
		return resp
	}
	return Response{Body: *v}
}

// Heartbeat renews the lease of an in-progress version.
func (s *FakeWorkspace) Heartbeat(deploymentID, versionID string) Response {
	defer s.LockUnlock()()

	d, resp, ok := s.dmsWritable(deploymentID)
	if !ok {
		return resp
	}
	v, ok := d.Versions[versionID]
	if !ok {
		return dmsNotFound("version " + versionID)
	}
	if v.Status != bundledeployments.VersionStatusVersionStatusInProgress {
		return dmsInvalidArgument("version " + versionID + " for deployment " + deploymentID + " is no longer in progress; heartbeat rejected")
	}
	s.renewLease(d, versionID)
	if resp, crashed := s.dmsCrashed(DmsCrashHeartbeatCommit); crashed {
		return resp
	}
	expires := time.Unix(0, d.LeaseRenewed[versionID]+int64(s.dmsLease())).UTC()
	return Response{Body: map[string]any{"expire_time": expires.Format(time.RFC3339Nano)}}
}

// checkVersionWritable rejects an operation write to a version that is not in progress. A version
// whose lease lapsed but that no CreateVersion closed yet is still in progress and takes writes.
func checkVersionWritable(d *DmsDeployment, deploymentID, versionID string) (Response, bool) {
	v, ok := d.Versions[versionID]
	if !ok {
		return dmsNotFound("version " + versionID + " for deployment " + deploymentID), false
	}
	if v.Status != bundledeployments.VersionStatusVersionStatusInProgress {
		return dmsInvalidArgument("parent version " + versionID + " is not in progress"), false
	}
	return Response{}, true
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

	if len(op.State) > maxStateBytes {
		return dmsOperationUpdate{}, dmsInvalidArgument(fmt.Sprintf("state exceeds the %d byte limit before compression", maxStateBytes)), false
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

	d, resp, ok := s.dmsWritable(deploymentID)
	if !ok {
		return resp
	}
	if resp, ok := checkVersionWritable(d, deploymentID, versionID); !ok {
		return resp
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
	// A successful write renews the version's lease, so the CLI heartbeats only while idle.
	s.renewLease(d, versionID)
	if resp, crashed := s.dmsCrashed(DmsCrashUpdateOperationsCommit); crashed {
		return resp
	}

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

	d, resp, ok := s.dmsWritable(deploymentID)
	if !ok {
		return resp
	}
	if resp, ok := checkVersionWritable(d, deploymentID, versionID); !ok {
		return resp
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
	s.renewLease(d, versionID)
	if resp, crashed := s.dmsCrashed(DmsCrashUpdateOperationsCommit); crashed {
		return resp
	}
	return Response{Body: map[string]any{"operations": bodies}}
}

// dmsPage returns the page of keys, sorted, that follows the page token: the key the previous
// page ended at. A key-ordered cursor, as the service's, skips nothing and repeats nothing that
// stays put between pages, while a write between pages shows on the pages not read yet.
func dmsPage(keys []string, req Request) (page []string, nextToken string, resp Response, ok bool) {
	pageSize := dmsDefaultPageSize
	if raw := req.URL.Query().Get("page_size"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 {
			return nil, "", dmsInvalidArgument("page_size must be a non-negative integer, got " + raw), false
		}
		if n > 0 {
			pageSize = min(n, dmsMaxPageSize)
		}
	}
	slices.Sort(keys)
	token := req.URL.Query().Get("page_token")
	start := 0
	if token != "" {
		start, _ = slices.BinarySearch(keys, token)
		if start < len(keys) && keys[start] == token {
			start++
		}
	}
	end := min(start+pageSize, len(keys))
	page = keys[start:end]
	if end < len(keys) {
		nextToken = page[len(page)-1]
	}
	return page, nextToken, Response{}, true
}

func (s *FakeWorkspace) ListResources(req Request, deploymentID string) Response {
	defer s.LockUnlock()()

	d, ok := s.DmsDeployments[deploymentID]
	if !ok {
		return dmsNotFound("deployment " + deploymentID)
	}

	keys := make([]string, 0, len(d.Resources))
	for key := range d.Resources {
		keys = append(keys, key)
	}
	page, next, resp, ok := dmsPage(keys, req)
	if !ok {
		return resp
	}

	resources := make([]bundledeployments.Resource, 0, len(page))
	for _, key := range page {
		resources = append(resources, d.Resources[key])
	}
	return Response{Body: bundledeployments.ListResourcesResponse{Resources: resources, NextPageToken: next}}
}

func (s *FakeWorkspace) ListOperations(req Request, deploymentID, versionID string) Response {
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
	byKey := map[string]*bundledeployments.Operation{}
	for name, op := range d.Operations {
		if strings.HasPrefix(name, versionPrefix) {
			byKey[op.ResourceKey] = op
		}
	}
	keys := make([]string, 0, len(byKey))
	for key := range byKey {
		keys = append(keys, key)
	}
	page, next, resp, ok := dmsPage(keys, req)
	if !ok {
		return resp
	}

	response := bundledeployments.ListOperationsResponse{
		Operations:    make([]bundledeployments.Operation, len(page)),
		NextPageToken: next,
	}
	for i, key := range page {
		response.Operations[i] = *byKey[key]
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
