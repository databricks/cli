package dresources

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/marshal"
	"github.com/databricks/databricks-sdk-go/retries"
	"github.com/databricks/databricks-sdk-go/service/vectorsearch"
)

// deleteIndexTimeout caps the wait for an index deletion to complete.
// In practice deletion finishes in a minute or two, but worst case the
// embedding pipeline shutdown can stretch closer to ten minutes.
const deleteIndexTimeout = 15 * time.Minute

// pendingDeletionTimeout caps how long a create is retried while the backend
// still holds the index name from a preceding delete (see createIndex). Kept
// deliberately short so we fail fast rather than hang for the full
// deleteIndexTimeout: if nightlies still hit the race, raise it then.
const pendingDeletionTimeout = time.Minute

// createIndexTimeout caps the wait for an index to become ready after creation.
// Delta sync indexes do an initial sync from the source table, which can stretch
// out for large tables. Matches the terraform provider's defaultIndexProvisionTimeout.
// https://github.com/databricks/terraform-provider-databricks/blob/c79d82d9582ab6670468bbff303199906d47905f/vectorsearch/resource_vector_search_index.go#L19
const createIndexTimeout = 75 * time.Minute

// VectorSearchIndexState tracks the UUID of the endpoint the index is attached
// to. Without it the planner cannot tell that an index pointing at a deleted
// and recreated endpoint (same name, different UUID) has been orphaned — the
// index still exists by name but its backing endpoint is gone.
type VectorSearchIndexState struct {
	vectorsearch.CreateVectorIndexRequest
	EndpointUuid string `json:"endpoint_uuid,omitempty"`
}

func (s *VectorSearchIndexState) UnmarshalJSON(b []byte) error {
	return marshal.Unmarshal(b, s)
}

func (s VectorSearchIndexState) MarshalJSON() ([]byte, error) {
	return marshal.Marshal(s)
}

// VectorSearchIndexRemote is remote state. endpoint_uuid is looked up from the
// endpoint service since the index API itself doesn't return it.
type VectorSearchIndexRemote struct {
	vectorsearch.VectorIndex
	EndpointUuid string `json:"endpoint_uuid,omitempty"`
}

func (s *VectorSearchIndexRemote) UnmarshalJSON(b []byte) error {
	return marshal.Unmarshal(b, s)
}

func (s VectorSearchIndexRemote) MarshalJSON() ([]byte, error) {
	return marshal.Marshal(s)
}

type ResourceVectorSearchIndex struct {
	client *databricks.WorkspaceClient
}

func (*ResourceVectorSearchIndex) New(client *databricks.WorkspaceClient) *ResourceVectorSearchIndex {
	return &ResourceVectorSearchIndex{client: client}
}

func (*ResourceVectorSearchIndex) PrepareState(input *resources.VectorSearchIndex) *VectorSearchIndexState {
	return &VectorSearchIndexState{
		CreateVectorIndexRequest: input.CreateVectorIndexRequest,
		EndpointUuid:             "",
	}
}

func (*ResourceVectorSearchIndex) RemapState(remote *VectorSearchIndexRemote) *VectorSearchIndexState {
	state := &VectorSearchIndexState{
		DeltaSyncIndexSpec:    nil, // need to remap below
		DirectAccessIndexSpec: remote.DirectAccessIndexSpec,
		IndexSubtype:          remote.IndexSubtype,
		Name:                  remote.Name,
		EndpointName:          remote.EndpointName,
		IndexType:             remote.IndexType,
		PrimaryKey:            remote.PrimaryKey,
		EndpointUuid:          remote.EndpointUuid,
	}
	if remote.DeltaSyncIndexSpec != nil {
		state.DeltaSyncIndexSpec = &vectorsearch.DeltaSyncVectorIndexSpecRequest{
			ColumnsToIndex:          remote.DeltaSyncIndexSpec.ColumnsToIndex,
			ColumnsToSync:           remote.DeltaSyncIndexSpec.ColumnsToSync,
			EmbeddingSourceColumns:  remote.DeltaSyncIndexSpec.EmbeddingSourceColumns,
			EmbeddingVectorColumns:  remote.DeltaSyncIndexSpec.EmbeddingVectorColumns,
			EmbeddingWritebackTable: remote.DeltaSyncIndexSpec.EmbeddingWritebackTable,
			PipelineType:            remote.DeltaSyncIndexSpec.PipelineType,
			SourceTable:             remote.DeltaSyncIndexSpec.SourceTable,
			// ForceSendFields is an SDK marshaling concern (which zero-valued
			// fields to wire-serialize) that has no meaning on the read path.
			// Local config doesn't carry one either, so leave it nil rather
			// than copy whatever the response struct happened to use.
			ForceSendFields: nil,
		}
	}
	return state
}

func (r *ResourceVectorSearchIndex) DoRead(ctx context.Context, id string) (*VectorSearchIndexRemote, error) {
	index, err := r.client.VectorSearchIndexes.GetIndexByIndexName(ctx, id)
	if err != nil {
		return nil, err
	}
	endpointUuid, err := r.lookupEndpointUuid(ctx, index.EndpointName)
	if err != nil {
		return nil, err
	}
	return &VectorSearchIndexRemote{
		VectorIndex:  *index,
		EndpointUuid: endpointUuid,
	}, nil
}

func (r *ResourceVectorSearchIndex) DoCreate(ctx context.Context, config *VectorSearchIndexState) (string, *VectorSearchIndexRemote, error) {
	index, err := r.createIndex(ctx, config.CreateVectorIndexRequest)
	if err != nil {
		return "", nil, err
	}
	// Second API call (also done in DoRead): the index API does not return the
	// endpoint UUID, but we need to persist it in state so a future plan can
	// detect that the endpoint was replaced out-of-band (same name, different
	// UUID -> orphan).
	endpointUuid, err := r.lookupEndpointUuid(ctx, config.EndpointName)
	if err != nil {
		return "", nil, err
	}
	config.EndpointUuid = endpointUuid
	return config.Name, &VectorSearchIndexRemote{VectorIndex: *index, EndpointUuid: endpointUuid}, nil
}

// createIndex calls CreateIndex, retrying while the backend still reports the
// name as pending deletion.
//
// Deleting an index completes in two backend phases: the index first disappears
// from GET, and only later is the name released for reuse. WaitAfterDelete polls
// GET, so it can return as soon as phase one is done and a follow-up CREATE for
// the same name is still rejected with 400 INVALID_PARAMETER_VALUE "currently
// pending deletion". Polling GET cannot close that race because the two phases
// are observed on different endpoints, so the CREATE itself has to be retried.
// The API exposes no DELETING state to poll for instead; remove this once it
// does, or once CREATE queues behind the pending delete rather than failing.
func (r *ResourceVectorSearchIndex) createIndex(ctx context.Context, req vectorsearch.CreateVectorIndexRequest) (*vectorsearch.VectorIndex, error) {
	return retries.Poll(ctx, pendingDeletionTimeout, func() (*vectorsearch.VectorIndex, *retries.Err) {
		index, err := r.client.VectorSearchIndexes.CreateIndex(ctx, req)
		if err == nil {
			return index, nil
		}
		if isIndexPendingDeletion(err) {
			return nil, retries.Continues("index name is still pending deletion, waiting to recreate it")
		}
		return nil, retries.Halt(err)
	})
}

// isIndexPendingDeletion reports whether err is the backend's rejection of an
// operation on an index whose deletion has not fully completed. There is no
// distinct error code for it — the backend returns a generic
// INVALID_PARAMETER_VALUE — so the message has to be matched.
func isIndexPendingDeletion(err error) bool {
	if !errors.Is(err, apierr.ErrInvalidParameterValue) {
		return false
	}
	apiErr, ok := errors.AsType[*apierr.APIError](err)
	return ok && strings.Contains(apiErr.Message, "pending deletion")
}

// No DoUpdate: vector search indexes have no update API. All SDK fields are
// declared in vector_search_indexes.yml under recreate_on_changes or ignore_remote_changes.
// If a future SDK bump adds a new field that isn't classified, the framework
// rejects the resulting Update plan at bundle_plan.go (see also the reflection
// test in vector_search_index_test.go which catches it earlier at unit-test time).

func (r *ResourceVectorSearchIndex) DoDelete(ctx context.Context, id string, _ *VectorSearchIndexState) error {
	return r.client.VectorSearchIndexes.DeleteIndexByIndexName(ctx, id)
}

// WaitAfterCreate polls GetIndex until Status.Ready=true. CreateIndex returns
// immediately with metadata of an index whose embedding pipeline is still
// provisioning; queries against an index that isn't ready fail. Blocking here
// lets dependent resources (and the next plan) see a usable index.
func (r *ResourceVectorSearchIndex) WaitAfterCreate(ctx context.Context, id string, config *VectorSearchIndexState) (*VectorSearchIndexRemote, error) {
	index, err := retries.Poll(ctx, createIndexTimeout, func() (*vectorsearch.VectorIndex, *retries.Err) {
		idx, getErr := r.client.VectorSearchIndexes.GetIndexByIndexName(ctx, id)
		if getErr != nil {
			return nil, retries.Halt(getErr)
		}
		// The initial sync failed: the index stays not ready until someone fixes the
		// source and triggers a sync, so polling on would only run out the timeout.
		if idx.Status != nil && idx.Status.DetailedState == vectorsearch.IndexStatusOfflineFailed {
			return nil, retries.Halt(indexFailedError(id, idx.Status))
		}
		if idx.Status == nil || !idx.Status.Ready {
			msg := "index is still provisioning"
			if idx.Status != nil && idx.Status.Message != "" {
				msg = idx.Status.Message
			}
			return nil, retries.Continues(msg)
		}
		return idx, nil
	})
	if err != nil {
		return nil, err
	}
	return &VectorSearchIndexRemote{VectorIndex: *index, EndpointUuid: config.EndpointUuid}, nil
}

// NeedsWaiting reports an index that is still provisioning, which WaitAfterCreate waits out. An
// index that is not ready for another reason (offline, or its sync failed) stays so until someone
// fixes it, so it is not waited for.
func (*ResourceVectorSearchIndex) NeedsWaiting(remote *VectorSearchIndexRemote) bool {
	status := remote.Status
	return status == nil || (!status.Ready && strings.HasPrefix(string(status.DetailedState), "PROVISIONING"))
}

// indexFailedError reports a failed index. The reason is in failed_status when the
// backend fills it, otherwise only in status.message.
func indexFailedError(id string, status *vectorsearch.VectorIndexStatus) error {
	msg := status.Message
	if status.FailedStatus != nil && status.FailedStatus.ErrorMessage != "" {
		msg = status.FailedStatus.ErrorMessage
	}
	if msg == "" {
		return fmt.Errorf("vector search index %s is %s", id, status.DetailedState)
	}
	return fmt.Errorf("vector search index %s is %s: %s", id, status.DetailedState, msg)
}

// WaitAfterDelete polls GetIndex until the index is gone. The DELETE call is
// asynchronous, so without this a `bundle destroy` would report success while
// the index is still being torn down. The framework calls this after dropping
// state (so a wait-time failure leaves the bundle consistent) and maps the
// terminal NotFound to success (see Adapter.WaitAfterDelete).
//
// This does NOT on its own make a recreate safe: the name is released after the
// index disappears from GET, so createIndex retries the CREATE for the rest.
func (r *ResourceVectorSearchIndex) WaitAfterDelete(ctx context.Context, id string) error {
	_, err := retries.Poll[struct{}](ctx, deleteIndexTimeout, func() (*struct{}, *retries.Err) {
		_, getErr := r.client.VectorSearchIndexes.GetIndexByIndexName(ctx, id)
		if getErr != nil {
			return nil, retries.Halt(getErr)
		}
		return nil, retries.Continues("index still exists, waiting for deletion to complete")
	})
	return err
}

// OverrideChangeDesc classifies endpoint_uuid drift: Recreate when the saved
// UUID differs from what's currently attached to the endpoint name, Skip
// otherwise. endpoint_uuid is never present in config, so without Skip a
// synthetic diff between empty newState and populated saved state would
// otherwise leak into the plan.
//
// Unlike vector_search_endpoint, this intentionally does NOT require
// remoteUuid != "". An empty remoteUuid here is the orphan signal: the index
// still exists by name but its backing endpoint has been deleted out-of-band.
// lookupEndpointUuid distinguishes this (404 -> "") from transient errors
// (propagated through DoRead/DoCreate), so reaching this branch with empty
// remoteUuid unambiguously means the endpoint is gone.
func (*ResourceVectorSearchIndex) OverrideChangeDesc(_ context.Context, path *structpath.PathNode, change *ChangeDesc, remote *VectorSearchIndexRemote) error {
	if path.String() != "endpoint_uuid" {
		return nil
	}
	savedUuid, _ := change.Old.(string)
	var remoteUuid string
	if remote != nil {
		remoteUuid = remote.EndpointUuid
	}
	if savedUuid != "" && savedUuid != remoteUuid {
		change.Action = deployplan.Recreate
		change.Reason = "endpoint replaced out-of-band"
	} else {
		change.Action = deployplan.Skip
		change.Reason = "state-only field"
	}
	return nil
}

// lookupEndpointUuid returns the current UUID of the endpoint with the given
// name. A 404 is converted to ("", nil) so the caller can distinguish a
// genuinely missing endpoint (the orphan signal) from a transient or
// permission error, which is propagated.
func (r *ResourceVectorSearchIndex) lookupEndpointUuid(ctx context.Context, endpointName string) (string, error) {
	if endpointName == "" {
		return "", nil
	}
	info, err := r.client.VectorSearchEndpoints.GetEndpointByEndpointName(ctx, endpointName)
	if err != nil {
		if apierr.IsMissing(err) {
			return "", nil
		}
		return "", fmt.Errorf("looking up vector search endpoint %q: %w", endpointName, err)
	}
	return info.Id, nil
}
