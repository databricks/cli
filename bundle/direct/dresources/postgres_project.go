package dresources

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/common/types/fieldmask"
	sdktime "github.com/databricks/databricks-sdk-go/common/types/time"
	"github.com/databricks/databricks-sdk-go/marshal"
	"github.com/databricks/databricks-sdk-go/service/postgres"
)

// PostgresProjectRemote is the return type for DoRead. It embeds ProjectSpec so
// that all paths in StateType are valid paths in RemoteType, enabling drift
// detection for spec fields once the backend echoes spec on GET.
type PostgresProjectRemote struct {
	postgres.ProjectSpec

	ProjectId string `json:"project_id,omitempty"`

	InitialEndpointSpec *postgres.InitialEndpointSpec `json:"initial_endpoint_spec,omitempty"`
	Name                string                        `json:"name,omitempty"`
	Status              *postgres.ProjectStatus       `json:"status,omitempty"`
	Uid                 string                        `json:"uid,omitempty"`
	CreateTime          *sdktime.Time                 `json:"create_time,omitempty"`
	DeleteTime          *sdktime.Time                 `json:"delete_time,omitempty"`
	PurgeTime           *sdktime.Time                 `json:"purge_time,omitempty"`
	UpdateTime          *sdktime.Time                 `json:"update_time,omitempty"`
}

// Custom marshaler needed because embedded ProjectSpec has its own MarshalJSON
// which would otherwise take over and ignore the additional fields.
func (s *PostgresProjectRemote) UnmarshalJSON(b []byte) error {
	return marshal.Unmarshal(b, s)
}

func (s PostgresProjectRemote) MarshalJSON() ([]byte, error) {
	return marshal.Marshal(s)
}

type ResourcePostgresProject struct {
	client *databricks.WorkspaceClient
}

// PostgresProjectState is the project's config plus its uid. The backend assigns the uid, and the
// project's page in the workspace UI takes it, so recording it lets bundle summary link the project
// (see internal_id_field in postgres_projects.yml).
type PostgresProjectState struct {
	postgres.ProjectSpec

	ProjectId     string `json:"project_id"`
	PurgeOnDelete *bool  `json:"purge_on_delete,omitempty"`
	Uid           string `json:"uid,omitempty"`

	// CreateOperation names the create operation of a project recorded before that operation
	// finished (see waitCreated). The config never sets it, so the next plan schedules an update
	// that clears it, and DoUpdate waits for the operation first. It has no remote counterpart.
	CreateOperation string `json:"create_operation,omitempty"`
}

func (s *PostgresProjectState) UnmarshalJSON(b []byte) error {
	return marshal.Unmarshal(b, s)
}

func (s PostgresProjectState) MarshalJSON() ([]byte, error) {
	return marshal.Marshal(s)
}

func (*ResourcePostgresProject) New(client *databricks.WorkspaceClient) *ResourcePostgresProject {
	return &ResourcePostgresProject{client: client}
}

func (*ResourcePostgresProject) PrepareState(input *resources.PostgresProject) *PostgresProjectState {
	return &PostgresProjectState{
		ProjectId:     input.ProjectId,
		PurgeOnDelete: input.PurgeOnDelete,
		ProjectSpec:   input.ProjectSpec,
		Uid:           "", // Recorded by the framework from the remote state (internal_id_field).

		CreateOperation: "",
	}
}

func (*ResourcePostgresProject) RemapState(remote *PostgresProjectRemote) *PostgresProjectState {
	return &PostgresProjectState{
		ProjectId:   remote.ProjectId,
		ProjectSpec: remote.ProjectSpec,
		Uid:         remote.Uid,

		// purge_on_delete is a delete-time query parameter; the GET API never
		// returns it, so RemapState leaves it unset.
		PurgeOnDelete: nil,

		CreateOperation: "",
	}
}

// makePostgresProjectRemote converts the SDK Project into the embedded remote shape.
// Since 2026-11 GET echoes spec. Fields still marked spec:input_only in
// postgres_projects.generated.yml keep remote changes ignored until the OpenAPI
// annotations, and the config generated from them, catch up.
func makePostgresProjectRemote(project *postgres.Project) *PostgresProjectRemote {
	var spec postgres.ProjectSpec
	if project.Spec != nil {
		spec = *project.Spec
	}
	return &PostgresProjectRemote{
		ProjectSpec:         spec,
		ProjectId:           project.ProjectId,
		InitialEndpointSpec: project.InitialEndpointSpec,
		Name:                project.Name,
		Status:              project.Status,
		Uid:                 project.Uid,
		CreateTime:          project.CreateTime,
		DeleteTime:          project.DeleteTime,
		PurgeTime:           project.PurgeTime,
		UpdateTime:          project.UpdateTime,
	}
}

func (r *ResourcePostgresProject) DoRead(ctx context.Context, id string) (*PostgresProjectRemote, error) {
	project, err := r.client.Postgres.GetProject(ctx, postgres.GetProjectRequest{Name: id})
	if err != nil {
		return nil, err
	}
	return makePostgresProjectRemote(project), nil
}

func (r *ResourcePostgresProject) DoCreate(ctx context.Context, config *PostgresProjectState) (string, *PostgresProjectRemote, error) {
	req := postgres.CreateProjectRequest{
		ProjectId: config.ProjectId,
		Project: postgres.Project{
			Spec:                &config.ProjectSpec,
			InitialBranchSpec:   nil,
			InitialEndpointSpec: nil,

			// Output-only fields.
			ProjectId:       "",
			CreateTime:      nil,
			DeleteTime:      nil,
			Name:            "",
			PurgeTime:       nil,
			Status:          nil,
			Uid:             "",
			UpdateTime:      nil,
			ForceSendFields: nil,
		},
	}
	start := time.Now()
	waiter, err := r.client.Postgres.CreateProject(ctx, req)
	if err != nil {
		return r.recoverFailedCreate(ctx, req, config, start, err)
	}
	remote, err := r.waitCreated(ctx, req, config, waiter)
	if err != nil {
		return "", nil, err
	}
	return remote.Name, remote, nil
}

// waitCreated waits for the create operation of a project that a create request returned. The
// project is recorded first: the API requires project_id, so its name is known before the
// operation finishes, and a deploy that fails or is killed during the wait leaves it tracked.
func (r *ResourcePostgresProject) waitCreated(ctx context.Context, req postgres.CreateProjectRequest, config *PostgresProjectState, waiter postgres.CreateProjectOperationInterface) (*PostgresProjectRemote, error) {
	partial := *config
	partial.CreateOperation = waiter.Name()
	Progress(ctx, "projects/"+req.ProjectId, &partial, "waiting for its create operation")
	result, err := waitCreateOperation(ctx, waiter.Wait)
	if err != nil {
		return nil, err
	}
	return makePostgresProjectRemote(result), nil
}

// recoverFailedCreate handles a create request that failed; see recoverCreate. Repeating
// the request without looking first fails with "already exists" when the failed request did create
// the project, so look for it before repeating. Without a project_id there is no name to look up;
// the API rejects such a request with 400 anyway.
func (r *ResourcePostgresProject) recoverFailedCreate(ctx context.Context, req postgres.CreateProjectRequest, config *PostgresProjectState, start time.Time, createErr error) (string, *PostgresProjectRemote, error) {
	if req.ProjectId == "" {
		return "", nil, createErr
	}

	name := "projects/" + req.ProjectId
	remote, err := recoverCreate(ctx, createRecovery[postgres.Project, *PostgresProjectRemote]{
		name:  "project " + name,
		start: start,
		get: func(ctx context.Context) (*postgres.Project, error) {
			return r.client.Postgres.GetProject(ctx, postgres.GetProjectRequest{Name: name})
		},
		createTime:    func(found *postgres.Project) (time.Time, bool) { return sdkTime(found.CreateTime) },
		alreadyExists: isAlreadyExistsOrBadRequest,
		createdBy:     nil,
		use: func(ctx context.Context, project *postgres.Project) (*PostgresProjectRemote, error) {
			if err := r.waitDefaultBranchReady(ctx, project); err != nil {
				return nil, err
			}
			return makePostgresProjectRemote(project), nil
		},
		create: func(ctx context.Context) (func() (*PostgresProjectRemote, error), error) {
			waiter, err := r.client.Postgres.CreateProject(ctx, req)
			if err != nil {
				return nil, err
			}
			return func() (*PostgresProjectRemote, error) { return r.waitCreated(ctx, req, config, waiter) }, nil
		},
	}, createErr)
	if err != nil {
		return "", nil, err
	}
	return remote.Name, remote, nil
}

// waitDefaultBranchReady stands in for the create operation that a recovered project's failed
// request would have waited for: dependent resources are created on the default branch, so wait
// for it to leave INIT. The project is ours either way, so a wait that ends early, or a default
// branch that cannot be read, only warns: state still records the project, and the next deploy
// does not fail with "already exists".
func (r *ResourcePostgresProject) waitDefaultBranchReady(ctx context.Context, project *postgres.Project) error {
	if project.Status == nil || project.Status.DefaultBranch == "" {
		return nil
	}
	name := project.Status.DefaultBranch
	branch, err := readBranch(ctx, r.client, name)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		log.Warnf(ctx, "waiting for branch %s to become ready: %s", name, err)
		return nil
	}
	_, err = waitBranchReady(ctx, r.client, branch)
	return err
}

// The default endpoint settings carry the same suspension oneof as an endpoint does;
// see branchOneofGroups.
var projectOneofGroups = map[string]string{
	"default_endpoint_settings.no_suspension":            "default_endpoint_settings.suspension",
	"default_endpoint_settings.suspend_timeout_duration": "default_endpoint_settings.suspension",
}

func (r *ResourcePostgresProject) DoUpdate(ctx context.Context, id string, config *PostgresProjectState, entry *PlanEntry) (*PostgresProjectRemote, error) {
	// Build the mask from the plan's change list and prefix with "spec." (the
	// API expects paths relative to Project). The API rejects mask entries
	// that aren't also populated in the request body, and a wildcard "*"
	// expands to nested attributes the body would have to set too — so we
	// can't use a static all-fields mask. The change list naturally tracks
	// what the user actually set, so the body and mask stay consistent.
	fieldPaths := collectUpdatePathsWithPrefix(entry.Changes, "spec.", projectOneofGroups)

	// purge_on_delete is an input-only flag consulted at delete time; it is
	// not a spec field. Strip it from the mask so toggling it between deploys
	// becomes a state-only refresh (the framework saves newState when this
	// returns nil error).
	fieldPaths = slices.DeleteFunc(fieldPaths, func(p string) bool {
		return p == "spec.purge_on_delete" || p == "spec.create_operation"
	})
	var remote *PostgresProjectRemote
	if change := entry.Changes["create_operation"]; change != nil {
		// A deploy failed or was killed while it waited for the create's operation (see
		// waitCreated), so wait for that operation now. Dependent resources are created on the
		// project's default branch, which is ready only once the operation is done.
		name, _ := change.Old.(string)
		if err := waitPendingOperation(ctx, r.client, name); err != nil {
			return nil, err
		}
		project, err := r.client.Postgres.GetProject(ctx, postgres.GetProjectRequest{Name: id})
		if err != nil {
			return nil, err
		}
		remote = makePostgresProjectRemote(project)
	}
	if len(fieldPaths) == 0 {
		return remote, nil
	}

	waiter, err := r.client.Postgres.UpdateProject(ctx, postgres.UpdateProjectRequest{
		Project: postgres.Project{
			Spec:                &config.ProjectSpec,
			InitialBranchSpec:   nil,
			InitialEndpointSpec: nil,

			// Output-only fields.
			ProjectId:       "",
			CreateTime:      nil,
			DeleteTime:      nil,
			Name:            "",
			PurgeTime:       nil,
			Status:          nil,
			Uid:             "",
			UpdateTime:      nil,
			ForceSendFields: nil,
		},
		Name: id,
		UpdateMask: fieldmask.FieldMask{
			Paths: fieldPaths,
		},
	})
	if err != nil {
		return nil, err
	}

	// Wait for the update to complete
	result, err := waiter.Wait(ctx)
	if err != nil {
		return nil, err
	}
	return makePostgresProjectRemote(result), nil
}

// Tuning for DoDelete while the project is busy, variables so that tests can shorten them.
var (
	// projectBusyTimeout bounds how long DoDelete waits out another operation on the project.
	projectBusyTimeout = 5 * time.Minute
	// projectBusyPause is the pause between delete attempts while the project is busy.
	projectBusyPause = 5 * time.Second
)

// DoDelete repeats the delete while the project is busy, for up to projectBusyTimeout. The
// deadline bounds only these repeats: the SDK's own retries and rate limiting inside one
// DeleteProject call can still run past it. Like any
// repeated delete by name (the SDK's and the engine's retries), a repeat can hit a project created
// under the same ID after ours was deleted, by an earlier attempt whose response was lost or out
// of band, and with purge_on_delete it removes that project for good. The busy wait makes that
// window minutes instead of seconds.
func (r *ResourcePostgresProject) DoDelete(ctx context.Context, id string, state *PostgresProjectState) error {
	deadline := time.Now().Add(projectBusyTimeout)
	for retried := false; ; retried = true {
		waiter, err := r.client.Postgres.DeleteProject(ctx, postgres.DeleteProjectRequest{
			Name:            id,
			Purge:           state.PurgeOnDelete != nil && *state.PurgeOnDelete,
			ForceSendFields: nil,
		})
		if err == nil {
			return waiter.Wait(ctx)
		}
		// The pending operation may have been this delete itself, applied by an earlier
		// request whose response was lost and then repeated by the SDK.
		if retried && apierr.IsMissing(err) {
			return nil
		}
		pause := retry.Interval(ctx, projectBusyPause)
		// A repeat after the deadline would outlast projectBusyTimeout, so give up instead. The
		// check is repeated after the pause, which can take longer than asked (or be negative
		// under DATABRICKS_BUNDLE_RETRY_INTERVAL_MS).
		if !isProjectBusy(err) || !time.Now().Add(pause).Before(deadline) {
			return err
		}
		if pauseErr := retry.PauseFor(ctx, err, pause); pauseErr != nil {
			return pauseErr
		}
		if !time.Now().Before(deadline) {
			return err
		}
	}
}

// isProjectBusy reports a 409 ABORTED. The Postgres API returns it while another operation on
// the project is still pending ("Another operation on this project is pending. Please try again
// later."), for example the creation of the default branch and endpoint right after a deploy.
// Every ABORTED is treated this way: it is a concurrency conflict that rejected the request, so
// sending it again is safe, and the timeout bounds a conflict that does not clear.
func isProjectBusy(err error) bool {
	apiErr, ok := errors.AsType[*apierr.APIError](err)
	return ok && apiErr.StatusCode == http.StatusConflict && apiErr.ErrorCode == "ABORTED"
}
