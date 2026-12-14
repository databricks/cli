package testserver

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/databricks/databricks-sdk-go/service/pipelines"
)

func (s *FakeWorkspace) PipelineGet(pipelineId string) Response {
	defer s.LockUnlock()()

	value, ok := s.Pipelines[pipelineId]
	if !ok {
		return Response{
			StatusCode: 404,
			Body:       map[string]string{"message": fmt.Sprintf("The specified pipeline %s was not found.", pipelineId)},
		}
	}
	return Response{
		Body: value,
	}
}

func (s *FakeWorkspace) PipelineCreate(req Request) Response {
	defer s.LockUnlock()()

	spec := pipelines.PipelineSpec{}
	err := json.Unmarshal(req.Body, &spec)
	if err != nil {
		return Response{
			Body:       fmt.Sprintf("cannot unmarshal request body: %s", err),
			StatusCode: 400,
		}
	}

	// Unity Catalog requires target_schema_name to be a single schema segment, so a
	// dotted catalog.schema value is rejected; the catalog belongs in the separate
	// catalog field. Only the dot trips this check, but the backend's canned error
	// also lists dashes and other characters as invalid.
	if strings.Contains(spec.Target, ".") {
		return Response{
			StatusCode: 400,
			Body: map[string]string{
				"error_code": "INVALID_PARAMETER_VALUE",
				"message":    fmt.Sprintf("CreatePipeline target_schema_name %q is not a valid name. Valid names must contain only alphanumeric characters and underscores, and cannot contain spaces, periods, forward slashes, or control characters.", spec.Target),
			},
		}
	}

	var r pipelines.GetPipelineResponse
	r.Spec = &spec

	// parameters is not on PipelineSpec (only on CreatePipeline), so the decode above
	// drops it. The backend echoes it on GetPipelineResponse.Parameters; mirror that
	// here, else a re-read misses it and the CLI plans a perpetual update.
	var create pipelines.CreatePipeline
	if err := json.Unmarshal(req.Body, &create); err != nil {
		return Response{
			Body:       fmt.Sprintf("cannot unmarshal request body: %s", err),
			StatusCode: 400,
		}
	}
	r.Parameters = create.Parameters
	if response := validatePipelineRunAs(create.RunAs); response != nil {
		return *response
	}

	pipelineId := nextUUID()
	r.PipelineId = pipelineId
	r.CreatorUserName = "tester@databricks.com"
	r.LastModified = nowMilli()
	r.Name = r.Spec.Name
	// run_as is on CreatePipeline, not PipelineSpec, so the spec decode drops it. The backend
	// echoes it top-level on GetPipelineResponse.RunAs; mirror that so a re-read is faithful.
	if create.RunAs != nil {
		r.RunAs = create.RunAs
	}
	r.RunAsUserName = "tester@databricks.com"
	r.State = "IDLE"
	r.EffectivePublishingMode = pipelines.PublishingModeDefaultPublishingMode

	setSpecDefaults(&spec, pipelineId)
	s.Pipelines[pipelineId] = r

	return Response{
		Body: pipelines.CreatePipelineResponse{
			PipelineId: pipelineId,
		},
	}
}

// validatePipelineRunAs mirrors the Pipelines API rejecting, on create and edit, a run_as with no
// identity, e.g. run_as: {} in the bundle.
func validatePipelineRunAs(runAs *pipelines.RunAs) *Response {
	if runAs == nil || runAs.UserName != "" || runAs.ServicePrincipalName != "" || runAs.GroupName != "" {
		return nil
	}
	return &Response{
		StatusCode: 400,
		Body: map[string]string{
			"error_code": "INVALID_PARAMETER_VALUE",
			"message":    "run_as object must have user_name, service_principal_name or group_name fields filled.",
		},
	}
}

func setSpecDefaults(spec *pipelines.PipelineSpec, pipelineId string) {
	spec.Id = pipelineId
	// If the pipeline definition does not specify a catalog, it switches to Hive metastore mode
	// and if the storage location is not specified, API automatically generates a storage location
	// (ref: https://docs.databricks.com/gcp/en/dlt/hive-metastore#specify-a-storage-location)
	if spec.Storage == "" && spec.Catalog == "" {
		spec.Storage = "dbfs:/pipelines/" + pipelineId
	}
	// Lakeflow Connect fills in the staging location when it is omitted: the pipeline's
	// destination catalog/schema plus a volume named after the pipeline id, so the config
	// can never match it. See DataStagingOptions.VolumeName in the SDK. The volume is
	// created in the destination catalog, so there is nothing to fill in without one.
	if spec.IngestionDefinition != nil && spec.IngestionDefinition.DataStagingOptions == nil && spec.Catalog != "" {
		spec.IngestionDefinition.DataStagingOptions = &pipelines.DataStagingOptions{
			CatalogName: spec.Catalog,
			SchemaName:  spec.Schema,
			VolumeName:  "__databricks_ingestion_gateway_staging_data-" + pipelineId,
		}
	}
}

func (s *FakeWorkspace) PipelineUpdate(req Request, pipelineId string) Response {
	defer s.LockUnlock()()

	var spec pipelines.PipelineSpec
	err := json.Unmarshal(req.Body, &spec)
	if err != nil {
		return Response{
			Body:       fmt.Sprintf("internal error: %s", err),
			StatusCode: 400,
		}
	}

	item, exists := s.Pipelines[pipelineId]
	if !exists {
		return Response{
			StatusCode: 404,
		}
	}

	// parameters is on EditPipeline, not PipelineSpec; round-trip it like
	// PipelineCreate does.
	var edit pipelines.EditPipeline
	if err := json.Unmarshal(req.Body, &edit); err != nil {
		return Response{
			Body:       fmt.Sprintf("internal error: %s", err),
			StatusCode: 400,
		}
	}

	if response := validatePipelineRunAs(edit.RunAs); response != nil {
		return *response
	}

	item.Spec = &spec
	item.Parameters = edit.Parameters
	// The backend echoes the spec name on GetPipelineResponse.Name; mirror that so a
	// rename is reflected on the next read.
	item.Name = spec.Name
	// run_as is on EditPipeline, not PipelineSpec; keep it in sync like Parameters so an edit
	// that changes run_as is reflected on the next read (matches cloud top-level echo).
	if edit.RunAs != nil {
		item.RunAs = edit.RunAs
	}
	setSpecDefaults(&spec, pipelineId)
	s.Pipelines[pipelineId] = item

	return Response{}
}

func (s *FakeWorkspace) PipelineStartUpdate(req Request, pipelineId string) Response {
	defer s.LockUnlock()()

	_, exists := s.Pipelines[pipelineId]
	if !exists {
		return Response{
			StatusCode: 404,
			Body:       map[string]string{"message": fmt.Sprintf("The specified pipeline %s was not found.", pipelineId)},
		}
	}

	var start pipelines.StartUpdate
	if err := json.Unmarshal(req.Body, &start); err != nil {
		return Response{
			Body:       fmt.Sprintf("cannot unmarshal request body: %s", err),
			StatusCode: 400,
		}
	}

	updateId := nextUUID()
	// GetUpdate echoes selectors; the execution engine resolves paths to tables.
	s.PipelineUpdates[updateId] = pipelines.UpdateInfo{
		UpdateId:                   updateId,
		State:                      pipelines.UpdateInfoStateCompleted,
		FullRefresh:                start.FullRefresh,
		RefreshSelection:           start.RefreshSelection,
		FullRefreshSelection:       start.FullRefreshSelection,
		RefreshSelectionByPath:     start.RefreshSelectionByPath,
		FullRefreshSelectionByPath: start.FullRefreshSelectionByPath,
	}

	return Response{
		Body: pipelines.StartUpdateResponse{
			UpdateId: updateId,
		},
	}
}

func (s *FakeWorkspace) PipelineEvents(pipelineId string) Response {
	defer s.LockUnlock()()

	_, exists := s.Pipelines[pipelineId]
	if !exists {
		return Response{
			StatusCode: 404,
			Body:       map[string]string{"message": fmt.Sprintf("The specified pipeline %s was not found.", pipelineId)},
		}
	}

	return Response{
		Body: map[string]any{
			"events": []pipelines.PipelineEvent{},
		},
	}
}

func (s *FakeWorkspace) PipelineGetUpdate(pipelineId, updateId string) Response {
	defer s.LockUnlock()()

	_, exists := s.Pipelines[pipelineId]
	if !exists {
		return Response{
			StatusCode: 404,
			Body:       map[string]string{"message": fmt.Sprintf("The specified pipeline %s was not found.", pipelineId)},
		}
	}

	// Check if the update exists
	update, updateExists := s.PipelineUpdates[updateId]
	if !updateExists {
		return Response{
			StatusCode: 404,
			Body:       map[string]string{"message": fmt.Sprintf("The specified update %s was not found.", updateId)},
		}
	}

	return Response{
		Body: pipelines.GetUpdateResponse{
			Update: &update,
		},
	}
}

func (s *FakeWorkspace) PipelineStop(pipelineId string) Response {
	defer s.LockUnlock()()

	_, exists := s.Pipelines[pipelineId]
	if !exists {
		return Response{
			StatusCode: 404,
			Body:       map[string]string{"message": fmt.Sprintf("The specified pipeline %s was not found.", pipelineId)},
		}
	}

	return Response{
		Body: pipelines.GetPipelineResponse{
			PipelineId: pipelineId,
			State:      pipelines.PipelineStateIdle,
		},
	}
}

// The server's default and maximum ListGraphElements page size.
const pipelineGraphMaxPageSize = 50

func pipelineGraphKey(pipelineId, updateId string) string {
	return pipelineId + "/" + updateId
}

func pipelineGraphError(statusCode int, errorCode, message string) Response {
	return Response{
		StatusCode: statusCode,
		Body:       map[string]string{"error_code": errorCode, "message": message},
	}
}

// PipelineGraphRecord stores the graph of an update, as the pipeline would
// when the update finishes. The fake has no execution engine to derive one.
func (s *FakeWorkspace) PipelineGraphRecord(req Request) Response {
	var body pipelines.ListGraphElementsResponse
	if err := json.Unmarshal(req.Body, &body); err != nil {
		return pipelineGraphError(400, "INVALID_PARAMETER_VALUE", fmt.Sprintf("cannot unmarshal request body: %s", err))
	}

	defer s.LockUnlock()()
	s.PipelineGraphs[pipelineGraphKey(req.Vars["pipeline_id"], req.Vars["update_id"])] = body.GraphElements
	return Response{Body: map[string]any{}}
}

// PipelineListGraphElements pages through a recorded graph. The page token is
// the offset of the next element.
func (s *FakeWorkspace) PipelineListGraphElements(req Request) Response {
	query := req.URL.Query()
	pageSize := pipelineGraphMaxPageSize
	if v := query.Get("page_size"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			return pipelineGraphError(400, "INVALID_PARAMETER_VALUE", "Invalid page size. The page size must be positive.")
		}
		// Larger page sizes are capped, not rejected.
		pageSize = min(n, pipelineGraphMaxPageSize)
	}

	defer s.LockUnlock()()
	updateId := req.Vars["update_id"]
	elements, ok := s.PipelineGraphs[pipelineGraphKey(req.Vars["pipeline_id"], updateId)]
	if !ok {
		// The real server answers RESOURCE_DOES_NOT_EXIST for an unknown update.
		// Updates the fake doesn't know may come from test stubs, so every
		// update without a recorded graph is treated as not ready.
		return pipelineGraphError(404, "NOT_FOUND", fmt.Sprintf("GRAPH_NOT_READY: The graph of update %s is not available.", updateId))
	}

	offset := 0
	if v := query.Get("page_token"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 || n > len(elements) {
			return pipelineGraphError(400, "INVALID_PARAMETER_VALUE", "Invalid page token.")
		}
		offset = n
	}

	end := min(offset+pageSize, len(elements))
	resp := pipelines.ListGraphElementsResponse{GraphElements: elements[offset:end]}
	if end < len(elements) {
		resp.NextPageToken = strconv.Itoa(end)
	}
	return Response{Body: resp}
}
