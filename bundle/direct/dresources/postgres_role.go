package dresources

import (
	"context"
	"time"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/common/types/fieldmask"
	sdktime "github.com/databricks/databricks-sdk-go/common/types/time"
	"github.com/databricks/databricks-sdk-go/marshal"
	"github.com/databricks/databricks-sdk-go/service/postgres"
)

type ResourcePostgresRole struct {
	client *databricks.WorkspaceClient
}

// PostgresRoleState keeps role_id and parent as separate fields rather than a
// pre-joined hierarchical name. That alignment matters because bundle variable
// resolution only rewrites state fields whose JSON paths appear in the input
// config's refs map (parent, role_id, etc.); a synthesized "name" field built
// from input.Parent at PrepareState time would keep the literal ${...} string
// when parent comes from a resource reference.
type PostgresRoleState struct {
	postgres.RoleRoleSpec

	// RoleId is the leaf id, matching the user-facing config.
	RoleId string `json:"role_id"`

	// Parent is "projects/{project_id}/branches/{branch_id}".
	Parent string `json:"parent"`

	// ReplaceExisting takes over an existing role with the same ID on create
	// instead of returning ALREADY_EXISTS. Input-only: not returned by the GET API.
	ReplaceExisting *bool `json:"replace_existing,omitempty"`
}

// PostgresRoleRemote is the return type for DoRead. It embeds RoleRoleSpec so that
// all paths in StateType are valid paths in RemoteType, enabling drift detection
// for spec fields once the backend echoes spec on GET.
type PostgresRoleRemote struct {
	postgres.RoleRoleSpec

	RoleId string `json:"role_id,omitempty"`
	Parent string `json:"parent,omitempty"`

	Name       string                   `json:"name,omitempty"`
	Status     *postgres.RoleRoleStatus `json:"status,omitempty"`
	CreateTime *sdktime.Time            `json:"create_time,omitempty"`
	UpdateTime *sdktime.Time            `json:"update_time,omitempty"`
}

// Custom marshalers needed because embedded RoleRoleSpec has its own MarshalJSON
// which would otherwise take over and ignore the additional fields.
func (s *PostgresRoleState) UnmarshalJSON(b []byte) error {
	return marshal.Unmarshal(b, s)
}

func (s PostgresRoleState) MarshalJSON() ([]byte, error) {
	return marshal.Marshal(s)
}

func (s *PostgresRoleRemote) UnmarshalJSON(b []byte) error {
	return marshal.Unmarshal(b, s)
}

func (s PostgresRoleRemote) MarshalJSON() ([]byte, error) {
	return marshal.Marshal(s)
}

func (*ResourcePostgresRole) New(client *databricks.WorkspaceClient) *ResourcePostgresRole {
	return &ResourcePostgresRole{client: client}
}

func (*ResourcePostgresRole) PrepareState(input *resources.PostgresRole) *PostgresRoleState {
	return &PostgresRoleState{
		RoleId:          input.RoleId,
		Parent:          input.Parent,
		ReplaceExisting: input.ReplaceExisting,
		RoleRoleSpec:    input.RoleRoleSpec,
	}
}

func (*ResourcePostgresRole) RemapState(remote *PostgresRoleRemote) *PostgresRoleState {
	return &PostgresRoleState{
		RoleId: remote.RoleId,
		Parent: remote.Parent,

		// replace_existing is a create-time-only flag; the GET API never returns
		// it, so RemapState leaves it unset.
		ReplaceExisting: nil,

		RoleRoleSpec: remote.RoleRoleSpec,
	}
}

// makePostgresRoleRemote converts the SDK Role into the embedded remote shape.
// Since 2026-11 GET echoes spec. Fields still marked spec:input_only in
// postgres_roles.generated.yml keep remote changes ignored until the OpenAPI
// annotations, and the config generated from them, catch up.
func makePostgresRoleRemote(role *postgres.Role) *PostgresRoleRemote {
	var spec postgres.RoleRoleSpec
	if role.Spec != nil {
		spec = *role.Spec
	}
	return &PostgresRoleRemote{
		RoleRoleSpec: spec,
		RoleId:       role.RoleId,
		Parent:       role.Parent,
		Name:         role.Name,
		Status:       role.Status,
		CreateTime:   role.CreateTime,
		UpdateTime:   role.UpdateTime,
	}
}

func (r *ResourcePostgresRole) DoRead(ctx context.Context, id string) (*PostgresRoleRemote, error) {
	role, err := r.client.Postgres.GetRole(ctx, postgres.GetRoleRequest{Name: id})
	if err != nil {
		return nil, err
	}
	return makePostgresRoleRemote(role), nil
}

func (r *ResourcePostgresRole) DoCreate(ctx context.Context, saver *StateSaver, config *PostgresRoleState) (string, *PostgresRoleRemote, error) {
	req := postgres.CreateRoleRequest{
		RoleId: config.RoleId,
		Parent: config.Parent,
		Role: postgres.Role{
			Spec: &config.RoleRoleSpec,

			// Output-only fields.
			RoleId:          "",
			CreateTime:      nil,
			Name:            "",
			Parent:          "",
			Status:          nil,
			UpdateTime:      nil,
			ForceSendFields: nil,
		},
		ReplaceExisting: config.ReplaceExisting != nil && *config.ReplaceExisting,
		ForceSendFields: nil,
	}
	start := time.Now()
	waiter, err := r.client.Postgres.CreateRole(ctx, req)
	if err != nil {
		return r.recoverFailedCreate(ctx, saver, config, req, start, err)
	}
	// The name is known before the create operation finishes: record it, so a wait that fails or
	// is interrupted leaves the resource tracked rather than failing the next deploy with "already exists".
	if req.RoleId != "" {
		if err := saver.SaveState(ctx, req.Parent+"/roles/"+req.RoleId, config); err != nil {
			return "", nil, err
		}
	}
	remote, err := r.waitCreated(ctx, waiter)
	if err != nil {
		return "", nil, err
	}
	return remote.Name, remote, nil
}

// waitCreated waits for the create operation of a role that a create request returned.
func (r *ResourcePostgresRole) waitCreated(ctx context.Context, waiter postgres.CreateRoleOperationInterface) (*PostgresRoleRemote, error) {
	result, err := waitCreateOperation(ctx, waiter.Wait)
	if err != nil {
		return nil, err
	}
	return makePostgresRoleRemote(result), nil
}

// recoverFailedCreate handles a create request that failed; see recoverCreate. Role
// creates on a just-created branch are answered with 500 INTERNAL_ERROR now and then, and the
// request may have created the role anyway, so look for it before repeating the request.
func (r *ResourcePostgresRole) recoverFailedCreate(ctx context.Context, saver *StateSaver, config *PostgresRoleState, req postgres.CreateRoleRequest, start time.Time, createErr error) (string, *PostgresRoleRemote, error) {
	if req.RoleId == "" {
		return "", nil, createErr
	}
	// A role found after a replace may predate it, and repeating a replace is safe.
	if req.ReplaceExisting {
		return "", nil, retrySafe(createErr)
	}

	name := req.Parent + "/roles/" + req.RoleId
	remote, err := recoverCreate(ctx, createRecovery[postgres.Role, *PostgresRoleRemote]{
		name:  "role " + name,
		start: start,
		get: func(ctx context.Context) (*postgres.Role, error) {
			return r.client.Postgres.GetRole(ctx, postgres.GetRoleRequest{Name: name})
		},
		createTime:      func(found *postgres.Role) (time.Time, bool) { return sdkTime(found.CreateTime) },
		alreadyExists:   isPostgresAlreadyExists,
		createdByCaller: nil,
		use: func(_ context.Context, found *postgres.Role) (*PostgresRoleRemote, error) {
			return makePostgresRoleRemote(found), nil
		},
		create: func(ctx context.Context) (func() (*PostgresRoleRemote, error), error) {
			waiter, err := r.client.Postgres.CreateRole(ctx, req)
			if err != nil {
				return nil, err
			}
			if err := saver.SaveState(ctx, name, config); err != nil {
				return nil, err
			}
			return func() (*PostgresRoleRemote, error) { return r.waitCreated(ctx, waiter) }, nil
		},
	}, createErr)
	if err != nil {
		return "", nil, err
	}
	return remote.Name, remote, nil
}

func (r *ResourcePostgresRole) DoUpdate(ctx context.Context, _ *StateSaver, id string, config *PostgresRoleState, entry *PlanEntry) (*PostgresRoleRemote, error) {
	// Build update mask from fields that have action="update" in the changes map.
	// Prefix with "spec." because the API expects paths relative to the Role
	// object, not relative to our flattened state type.
	fieldPaths := collectUpdatePathsWithPrefix(entry.Changes, "spec.", nil)

	waiter, err := r.client.Postgres.UpdateRole(ctx, postgres.UpdateRoleRequest{
		Name: id,
		Role: postgres.Role{
			Spec: &config.RoleRoleSpec,

			// Output-only fields.
			RoleId:          "",
			CreateTime:      nil,
			Name:            "",
			Parent:          "",
			Status:          nil,
			UpdateTime:      nil,
			ForceSendFields: nil,
		},
		UpdateMask: fieldmask.FieldMask{
			Paths: fieldPaths,
		},
	})
	if err != nil {
		return nil, err
	}

	result, err := waiter.Wait(ctx)
	if err != nil {
		return nil, err
	}
	return makePostgresRoleRemote(result), nil
}

func (r *ResourcePostgresRole) DoDelete(ctx context.Context, id string, _ *PostgresRoleState) error {
	waiter, err := r.client.Postgres.DeleteRole(ctx, postgres.DeleteRoleRequest{
		Name: id,

		// ReassignOwnedTo is intentionally unset; honoring it would require
		// user-facing config we don't expose, and it would spin up compute to
		// run reassignment SQL.
		ReassignOwnedTo: "",
		ForceSendFields: nil,
	})
	if err != nil {
		return err
	}
	return waiter.Wait(ctx)
}
