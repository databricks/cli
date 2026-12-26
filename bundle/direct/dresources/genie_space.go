package dresources

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/cli/libs/structs/structaccess"
	"github.com/databricks/cli/libs/structs/structdiff"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/utils"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/service/dashboards"
)

// ResourceGenieSpace mirrors the dashboard resource pattern (see dashboard.go),
// with these intentional divergences:
//   - No Published wrapper: Genie spaces have no publish lifecycle, so
//     PrepareState returns the config directly.
//   - responseToGenieSpaceConfig maps fewer fields: Genie has no LifecycleState /
//     CreateTime / Path / UpdateTime output-only fields to scrub.
//   - No require_etag: the backend bumps the etag when it migrates
//     serialized_space to a newer schema version, so a changed etag is not
//     always a user edit.
//   - DoCreate has expanded missing-parent-path detection: see
//     isMissingGenieParentPathError below.
//
// Permissions follow the standard /permissions/genie/{id} endpoint and are wired
// up via the generic permissions adapter (permissions.go).
type ResourceGenieSpace struct {
	client *databricks.WorkspaceClient

	// lostWrites holds, per space id, the serialized_space of a write sent
	// without an etag that failed with an error the engine retries. It may have
	// landed and moved the etag, so the retry resends it instead of checking.
	lostWrites sync.Map
}

func (*ResourceGenieSpace) New(client *databricks.WorkspaceClient) *ResourceGenieSpace {
	return &ResourceGenieSpace{client: client, lostWrites: sync.Map{}}
}

func (*ResourceGenieSpace) PrepareState(input *resources.GenieSpace) *resources.GenieSpaceConfig {
	return &input.GenieSpaceConfig
}

func (r *ResourceGenieSpace) DoRead(ctx context.Context, id string) (*resources.GenieSpaceConfig, error) {
	space, err := r.client.Genie.GetSpace(ctx, dashboards.GenieGetSpaceRequest{
		SpaceId:                id,
		IncludeSerializedSpace: true, // otherwise etag isn't returned
		ForceSendFields:        nil,
	})
	if err != nil {
		return nil, err
	}
	return responseToGenieSpaceConfig(space, space.SerializedSpace), nil
}

// prepareGenieSpaceRequest returns the serialized_space body to send to the API.
// ConfigureGenieSpaceSerializedSpace normalizes serialized_space to a JSON string
// (read from file_path, or marshaled from inline YAML) before the deploy engine
// runs, so the value is always a string or unset by this point.
func prepareGenieSpaceRequest(config *resources.GenieSpaceConfig) (string, error) {
	switch v := config.SerializedSpace.(type) {
	case nil:
		return "", nil
	case string:
		return v, nil
	default:
		return "", fmt.Errorf("internal error: serialized_space should have been normalized to a string, got %T", v)
	}
}

func responseToGenieSpaceConfig(space *dashboards.GenieSpace, serializedSpace string) *resources.GenieSpaceConfig {
	// SerializedSpace is excluded so it is never force-sent as an empty value; it is always
	// populated from the bundle config on write. Done here (rather than in a RemapState) so
	// every remote-producing path (DoRead/DoCreate/DoUpdate) yields the same force-send set.
	forceSendFields := utils.FilterFields[resources.GenieSpaceConfig](space.ForceSendFields, "SerializedSpace")

	return &resources.GenieSpaceConfig{
		Description:     space.Description,
		Etag:            space.Etag,
		Title:           space.Title,
		WarehouseId:     space.WarehouseId,
		ParentPath:      ensureWorkspacePrefix(space.ParentPath),
		SerializedSpace: serializedSpace,

		ForceSendFields: forceSendFields,
	}
}

// isMissingGenieParentPathError reports whether the given Create error means
// "the parent workspace folder does not exist", so DoCreate can mkdir and retry.
//
// Dashboard handles the equivalent condition with a plain apierr.IsMissing
// check (see ResourceDashboard.DoCreate). Genie cannot, because it surfaces
// the same condition in two different shapes depending on the workspace's
// backend version:
//
//  1. Standard missing-resource error: HTTP 404, ErrorCode RESOURCE_DOES_NOT_EXIST.
//     Caught by apierr.IsMissing. Observed on workspaces running the newer
//     Genie service implementation.
//  2. HTTP 400 with ErrorCode INVALID_PARAMETER_VALUE and a message of the
//     form "Tree node with path '<path>' does not exist". Observed on
//     workspaces still backed by the legacy implementation during integration
//     testing in early 2026 (aws-prod-ucws and azure-prod-ucws clusters at
//     the time). The string match is intentional: there is no distinct error
//     code to key on.
//
// Both forms unambiguously mean "create the parent and retry once".
func isMissingGenieParentPathError(err error) bool {
	if apierr.IsMissing(err) {
		return true
	}

	apiErr, ok := errors.AsType[*apierr.APIError](err)
	if !ok {
		return false
	}

	return apiErr.StatusCode == http.StatusBadRequest &&
		apiErr.ErrorCode == "INVALID_PARAMETER_VALUE" &&
		strings.Contains(apiErr.Message, "Tree node with path") &&
		strings.Contains(apiErr.Message, "does not exist")
}

func (r *ResourceGenieSpace) DoCreate(ctx context.Context, config *resources.GenieSpaceConfig) (string, *resources.GenieSpaceConfig, error) {
	serializedSpace, err := prepareGenieSpaceRequest(config)
	if err != nil {
		return "", nil, err
	}

	req := dashboards.GenieCreateSpaceRequest{
		Description:     config.Description,
		Title:           config.Title,
		WarehouseId:     config.WarehouseId,
		ParentPath:      config.ParentPath,
		SerializedSpace: serializedSpace,

		ForceSendFields: utils.FilterFields[dashboards.GenieCreateSpaceRequest](config.ForceSendFields),
	}

	createResp, err := r.client.Genie.CreateSpace(ctx, req)

	// Retry once after creating the parent directory when the workspace folder
	// is missing. Genie can surface this either as a standard missing-resource
	// error or as INVALID_PARAMETER_VALUE with a "Tree node ... does not exist"
	// message depending on the backend.
	if err != nil && isMissingGenieParentPathError(err) {
		err = r.client.Workspace.MkdirsByPath(ctx, config.ParentPath)
		if err != nil {
			return "", nil, fmt.Errorf("failed to create parent directory: %w", err)
		}
		createResp, err = r.client.Genie.CreateSpace(ctx, req)
	}
	if err != nil {
		return "", nil, err
	}

	// Persist the etag in state. The deploy framework saves `config` (the input
	// to DoCreate) as the state record, so mutating it here is what gets the
	// backend-returned etag onto disk for the next plan's drift check.
	// Matches the dashboard pattern (dashboard.go DoCreate).
	config.Etag = createResp.Etag

	return createResp.SpaceId, responseToGenieSpaceConfig(createResp, serializedSpace), nil
}

// description is force-sent on update so that clearing it in config clears it on the space.
// Without this the omitempty field is dropped from the request and the old value drifts back on
// every plan. Verified against a real workspace: UpdateSpace accepts {"description": ""} as a clear.
var genieSpaceForceSend = []string{"Description"}

// DoUpdate always sends serialized_space so the deploy converges the space to
// the bundle config, with the etag the plan read: an edit made after planning
// fails the update instead of being overwritten, and a fresh plan reads an etag
// a schema migration bumped. The API accepts an etag only with serialized_space,
// and compares it only when serialized_space is at the current export version.
func (r *ResourceGenieSpace) DoUpdate(ctx context.Context, id string, config *resources.GenieSpaceConfig, entry *PlanEntry) (*resources.GenieSpaceConfig, error) {
	serializedSpace, err := prepareGenieSpaceRequest(config)
	if err != nil {
		return nil, err
	}

	plannedSerializedSpace := remoteGenieSerializedSpace(entry.RemoteState)
	var plannedEtag, requestEtag string
	if serializedSpace != "" {
		plannedEtag, err = RemoteEtag(entry.RemoteState)
		if err != nil {
			return nil, fmt.Errorf("cannot update Genie space without a planned etag: %w", err)
		}
		// The API cannot compare an etag sent with an older serialized_space, so
		// for one a read just before the write compares it instead.
		if genieEtagComparable(serializedSpace, plannedSerializedSpace) {
			requestEtag = plannedEtag
		} else if lost, ok := r.lostWrites.LoadAndDelete(id); ok && lost == serializedSpace {
			// The backend migrates such a file on write, so a read cannot tell
			// that write from an edit. Resend it, as the SDK retry does.
		} else if err := r.checkGenieSpaceEtag(ctx, id, plannedEtag); err != nil {
			return nil, err
		}
	}

	updateResp, err := r.client.Genie.UpdateSpace(ctx, dashboards.GenieUpdateSpaceRequest{
		SpaceId:         id,
		Description:     config.Description,
		Title:           config.Title,
		WarehouseId:     config.WarehouseId,
		ParentPath:      config.ParentPath,
		SerializedSpace: serializedSpace,
		Etag:            requestEtag,

		ForceSendFields: utils.FilterFields[dashboards.GenieUpdateSpaceRequest](append(slices.Clone(genieSpaceForceSend), config.ForceSendFields...)),
	})
	if err != nil {
		if requestEtag == "" {
			if serializedSpace != "" && retry.IsTransient(ctx, err) {
				r.lostWrites.Store(id, serializedSpace)
			}
			return nil, err
		}
		var recovered bool
		updateResp, recovered = recoverEtagWrite(ctx, requestEtag, err, func(ctx context.Context) (*dashboards.GenieSpace, error) {
			return r.readGenieSpace(ctx, id)
		}, func(remote *dashboards.GenieSpace) bool {
			return genieSpaceUpdateMatches(remote, config, serializedSpace)
		}, func(remote *dashboards.GenieSpace) bool {
			// The etag covers only serialized_space, so the metadata written with it
			// may show up in a later read. The written serialized_space shows the
			// write landed only if the plan read a different one.
			return !genieSerializedSpaceMatches(plannedSerializedSpace, serializedSpace) &&
				genieSerializedSpaceMatches(remote.SerializedSpace, serializedSpace)
		})
		if !recovered {
			return nil, etagUpdateError(err)
		}
	}

	// Persist the new etag in state (see DoCreate for the rationale). Record the
	// body we sent, mirroring DoCreate, so config-side and state-side match.
	config.Etag = updateResp.Etag

	return responseToGenieSpaceConfig(updateResp, serializedSpace), nil
}

func (r *ResourceGenieSpace) readGenieSpace(ctx context.Context, id string) (*dashboards.GenieSpace, error) {
	return r.client.Genie.GetSpace(ctx, dashboards.GenieGetSpaceRequest{
		SpaceId:                id,
		IncludeSerializedSpace: true,
		ForceSendFields:        nil,
	})
}

// checkGenieSpaceEtag fails when the space's etag is no longer the plan's. An
// edit made between this read and the write is not detected.
func (r *ResourceGenieSpace) checkGenieSpaceEtag(ctx context.Context, id, plannedEtag string) error {
	remote, err := r.readGenieSpace(ctx, id)
	if err != nil {
		return err
	}
	if remote.Etag != plannedEtag {
		return fmt.Errorf("the Genie space changed after the plan (etag %q, the plan read %q); inspect the remote resource and run 'bundle plan' to create a fresh plan before deploying again", remote.Etag, plannedEtag)
	}
	return nil
}

func genieSpaceUpdateMatches(remote *dashboards.GenieSpace, desired *resources.GenieSpaceConfig, serializedSpace string) bool {
	return remote.Title == desired.Title &&
		remote.Description == desired.Description &&
		remote.WarehouseId == desired.WarehouseId &&
		ensureWorkspacePrefix(remote.ParentPath) == ensureWorkspacePrefix(desired.ParentPath) &&
		genieSerializedSpaceMatches(remote.SerializedSpace, serializedSpace)
}

// genieSerializedSpaceMatches compares the JSON values. A backend schema
// migration rewrites the content, so a migrated space does not match and
// recovery fails closed.
func genieSerializedSpaceMatches(remote, desired string) bool {
	remoteContent, ok := decodeDashboardContent(remote)
	if !ok {
		return false
	}
	desiredContent, ok := decodeDashboardContent(desired)
	if !ok {
		return false
	}
	dropEmptyGenieSections(remoteContent)
	dropEmptyGenieSections(desiredContent)
	return structdiff.IsEqual(desiredContent, remoteContent)
}

// dropEmptyGenieSections removes the optional sections that the export leaves
// out when they are empty, as the API does when it compares serialized_space.
func dropEmptyGenieSections(content map[string]any) {
	for _, section := range []string{"config", "data_sources", "instructions"} {
		if isEmptyJSONValue(content[section]) {
			delete(content, section)
		}
	}
}

func isEmptyJSONValue(value any) bool {
	switch v := value.(type) {
	case nil:
		return true
	case []any:
		return len(v) == 0
	case map[string]any:
		for _, item := range v {
			if !isEmptyJSONValue(item) {
				return false
			}
		}
		return true
	default:
		return false
	}
}

func remoteGenieSerializedSpace(remoteState any) string {
	value, err := structaccess.GetByString(remoteState, "serialized_space")
	if err != nil {
		return ""
	}
	serializedSpace, _ := value.(string)
	return serializedSpace
}

// genieEtagComparable reports whether the API compares an etag sent with
// desired. It rejects any etag sent with a serialized_space older than its last
// non-cosmetic export format change, and the plan reads serialized_space at the
// current version. So a file the backend migrates on write is updated without
// an etag.
func genieEtagComparable(desired, planned string) bool {
	desiredVersion, ok := genieExportVersion(desired)
	if !ok {
		return false
	}
	plannedVersion, ok := genieExportVersion(planned)
	return ok && desiredVersion >= plannedVersion
}

// genieExportVersion reads the export version of serialized_space. The API
// reads a missing version as 1.
func genieExportVersion(serializedSpace string) (int, bool) {
	var space struct {
		Version *int `json:"version"`
	}
	if err := json.Unmarshal([]byte(serializedSpace), &space); err != nil {
		return 0, false
	}
	if space.Version == nil {
		return 1, true
	}
	return *space.Version, true
}

// OverrideChangeDesc handles the etag field. The user never sets it directly;
// we compare the stored etag against the remote one and Skip if they match.
// This mirrors ResourceDashboard.OverrideChangeDesc.
func (r *ResourceGenieSpace) OverrideChangeDesc(_ context.Context, path *structpath.PathNode, change *ChangeDesc, _ *resources.GenieSpaceConfig) error {
	switch path.String() {
	case "etag":
		// change.New is always nil for etag because it's not present in the
		// user-authored config. Compare stored etag with remote one to decide
		// whether anything changed out-of-band since the last deploy.
		if change.Old == change.Remote {
			change.Action = deployplan.Skip
		} else {
			change.Action = deployplan.Update
		}
	}
	return nil
}

func (r *ResourceGenieSpace) DoDelete(ctx context.Context, id string, _ *resources.GenieSpaceConfig) error {
	return r.client.Genie.TrashSpace(ctx, dashboards.GenieTrashSpaceRequest{
		SpaceId: id,
	})
}
