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

func (r *ResourcePostgresCatalog) DoCreate(ctx context.Context, config *PostgresCatalogState) (string, *PostgresCatalogRemote, error) {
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
		return r.recoverFailedCreate(ctx, req, config, start, err)
	}
	remote, err := r.waitCreated(ctx, req, config, waiter)
	if err != nil {
		return "", nil, err
	}
	return remote.Name, remote, nil
}

// waitCreated waits for the create operation of a catalog that a create request returned.
func (r *ResourcePostgresCatalog) waitCreated(ctx context.Context, req postgres.CreateCatalogRequest, config *PostgresCatalogState, waiter postgres.CreateCatalogOperationInterface) (*PostgresCatalogRemote, error) {
	// Recorded before the wait when the bundle chose the id, so a deploy that fails or is killed
	// during it leaves the resource tracked; otherwise the backend assigns the id, and there is
	// nothing to record until the operation returns it.
	if req.CatalogId != "" {
		Progress(ctx, "catalogs/"+req.CatalogId, config, "waiting for its create operation")
	}
	result, err := waitCreateOperation(ctx, waiter.Wait)
	if err != nil {
		return nil, err
	}
	return makePostgresCatalogRemote(result), nil
}

// foundPostgresCatalog is a postgres catalog with the create time and creator of the Unity Catalog
// catalog it registers, which the Postgres API does not return (observed on AWS, 2026-12).
type foundPostgresCatalog struct {
	catalog   *postgres.Catalog
	createdAt int64
	createdBy string
}

// recoverFailedCreate handles a create request that failed; see recoverCreate. Catalog
// creates are answered with 500 INTERNAL_ERROR (observed on AWS and GCP, 2026-11) and 504
// DEADLINE_EXCEEDED (observed on Azure, 2026-12) now and then, and the request may have created the
// catalog anyway, so look for it before repeating the request. The catalog id is the Unity Catalog
// catalog name, unique in the metastore.
func (r *ResourcePostgresCatalog) recoverFailedCreate(ctx context.Context, req postgres.CreateCatalogRequest, config *PostgresCatalogState, start time.Time, createErr error) (string, *PostgresCatalogRemote, error) {
	if req.CatalogId == "" {
		return "", nil, createErr
	}

	name := "catalogs/" + req.CatalogId
	remote, err := recoverCreate(ctx, createRecovery[foundPostgresCatalog, *PostgresCatalogRemote]{
		name:  "catalog " + name,
		start: start,
		get: func(ctx context.Context) (*foundPostgresCatalog, error) {
			pgCatalog, err := r.client.Postgres.GetCatalog(ctx, postgres.GetCatalogRequest{Name: name})
			if err != nil {
				return nil, err
			}
			createdAt, createdBy, err := onlineCatalogCreation(ctx, r.client, req.CatalogId)
			if err != nil {
				return nil, err
			}
			return &foundPostgresCatalog{catalog: pgCatalog, createdAt: createdAt, createdBy: createdBy}, nil
		},
		createTime:    func(found *foundPostgresCatalog) (time.Time, bool) { return unixMilliTime(found.createdAt) },
		alreadyExists: isAlreadyExistsOrBadRequest,
		createdBy:     func(found *foundPostgresCatalog) string { return found.createdBy },
		use: func(_ context.Context, found *foundPostgresCatalog) (*PostgresCatalogRemote, error) {
			return makePostgresCatalogRemote(found.catalog), nil
		},
		create: func(ctx context.Context) (func() (*PostgresCatalogRemote, error), error) {
			waiter, err := r.client.Postgres.CreateCatalog(ctx, req)
			if err != nil {
				return nil, err
			}
			return func() (*PostgresCatalogRemote, error) { return r.waitCreated(ctx, req, config, waiter) }, nil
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
