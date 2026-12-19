package dresources

import (
	"context"
	"slices"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/databricks-sdk-go"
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
	waiter, err := r.client.Postgres.CreateProject(ctx, req)
	if err != nil {
		return "", nil, err
	}
	remote, err := r.waitCreated(ctx, req, config, waiter)
	if err != nil {
		return "", nil, knownOutcome(err)
	}
	return remote.Name, remote, nil
}

// waitCreated waits for the create operation of a project that a create request returned.
func (r *ResourcePostgresProject) waitCreated(ctx context.Context, req postgres.CreateProjectRequest, config *PostgresProjectState, waiter postgres.CreateProjectOperationInterface) (*PostgresProjectRemote, error) {
	result, err := waitCreateOperation(ctx, waiter.Wait)
	if err != nil {
		return nil, acceptedCreateFailed(req.ProjectId, "projects/"+req.ProjectId, config, err)
	}
	return makePostgresProjectRemote(result), nil
}

// IDFromState returns the resource name, which the bundle chooses (projects/ and the ProjectId) and
// the API keeps unique. Without a ProjectId there is no name to look up; the API rejects such a
// request with 400 anyway.
func (*ResourcePostgresProject) IDFromState(config *PostgresProjectState) string {
	if config.ProjectId == "" {
		return ""
	}
	return "projects/" + config.ProjectId
}

// Creation reads the create time from the remote state.
func (*ResourcePostgresProject) Creation(remote *PostgresProjectRemote) Creation {
	return Creation{Time: sdkTime(remote.CreateTime), HasCreator: false, By: "", ThisDeploy: false}
}

// UseFound stands in for the create operation that DoCreate waits on, which a project found after a
// failed create request does not have: dependent resources are created on the default branch, so
// wait for it to leave INIT. The project is ours either way, so a wait that ends early, or a
// default branch that cannot be read, only warns: state still records the project, and the next
// deploy does not fail with "already exists".
func (r *ResourcePostgresProject) UseFound(ctx context.Context, _ string, _ *PostgresProjectState, remote *PostgresProjectRemote) (*PostgresProjectRemote, error) {
	if remote.Status == nil || remote.Status.DefaultBranch == "" {
		return nil, nil
	}
	name := remote.Status.DefaultBranch
	branch, err := readBranch(ctx, r.client, name)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		log.Warnf(ctx, "waiting for branch %s to become ready: %s", name, err)
		return nil, nil
	}
	_, err = waitBranchReady(ctx, r.client, branch)
	return nil, err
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
		return p == "spec.purge_on_delete"
	})
	if len(fieldPaths) == 0 {
		return nil, nil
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

func (r *ResourcePostgresProject) DoDelete(ctx context.Context, id string, state *PostgresProjectState) error {
	waiter, err := r.client.Postgres.DeleteProject(ctx, postgres.DeleteProjectRequest{
		Name:            id,
		Purge:           state.PurgeOnDelete != nil && *state.PurgeOnDelete,
		ForceSendFields: nil,
	})
	if err != nil {
		return err
	}
	return waiter.Wait(ctx)
}
