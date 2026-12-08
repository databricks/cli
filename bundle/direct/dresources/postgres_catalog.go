package dresources

import (
	"context"
	"strings"
	"time"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/databricks-sdk-go"
	sdktime "github.com/databricks/databricks-sdk-go/common/types/time"
	"github.com/databricks/databricks-sdk-go/marshal"
	"github.com/databricks/databricks-sdk-go/service/postgres"
)

// PostgresCatalogRemote is the return type for DoRead. It embeds CatalogCatalogSpec so
// that all paths in StateType are valid paths in RemoteType, enabling drift detection
// for spec fields once the backend echoes spec on GET.
type PostgresCatalogRemote struct {
	postgres.CatalogCatalogSpec

	CatalogId string `json:"catalog_id,omitempty"`

	Name       string                         `json:"name,omitempty"`
	Status     *postgres.CatalogCatalogStatus `json:"status,omitempty"`
	Uid        string                         `json:"uid,omitempty"`
	CreateTime *sdktime.Time                  `json:"create_time,omitempty"`
	UpdateTime *sdktime.Time                  `json:"update_time,omitempty"`
}

// Custom marshaler needed because embedded CatalogCatalogSpec has its own MarshalJSON
// which would otherwise take over and ignore the additional fields.
func (s *PostgresCatalogRemote) UnmarshalJSON(b []byte) error {
	return marshal.Unmarshal(b, s)
}

func (s PostgresCatalogRemote) MarshalJSON() ([]byte, error) {
	return marshal.Marshal(s)
}

type ResourcePostgresCatalog struct {
	client *databricks.WorkspaceClient
}

type PostgresCatalogState = resources.PostgresCatalogConfig

func (*ResourcePostgresCatalog) New(client *databricks.WorkspaceClient) *ResourcePostgresCatalog {
	return &ResourcePostgresCatalog{client: client}
}

func (*ResourcePostgresCatalog) PrepareState(input *resources.PostgresCatalog) *PostgresCatalogState {
	return &PostgresCatalogState{
		CatalogId:          input.CatalogId,
		CatalogCatalogSpec: input.CatalogCatalogSpec,
	}
}

func (*ResourcePostgresCatalog) RemapState(remote *PostgresCatalogRemote) *PostgresCatalogState {
	return &PostgresCatalogState{
		CatalogId:          remote.CatalogId,
		CatalogCatalogSpec: remote.CatalogCatalogSpec,
	}
}

// makePostgresCatalogRemote converts the SDK Catalog into the embedded remote shape.
// GET does not echo spec today (only status is returned); the embedded spec fields
// stay at their zero values, and postgres_catalogs.yml suppresses phantom drift via
// ignore_remote_changes with reason spec:input_only.
//
// The user-facing catalog id only appears as the trailing component of
// remote.Name, so we strip the constant "catalogs/" prefix.
func makePostgresCatalogRemote(catalog *postgres.Catalog) *PostgresCatalogRemote {
	var spec postgres.CatalogCatalogSpec
	if catalog.Spec != nil {
		spec = *catalog.Spec
	}
	return &PostgresCatalogRemote{
		CatalogCatalogSpec: spec,
		CatalogId:          strings.TrimPrefix(catalog.Name, "catalogs/"),
		Name:               catalog.Name,
		Status:             catalog.Status,
		Uid:                catalog.Uid,
		CreateTime:         catalog.CreateTime,
		UpdateTime:         catalog.UpdateTime,
	}
}

func (r *ResourcePostgresCatalog) DoRead(ctx context.Context, id string) (*PostgresCatalogRemote, error) {
	catalog, err := r.client.Postgres.GetCatalog(ctx, postgres.GetCatalogRequest{Name: id})
	if err != nil {
		return nil, err
	}
	return makePostgresCatalogRemote(catalog), nil
}

func (r *ResourcePostgresCatalog) DoCreate(ctx context.Context, saver *StateSaver, config *PostgresCatalogState) (string, *PostgresCatalogRemote, error) {
	req := postgres.CreateCatalogRequest{
		CatalogId: config.CatalogId,
		Catalog: postgres.Catalog{
			Spec: &config.CatalogCatalogSpec,

			// Output-only fields.
			CatalogId:       "",
			CreateTime:      nil,
			Name:            "",
			Status:          nil,
			Uid:             "",
			UpdateTime:      nil,
			ForceSendFields: nil,
		},
	}
	start := time.Now()
	waiter, err := r.client.Postgres.CreateCatalog(ctx, req)
	if err != nil {
		return r.recoverFailedCreate(ctx, saver, config, req, start, err)
	}
	// The name is known before the create operation finishes: record it, so a wait that fails or
	// is interrupted leaves the resource tracked rather than failing the next deploy with "already exists".
	if req.CatalogId != "" {
		if err := saver.SaveState(ctx, "catalogs/"+req.CatalogId, config); err != nil {
			return "", nil, err
		}
	}
	remote, err := r.waitCreated(ctx, waiter)
	if err != nil {
		return "", nil, err
	}
	return remote.Name, remote, nil
}

// waitCreated waits for the create operation of a catalog that a create request returned.
func (r *ResourcePostgresCatalog) waitCreated(ctx context.Context, waiter postgres.CreateCatalogOperationInterface) (*PostgresCatalogRemote, error) {
	result, err := waitCreateOperation(ctx, waiter.Wait)
	if err != nil {
		return nil, err
	}
	return makePostgresCatalogRemote(result), nil
}

// recoverFailedCreate handles a create request that failed; see recoverCreate. Catalog
// creates are answered with 500 INTERNAL_ERROR now and then (observed on AWS and GCP, 2026-11),
// and the request may have created the catalog anyway, so look for it before repeating the request.
func (r *ResourcePostgresCatalog) recoverFailedCreate(ctx context.Context, saver *StateSaver, config *PostgresCatalogState, req postgres.CreateCatalogRequest, start time.Time, createErr error) (string, *PostgresCatalogRemote, error) {
	if req.CatalogId == "" {
		return "", nil, createErr
	}

	name := "catalogs/" + req.CatalogId
	remote, err := recoverCreate(ctx, createRecovery[postgres.Catalog, *PostgresCatalogRemote]{
		name:  "catalog " + name,
		start: start,
		get: func(ctx context.Context) (*postgres.Catalog, error) {
			return r.client.Postgres.GetCatalog(ctx, postgres.GetCatalogRequest{Name: name})
		},
		createTime:      func(found *postgres.Catalog) (time.Time, bool) { return sdkTime(found.CreateTime) },
		alreadyExists:   isPostgresAlreadyExists,
		createdByCaller: nil,
		use: func(_ context.Context, found *postgres.Catalog) (*PostgresCatalogRemote, error) {
			return makePostgresCatalogRemote(found), nil
		},
		create: func(ctx context.Context) (func() (*PostgresCatalogRemote, error), error) {
			waiter, err := r.client.Postgres.CreateCatalog(ctx, req)
			if err != nil {
				return nil, err
			}
			if err := saver.SaveState(ctx, name, config); err != nil {
				return nil, err
			}
			return func() (*PostgresCatalogRemote, error) { return r.waitCreated(ctx, waiter) }, nil
		},
	}, createErr)
	if err != nil {
		return "", nil, err
	}
	return remote.Name, remote, nil
}

func (r *ResourcePostgresCatalog) DoDelete(ctx context.Context, id string, _ *PostgresCatalogState) error {
	waiter, err := r.client.Postgres.DeleteCatalog(ctx, postgres.DeleteCatalogRequest{
		Name: id,
	})
	if err != nil {
		return err
	}
	return waiter.Wait(ctx)
}
