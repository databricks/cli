package dresources

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/cli/libs/structs/structdiff"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/utils"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/marshal"
	"github.com/databricks/databricks-sdk-go/service/dashboards"
	"github.com/databricks/databricks-sdk-go/service/workspace"
	"golang.org/x/sync/errgroup"
)

// Terraform implementation reference: https://github.com/databricks/terraform-provider-databricks/blob/main/dashboards/resource_dashboard.go
type ResourceDashboard struct {
	client *databricks.WorkspaceClient
}

type DashboardState struct {
	resources.DashboardConfig
	// Published reports whether the current draft content is published. DoRead sets it
	// to true only when GetPublished succeeds AND the published revision is at least as
	// new as the draft (revision_create_time >= update_time). A draft update without a
	// republish leaves the previously-published content in place, but the API keeps
	// returning it from GetPublished, so a naive "does GetPublished succeed" cannot
	// detect stale content; the timestamp comparison can.
	//
	// The desired value (PrepareState) is always true, so when the published content is
	// stale, remote Published=false differs from desired and the planner runs DoUpdate,
	// which republishes.
	Published bool `json:"published"`
}

// We need these dummy methiods otherwise custom marshaler from DashboardConfig takes over and ignores Published field
func (s *DashboardState) UnmarshalJSON(b []byte) error {
	return marshal.Unmarshal(b, s)
}

func (s DashboardState) MarshalJSON() ([]byte, error) {
	return marshal.Marshal(s)
}

// ensureWorkspacePrefix adds the /Workspace prefix to the parent path if it's not already present.
// The backend removes this prefix from parent path, and thus it needs to be added back
// to match the local configuration. The default parent_path (i.e. ${workspace.resource_path})
// includes the /Workspace prefix, that's why we need to add it back here.
//
// If in the future `parent_path` from GET includes the /Workspace prefix, this logic
// will still be correct because creating "/Workspace/Workspace" is not allowed.
func ensureWorkspacePrefix(parentPath string) string {
	if parentPath == "/Workspace" || strings.HasPrefix(parentPath, "/Workspace/") {
		return parentPath
	}
	return path.Join("/Workspace", parentPath)
}

func (*ResourceDashboard) New(client *databricks.WorkspaceClient) *ResourceDashboard {
	return &ResourceDashboard{client: client}
}

func (*ResourceDashboard) PrepareState(input *resources.Dashboard) *DashboardState {
	return &DashboardState{
		DashboardConfig: input.DashboardConfig,
		Published:       true,
	}
}

func (resource *ResourceDashboard) DoReadEtag(ctx context.Context, id string) (string, error) {
	dashboard, err := resource.client.Lakeview.Get(ctx, dashboards.GetDashboardRequest{DashboardId: id})
	if err != nil {
		return "", err
	}
	if dashboard.LifecycleState == dashboards.LifecycleStateTrashed {
		return "", apierr.ErrNotFound
	}
	return RemoteEtag(dashboard)
}

func (resource *ResourceDashboard) DoRead(ctx context.Context, id string) (*DashboardState, error) {
	var dashboard *dashboards.Dashboard
	var publishedDashboard *dashboards.PublishedDashboard
	var publishedErr error

	g, ctx := errgroup.WithContext(ctx)

	g.Go(func() error {
		var err error
		dashboard, err = resource.client.Lakeview.Get(ctx, dashboards.GetDashboardRequest{
			DashboardId: id,
		})
		return err
	})

	g.Go(func() error {
		var err error
		publishedDashboard, err = resource.client.Lakeview.GetPublished(ctx, dashboards.GetPublishedDashboardRequest{
			DashboardId: id,
		})
		// Store error but don't fail - dashboard might be unpublished
		publishedErr = err
		return nil
	})

	if err := g.Wait(); err != nil {
		return nil, err
	}

	// A trashed dashboard is considered deleted - return not found error
	if dashboard.LifecycleState == dashboards.LifecycleStateTrashed {
		return nil, apierr.ErrNotFound
	}

	// A dashboard is published (in the sense that matters for planning: the current
	// draft content is what's published) only when GetPublished succeeds AND the
	// published revision is at least as new as the draft. A draft update without a
	// republish leaves stale content published, but GetPublished keeps returning it,
	// so publishedErr == nil alone cannot detect staleness — the timestamp comparison
	// can. If either timestamp is unparseable, fall back to publish-existence so we
	// don't spuriously republish. See DashboardState.Published.
	published := publishedErr == nil && publishedIsCurrent(dashboard, publishedDashboard)

	forceSendFields := utils.FilterFields[DashboardState](dashboard.ForceSendFields)
	// EmbedCredentials must always be included in ForceSendFields to ensure it's serialized
	// even when false (zero value).
	if !slices.Contains(forceSendFields, "EmbedCredentials") {
		forceSendFields = append(forceSendFields, "EmbedCredentials")
	}

	var embedCredentials bool
	if publishedDashboard != nil {
		embedCredentials = publishedDashboard.EmbedCredentials
	}

	return &DashboardState{
		DisplayName:         dashboard.DisplayName,
		Etag:                dashboard.Etag,
		WarehouseId:         dashboard.WarehouseId,
		SerializedDashboard: dashboard.SerializedDashboard,
		ParentPath:          ensureWorkspacePrefix(dashboard.ParentPath),
		// diffs are detected via etags, which will change if dataset_catalog/dataset_schema is updated.
		DatasetCatalog: "",
		DatasetSchema:  "",

		// Output only fields.
		CreateTime:      dashboard.CreateTime,
		DashboardId:     dashboard.DashboardId,
		LifecycleState:  dashboard.LifecycleState,
		Path:            dashboard.Path,
		UpdateTime:      dashboard.UpdateTime,
		ForceSendFields: forceSendFields,

		EmbedCredentials: embedCredentials,
		Published:        published,
	}, nil
}

// publishedIsCurrent reports whether the published revision reflects the current
// draft, i.e. the dashboard was published after its last draft update. The published
// API exposes no etag, only revision_create_time, so we compare it against the draft's
// update_time. Both are RFC3339 timestamps set by the backend on a shared clock
// (verified on AWS/GCP/Azure/dogfood: a publish always leaves revision_create_time >=
// update_time, and a draft update pushes update_time ahead until the next publish).
// If either timestamp is missing or unparseable, return true so we do not force a
// spurious republish.
func publishedIsCurrent(dashboard *dashboards.Dashboard, published *dashboards.PublishedDashboard) bool {
	if published == nil {
		return false
	}
	updateTime, err := time.Parse(time.RFC3339, dashboard.UpdateTime)
	if err != nil {
		return true
	}
	revisionTime, err := time.Parse(time.RFC3339, published.RevisionCreateTime)
	if err != nil {
		return true
	}
	return !revisionTime.Before(updateTime)
}

func prepareDashboardRequest(config *DashboardState) (dashboards.Dashboard, error) {
	dashboard := dashboards.Dashboard{
		DisplayName:         config.DisplayName,
		ParentPath:          config.ParentPath,
		WarehouseId:         config.WarehouseId,
		Etag:                config.Etag,
		CreateTime:          "",
		DashboardId:         "",
		LifecycleState:      "",
		Path:                "",
		SerializedDashboard: "",
		UpdateTime:          "",
		// Fields like "embed_credentials" are part of the bundle configuration but not the create request here.
		// Thus we need to filter such fields out.
		ForceSendFields: utils.FilterFields[dashboards.Dashboard](config.ForceSendFields),
	}
	switch v := config.SerializedDashboard.(type) {
	case nil:
	case string:
		dashboard.SerializedDashboard = v
	default:
		return dashboards.Dashboard{}, fmt.Errorf("internal error: serialized_dashboard should have been normalized to a string, got %T", v)
	}
	return dashboard, nil
}

func (resource *ResourceDashboard) publishDashboard(ctx context.Context, id string, config *DashboardState) (*dashboards.PublishedDashboard, error) {
	// embed_credentials as a zero valued default in resourcemutator/resource_mutator.go.
	// Thus we always need to include it in the ForceSendFields list to ensure that it is sent to the server.
	forceSendFields := utils.FilterFields[dashboards.PublishRequest](config.ForceSendFields)
	if !slices.Contains(forceSendFields, "EmbedCredentials") {
		forceSendFields = append(forceSendFields, "EmbedCredentials")
	}

	return resource.client.Lakeview.Publish(ctx, dashboards.PublishRequest{
		DashboardId:      id,
		EmbedCredentials: config.EmbedCredentials,
		WarehouseId:      config.WarehouseId,
		ForceSendFields:  forceSendFields,
	})
}

func responseToState(createOrUpdateResp *dashboards.Dashboard, publishResp *dashboards.PublishedDashboard, serializedDashboard string, published bool) *DashboardState {
	forceSendFields := utils.FilterFields[DashboardState](createOrUpdateResp.ForceSendFields)
	// EmbedCredentials must always be included in ForceSendFields to ensure it's serialized
	// even when false (zero value).
	if !slices.Contains(forceSendFields, "EmbedCredentials") {
		forceSendFields = append(forceSendFields, "EmbedCredentials")
	}

	var embedCredentials bool
	if publishResp != nil {
		embedCredentials = publishResp.EmbedCredentials
	}

	return &DashboardState{
		DisplayName:         createOrUpdateResp.DisplayName,
		Etag:                createOrUpdateResp.Etag,
		WarehouseId:         createOrUpdateResp.WarehouseId,
		SerializedDashboard: serializedDashboard,
		ParentPath:          ensureWorkspacePrefix(createOrUpdateResp.ParentPath),
		DatasetCatalog:      "",
		DatasetSchema:       "",

		// Output only fields
		CreateTime:      createOrUpdateResp.CreateTime,
		DashboardId:     createOrUpdateResp.DashboardId,
		LifecycleState:  createOrUpdateResp.LifecycleState,
		Path:            createOrUpdateResp.Path,
		UpdateTime:      createOrUpdateResp.UpdateTime,
		ForceSendFields: forceSendFields,

		EmbedCredentials: embedCredentials,
		Published:        published,
	}
}

func (resource *ResourceDashboard) DoCreate(ctx context.Context, config *DashboardState) (string, *DashboardState, error) {
	dashboard, err := prepareDashboardRequest(config)
	if err != nil {
		return "", nil, err
	}

	create := func(ctx context.Context) (*dashboards.Dashboard, error) {
		return resource.client.Lakeview.Create(ctx, dashboards.CreateDashboardRequest{
			Dashboard:      dashboard,
			DatasetCatalog: config.DatasetCatalog,
			DatasetSchema:  config.DatasetSchema,

			ForceSendFields: nil,
		})
	}
	createResp, err := create(ctx)

	// The API returns 404 if the parent directory doesn't exist.
	// If the parent directory doesn't exist, create it and try again.
	if err != nil && apierr.IsMissing(err) {
		err = resource.client.Workspace.MkdirsByPath(ctx, config.ParentPath)
		if err != nil {
			return "", nil, knownOutcome(fmt.Errorf("failed to create parent directory: %w", err))
		}
		createResp, err = create(ctx)
	}
	if err != nil {
		return "", nil, err
	}

	// Persist the etag in state.
	config.Etag = createResp.Etag

	publishResp, err := resource.publishNew(ctx, createResp.DashboardId, config)
	if err != nil {
		return "", nil, knownOutcome(err)
	}
	return createResp.DashboardId, responseToState(createResp, publishResp, dashboard.SerializedDashboard, config.Published), nil
}

// dashboardFilePath is the workspace file that stores the dashboard a create of config makes.
func dashboardFilePath(config *DashboardState) string {
	return path.Join(ensureWorkspacePrefix(config.ParentPath), config.DisplayName+".lvdash.json")
}

// RecoveryName names the dashboard by its workspace file in recovery messages: its ID is opaque.
func (*ResourceDashboard) RecoveryName(config *DashboardState) string {
	if config.ParentPath == "" {
		return ""
	}
	return dashboardFilePath(config)
}

// FindCreated looks up the dashboard a create of config makes. A dashboard is stored as the
// workspace file <parent_path>/<display_name>.lvdash.json, so the API rejects a second dashboard
// with the same display name in the same folder, and the file names the dashboard to look up. The
// path is resolved again on every attempt. Only the draft is read: UseFound publishes it.
func (resource *ResourceDashboard) FindCreated(ctx context.Context, config *DashboardState) (string, *DashboardState, Creation, error) {
	if config.ParentPath == "" {
		return "", nil, unknownCreation, nil
	}
	dashboard, err := prepareDashboardRequest(config)
	if err != nil {
		return "", nil, unknownCreation, err
	}
	filePath := dashboardFilePath(config)
	info, err := resource.client.Workspace.GetStatusByPath(ctx, filePath)
	if err != nil {
		return "", nil, unknownCreation, err
	}
	if info.ObjectType != workspace.ObjectTypeDashboard || info.ResourceId == "" {
		return "", nil, unknownCreation, fmt.Errorf("%s is a %s, not a dashboard", filePath, info.ObjectType)
	}
	found, err := resource.client.Lakeview.Get(ctx, dashboards.GetDashboardRequest{DashboardId: info.ResourceId})
	if err != nil {
		return "", nil, unknownCreation, err
	}
	// A trashed dashboard is considered deleted, as DoRead does.
	if found.LifecycleState == dashboards.LifecycleStateTrashed {
		return "", nil, unknownCreation, apierr.ErrNotFound
	}
	remote := responseToState(found, nil, dashboard.SerializedDashboard, false)
	return found.DashboardId, remote, Creation{Time: rfc3339Time(found.CreateTime), HasCreator: false, By: "", ThisDeploy: false}, nil
}

// UseFound records the etag of a dashboard found after a failed create request and publishes it,
// as DoCreate does after its create request.
func (resource *ResourceDashboard) UseFound(ctx context.Context, id string, config, remote *DashboardState) (*DashboardState, error) {
	config.Etag = remote.Etag
	publishResp, err := resource.publishNew(ctx, id, config)
	if err != nil {
		return nil, err
	}
	used := *remote
	used.Published = config.Published
	if publishResp != nil {
		used.EmbedCredentials = publishResp.EmbedCredentials
	}
	return &used, nil
}

// publishNew publishes a dashboard just created, if config says to. If publishing fails, the
// dashboard is kept and recorded as unpublished, so the next deploy publishes it.
func (resource *ResourceDashboard) publishNew(ctx context.Context, id string, config *DashboardState) (*dashboards.PublishedDashboard, error) {
	// Note, today config.Published is always true (we do not have this field in input config).
	if !config.Published {
		return nil, nil
	}
	// DoCreate is not retried on transient errors as DoUpdate is (see apply.go), so retry the
	// publish here rather than leave the new dashboard unpublished. Publishing the same draft again is
	// harmless, so a publish that landed despite the error can be repeated.
	publishResp, err := retry.With(ctx, retry.IsTransientRead, func(context.Context) (*dashboards.PublishedDashboard, error) {
		return resource.publishDashboard(retry.WithWritesRetried(ctx), id, config)
	})
	if err != nil {
		// Recorded as unpublished, so the next deploy publishes it.
		return nil, createdPartially(id, unpublished(config), "publishing it", err)
	}
	return publishResp, nil
}

// unpublished returns config as the state of a dashboard whose draft was saved but not published.
func unpublished(config *DashboardState) *DashboardState {
	state := *config
	state.Published = false
	return &state
}

func (resource *ResourceDashboard) DoUpdate(ctx context.Context, id string, config *DashboardState, entry *PlanEntry) (*DashboardState, error) {
	dashboard, err := prepareDashboardRequest(config)
	if err != nil {
		return nil, err
	}
	// Send the etag the plan read, so that an edit made after planning fails the
	// API precondition, including when --force accepted earlier drift. The engine
	// retries the whole update only when this write failed, so the planned etag is
	// still the one to send: a failed publish returns a partial state instead.
	dashboard.Etag, err = RemoteEtag(entry.RemoteState)
	if err != nil {
		return nil, fmt.Errorf("cannot update dashboard without a planned etag: %w", err)
	}

	// TODO: if the only thing that changed was "published", we can skip Update()?

	updateResp, err := resource.client.Lakeview.Update(ctx, dashboards.UpdateDashboardRequest{
		DashboardId:    id,
		Dashboard:      dashboard,
		DatasetCatalog: config.DatasetCatalog,
		DatasetSchema:  config.DatasetSchema,

		ForceSendFields: nil,
	})
	if err != nil {
		var recovered bool
		updateResp, recovered = recoverEtagWrite(ctx, dashboard.Etag, err, func(ctx context.Context) (*dashboards.Dashboard, error) {
			return resource.client.Lakeview.Get(ctx, dashboards.GetDashboardRequest{DashboardId: id})
		}, func(remote *dashboards.Dashboard) bool {
			return remote.Etag != dashboard.Etag && dashboardUpdateMatches(remote, dashboard, config.DatasetCatalog, config.DatasetSchema)
		}, func(*dashboards.Dashboard) bool {
			// The etag covers the whole dashboard, so a changed one that does not match is another write.
			return false
		})
		if !recovered {
			return nil, etagUpdateError(err)
		}
	}

	// Persist the etag in state.
	config.Etag = updateResp.Etag

	var publishResp *dashboards.PublishedDashboard
	// Note, today config.Published is always true (we do not have this field in input config).
	if config.Published {
		// The framework does not retry an update that returns a partial state, so retry the
		// publish here, as DoCreate does.
		publishResp, err = retry.With(ctx, retry.IsTransientRead, func(context.Context) (*dashboards.PublishedDashboard, error) {
			return resource.publishDashboard(retry.WithWritesRetried(ctx), id, config)
		})
		if err != nil {
			// The update moved the etag. Recording it keeps the next plan from reporting the
			// dashboard as modified remotely, and the next deploy republishes it.
			return nil, updatedPartially(unpublished(config), "publishing it", err)
		}
	}

	return responseToState(updateResp, publishResp, dashboard.SerializedDashboard, config.Published), nil
}

func dashboardUpdateMatches(remote *dashboards.Dashboard, desired dashboards.Dashboard, datasetCatalog, datasetSchema string) bool {
	return remote.DisplayName == desired.DisplayName &&
		ensureWorkspacePrefix(remote.ParentPath) == ensureWorkspacePrefix(desired.ParentPath) &&
		remote.WarehouseId == desired.WarehouseId &&
		dashboardSerializedContentMatches(remote.SerializedDashboard, desired.SerializedDashboard, datasetCatalog, datasetSchema)
}

func dashboardSerializedContentMatches(remote, desired, datasetCatalog, datasetSchema string) bool {
	remoteContent, ok := decodeDashboardContent(remote)
	if !ok {
		return false
	}
	desiredObject, ok := decodeDashboardContent(desired)
	if !ok {
		return false
	}
	// Lakeview's undocumented page default applies only when pageType is absent.
	if pages, ok := desiredObject["pages"].([]any); ok {
		for _, page := range pages {
			if pageObject, ok := page.(map[string]any); ok {
				if _, exists := pageObject["pageType"]; !exists {
					pageObject["pageType"] = "PAGE_TYPE_CANVAS"
				}
			}
		}
	}
	// Lakeview stores request-level catalog/schema overrides on every dataset (undocumented).
	if datasets, ok := desiredObject["datasets"].([]any); ok {
		for _, dataset := range datasets {
			if datasetObject, ok := dataset.(map[string]any); ok {
				if datasetCatalog != "" {
					datasetObject["catalog"] = datasetCatalog
				}
				if datasetSchema != "" {
					datasetObject["schema"] = datasetSchema
				}
			}
		}
	}
	return structdiff.IsEqual(desiredObject, remoteContent)
}

func decodeDashboardContent(serialized string) (map[string]any, bool) {
	decoder := json.NewDecoder(strings.NewReader(serialized))
	decoder.UseNumber()
	var content map[string]any
	if decoder.Decode(&content) != nil || content == nil {
		return nil, false
	}
	var trailing any
	if decoder.Decode(&trailing) != io.EOF {
		return nil, false
	}
	return content, true
}

func (resource *ResourceDashboard) DoDelete(ctx context.Context, id string, _ *DashboardState) error {
	return resource.client.Lakeview.Trash(ctx, dashboards.TrashDashboardRequest{
		DashboardId: id,
	})
}

func (resource *ResourceDashboard) OverrideChangeDesc(_ context.Context, path *structpath.PathNode, change *ChangeDesc, _ *DashboardState) error {
	switch path.String() {
	case "etag":
		// change.New is always nil for etag because it's not present in the config
		// We compare stored etag with remote one.
		if change.Old == change.Remote {
			change.Action = deployplan.Skip
		} else {
			change.Action = deployplan.Update
		}
	}

	return nil
}
