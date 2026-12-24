package dresources

import (
	"context"
	"slices"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/common/types/fieldmask"
	sdktime "github.com/databricks/databricks-sdk-go/common/types/time"
	"github.com/databricks/databricks-sdk-go/marshal"
	"github.com/databricks/databricks-sdk-go/service/postgres"
)

// dataApiUpdateMask masks the whole spec. With this mask the API sets every
// field the request carries and keeps the current value of a field it omits,
// so a field removed from the config keeps its last value. Leaf paths would
// reset an omitted field instead, but resetting db_max_rows or
// jwt_role_claim_key that way leaves the Data API unable to serve requests.
var dataApiUpdateMask = []string{"spec"}

// dataApiBoolFields are the spec's bool fields. Status omits a bool that is
// false and was never set, so the remote spec forces them: a missing bool in
// status means false, not unknown.
var dataApiBoolFields = []string{"DbAggregatesEnabled", "ServerTimingEnabled"}

// PostgresDataApiRemote is the return type for DoRead. It embeds
// DataApiDataApiSpec so that all paths in StateType are valid paths in
// RemoteType. GET does not return spec (it is INPUT_ONLY), so the embedded spec
// is filled from status, which reports the configuration in effect.
type PostgresDataApiRemote struct {
	postgres.DataApiDataApiSpec

	Parent string `json:"parent,omitempty"`

	Name       string                         `json:"name,omitempty"`
	Status     *postgres.DataApiDataApiStatus `json:"status,omitempty"`
	CreateTime *sdktime.Time                  `json:"create_time,omitempty"`
	UpdateTime *sdktime.Time                  `json:"update_time,omitempty"`
}

// Custom marshaler needed because embedded DataApiDataApiSpec has its own
// MarshalJSON which would otherwise take over and ignore the additional fields.
func (s *PostgresDataApiRemote) UnmarshalJSON(b []byte) error {
	return marshal.Unmarshal(b, s)
}

func (s PostgresDataApiRemote) MarshalJSON() ([]byte, error) {
	return marshal.Marshal(s)
}

type ResourcePostgresDataApi struct {
	client *databricks.WorkspaceClient
}

// PostgresDataApiState is the Data API's config plus the create operation of a Data API recorded
// before that operation finished (see DoCreate). The config never sets CreateOperation, so the next
// plan schedules an update that clears it, and DoUpdate waits for the operation first. It has no
// remote counterpart.
type PostgresDataApiState struct {
	postgres.DataApiDataApiSpec

	Parent          string `json:"parent"`
	CreateOperation string `json:"create_operation,omitempty"`
}

func (s *PostgresDataApiState) UnmarshalJSON(b []byte) error {
	return marshal.Unmarshal(b, s)
}

func (s PostgresDataApiState) MarshalJSON() ([]byte, error) {
	return marshal.Marshal(s)
}

func (*ResourcePostgresDataApi) New(client *databricks.WorkspaceClient) *ResourcePostgresDataApi {
	return &ResourcePostgresDataApi{client: client}
}

func (*ResourcePostgresDataApi) PrepareState(input *resources.PostgresDataApi) *PostgresDataApiState {
	return &PostgresDataApiState{
		DataApiDataApiSpec: input.DataApiDataApiSpec,
		Parent:             input.Parent,
		CreateOperation:    "",
	}
}

func (*ResourcePostgresDataApi) RemapState(remote *PostgresDataApiRemote) *PostgresDataApiState {
	return &PostgresDataApiState{
		DataApiDataApiSpec: remote.DataApiDataApiSpec,
		Parent:             remote.Parent,
		CreateOperation:    "",
	}
}

func makePostgresDataApiRemote(dataApi *postgres.DataApi) *PostgresDataApiRemote {
	return &PostgresDataApiRemote{
		DataApiDataApiSpec: dataApiSpecFromStatus(dataApi.Status),
		Parent:             dataApi.Parent,
		Name:               dataApi.Name,
		Status:             dataApi.Status,
		CreateTime:         dataApi.CreateTime,
		UpdateTime:         dataApi.UpdateTime,
	}
}

// dataApiSpecFromStatus returns the spec in effect, as reported by status. The
// spec on the resource cannot be used: GET omits it, and the one in an operation
// response leaves out the server defaults.
func dataApiSpecFromStatus(status *postgres.DataApiDataApiStatus) postgres.DataApiDataApiSpec {
	if status == nil {
		var spec postgres.DataApiDataApiSpec
		return spec
	}
	return postgres.DataApiDataApiSpec{
		DbAggregatesEnabled:      status.DbAggregatesEnabled,
		DbExtraSearchPath:        status.DbExtraSearchPath,
		DbMaxRows:                status.DbMaxRows,
		DbSchemas:                status.DbSchemas,
		JwtCacheMaxLifetime:      status.JwtCacheMaxLifetime,
		JwtRoleClaimKey:          status.JwtRoleClaimKey,
		OpenapiMode:              status.OpenapiMode,
		ServerCorsAllowedOrigins: status.ServerCorsAllowedOrigins,
		ServerTimingEnabled:      status.ServerTimingEnabled,
		ForceSendFields:          slices.Clone(dataApiBoolFields),
	}
}

func (r *ResourcePostgresDataApi) DoRead(ctx context.Context, id string) (*PostgresDataApiRemote, error) {
	dataApi, err := r.client.Postgres.GetDataApi(ctx, postgres.GetDataApiRequest{Name: id})
	if err != nil {
		return nil, err
	}
	return makePostgresDataApiRemote(dataApi), nil
}

// DoCreate enables the Data API on the parent database. If it is already
// enabled the API returns ALREADY_EXISTS; adopt it with `bundle deployment bind`.
func (r *ResourcePostgresDataApi) DoCreate(ctx context.Context, config *PostgresDataApiState) (string, *PostgresDataApiRemote, error) {
	waiter, err := r.client.Postgres.CreateDataApi(ctx, postgres.CreateDataApiRequest{
		Parent: config.Parent,
		DataApi: postgres.DataApi{
			Spec: &config.DataApiDataApiSpec,

			// Output-only fields; the parent is carried in the request path.
			CreateTime:      nil,
			Name:            "",
			Parent:          "",
			Status:          nil,
			UpdateTime:      nil,
			ForceSendFields: nil,
		},
	})
	if err != nil {
		return "", nil, err
	}

	// A database has one Data API, named after it, so the name is known before the operation
	// finishes, and a deploy that fails or is killed during the wait leaves it tracked. The next
	// DoUpdate waits for the recorded operation, and applies the spec only if it changed since.
	name := config.Parent + "/data-api"
	partial := *config
	partial.CreateOperation = waiter.Name()
	Progress(ctx, name, &partial, "waiting for its create operation")
	result, err := waitCreateOperation(ctx, waiter.Wait)
	if err != nil {
		return "", nil, err
	}
	remote := makePostgresDataApiRemote(result)
	return remote.Name, remote, nil
}

func (r *ResourcePostgresDataApi) DoUpdate(ctx context.Context, id string, config *PostgresDataApiState, entry *PlanEntry) (*PostgresDataApiRemote, error) {
	if change := entry.Changes["create_operation"]; change != nil {
		// A deploy failed or was killed while it waited for the create's operation (see DoCreate).
		name, _ := change.Old.(string)
		if err := waitPendingOperation(ctx, r.client, name); err != nil {
			return nil, err
		}
		specChanged := false
		for path, c := range entry.Changes {
			specChanged = specChanged || (path != "create_operation" && c.Action != deployplan.Skip)
		}
		if !specChanged {
			return r.DoRead(ctx, id)
		}
	}
	waiter, err := r.client.Postgres.UpdateDataApi(ctx, postgres.UpdateDataApiRequest{
		Name: id,
		DataApi: postgres.DataApi{
			Spec: &config.DataApiDataApiSpec,

			// Output-only fields; the name is carried in the request path.
			CreateTime:      nil,
			Name:            "",
			Parent:          "",
			Status:          nil,
			UpdateTime:      nil,
			ForceSendFields: nil,
		},
		UpdateMask: fieldmask.FieldMask{
			Paths: dataApiUpdateMask,
		},
	})
	if err != nil {
		return nil, err
	}

	result, err := waiter.Wait(ctx)
	if err != nil {
		return nil, err
	}
	return makePostgresDataApiRemote(result), nil
}

// DoDelete disables the Data API. The parent database and its data are not
// affected.
func (r *ResourcePostgresDataApi) DoDelete(ctx context.Context, id string, _ *PostgresDataApiState) error {
	waiter, err := r.client.Postgres.DeleteDataApi(ctx, postgres.DeleteDataApiRequest{
		Name: id,
	})
	if err != nil {
		return err
	}
	return waiter.Wait(ctx)
}
