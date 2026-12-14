package testserver

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"slices"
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

// PipelineList lists the pipelines that match the request's filter in the API's default
// order, by ID, max_results at a time.
func (s *FakeWorkspace) PipelineList(req Request) Response {
	defer s.LockUnlock()()

	matchesName, err := parsePipelineNameFilter(req.URL.Query().Get("filter"))
	if err != nil {
		return Response{
			StatusCode: http.StatusBadRequest,
			Body:       map[string]string{"error_code": "INVALID_PARAMETER_VALUE", "message": err.Error()},
		}
	}

	var statuses []pipelines.PipelineStateInfo
	for _, pipeline := range s.Pipelines {
		if !matchesName(pipeline.Name) {
			continue
		}
		statuses = append(statuses, pipelines.PipelineStateInfo{
			ClusterId:       pipeline.ClusterId,
			CreatorUserName: pipeline.CreatorUserName,
			Health:          pipelines.PipelineStateInfoHealth(pipeline.Health),
			LatestUpdates:   pipeline.LatestUpdates,
			Name:            pipeline.Name,
			PipelineId:      pipeline.PipelineId,
			RunAsUserName:   pipeline.RunAsUserName,
			State:           pipeline.State,
		})
	}
	slices.SortFunc(statuses, func(a, b pipelines.PipelineStateInfo) int {
		return strings.Compare(a.PipelineId, b.PipelineId)
	})

	page, nextPageToken, invalid := pageByOffset(req, statuses, "max_results")
	if invalid != nil {
		return *invalid
	}
	return Response{Body: pipelines.ListPipelinesResponse{Statuses: page, NextPageToken: nextPageToken}}
}

// parsePipelineNameFilter parses the API's name LIKE filter, in which % matches any text and
// _ one character. It rejects the API's other filters, such as notebook=, instead of
// ignoring them.
func parsePipelineNameFilter(filter string) (func(name string) bool, error) {
	if filter == "" {
		return func(string) bool { return true }, nil
	}
	pattern, ok := strings.CutPrefix(filter, "name LIKE '")
	if !ok || !strings.HasSuffix(pattern, "'") {
		return nil, fmt.Errorf("unsupported filter: %s", filter)
	}
	var expr strings.Builder
	expr.WriteString("(?s)^")
	for _, r := range strings.TrimSuffix(pattern, "'") {
		switch r {
		case '%':
			expr.WriteString(".*")
		case '_':
			expr.WriteString(".")
		default:
			expr.WriteString(regexp.QuoteMeta(string(r)))
		}
	}
	expr.WriteString("$")
	return regexp.MustCompile(expr.String()).MatchString, nil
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

// PipelineApplyEnvironment applies the environment of a pipeline, of which the fake keeps no
// state.
func (s *FakeWorkspace) PipelineApplyEnvironment(pipelineId string) Response {
	defer s.LockUnlock()()

	if _, exists := s.Pipelines[pipelineId]; !exists {
		return Response{
			StatusCode: 404,
			Body:       map[string]string{"message": fmt.Sprintf("The specified pipeline %s was not found.", pipelineId)},
		}
	}
	return Response{Body: pipelines.ApplyEnvironmentRequestResponse{}}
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
