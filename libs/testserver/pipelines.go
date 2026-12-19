package testserver

import (
	"cmp"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"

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

// PipelineList lists the pipelines. Of the filters the Pipelines API supports, it implements
// "name LIKE '<pattern>'", with % and _ as wildcards, and rejects others. It pages them in
// the order of their IDs, max_results at a time.
func (s *FakeWorkspace) PipelineList(req Request) Response {
	defer s.LockUnlock()()

	var match *regexp.Regexp
	if filter := req.URL.Query().Get("filter"); filter != "" {
		m := pipelineNameFilter().FindStringSubmatch(filter)
		if m == nil {
			return apiError(400, "INVALID_PARAMETER_VALUE",
				"unsupported filter in the test server: "+filter)
		}
		var pattern strings.Builder
		for _, r := range strings.ReplaceAll(m[1], "''", "'") {
			switch r {
			case '%':
				pattern.WriteString(".*")
			case '_':
				pattern.WriteString(".")
			default:
				pattern.WriteString(regexp.QuoteMeta(string(r)))
			}
		}
		match = regexp.MustCompile("(?s)^" + pattern.String() + "$")
	}

	statuses := make([]pipelines.PipelineStateInfo, 0, len(s.Pipelines))
	for _, p := range s.Pipelines {
		if match != nil && !match.MatchString(p.Name) {
			continue
		}
		statuses = append(statuses, pipelines.PipelineStateInfo{
			CreatorUserName: p.CreatorUserName,
			Name:            p.Name,
			PipelineId:      p.PipelineId,
			RunAsUserName:   p.RunAsUserName,
			State:           p.State,
		})
	}
	slices.SortFunc(statuses, func(a, b pipelines.PipelineStateInfo) int { return strings.Compare(a.PipelineId, b.PipelineId) })

	page, nextPageToken, invalid := pageByOffset(req, statuses, "max_results")
	if invalid != nil {
		return *invalid
	}
	return Response{Body: pipelines.ListPipelinesResponse{Statuses: page, NextPageToken: nextPageToken}}
}

// pipelineNameFilter matches the name filter; a quote in the value is doubled.
var pipelineNameFilter = sync.OnceValue(func() *regexp.Regexp {
	return regexp.MustCompile(`^name LIKE '((?:[^']|'')*)'$`)
})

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
		return apiError(400, "INVALID_PARAMETER_VALUE",
			fmt.Sprintf("CreatePipeline target_schema_name %q is not a valid name. Valid names must contain only alphanumeric characters and underscores, and cannot contain spaces, periods, forward slashes, or control characters.", spec.Target))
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

	// Like the Pipelines API, reject a name another pipeline has unless allow_duplicate_names is set.
	// Pipelines in a workspace folder (parent_path) are checked by the folder instead.
	if !create.AllowDuplicateNames && spec.ParentPath == "" && spec.Name != "" {
		for _, p := range s.Pipelines {
			if p.Name == spec.Name {
				return apiError(409, "RESOURCE_CONFLICT",
					fmt.Sprintf("The pipeline name '%s' is already used by another pipeline. This check can be skipped by setting `allow_duplicate_names = true` in the request.", spec.Name))
			}
		}
	}

	pipelineId := nextUUID()
	r.PipelineId = pipelineId
	r.CreatorUserName = userForToken(req.Token).UserName
	r.LastModified = nowMilli()
	r.Name = r.Spec.Name
	// run_as is on CreatePipeline, not PipelineSpec, so the spec decode drops it. The backend
	// echoes it top-level on GetPipelineResponse.RunAs; mirror that so a re-read is faithful.
	if create.RunAs != nil {
		r.RunAs = create.RunAs
	}
	r.RunAsUserName = pipelineRunAsUserName(r.RunAs, r.CreatorUserName)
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
	resp := apiError(400, "INVALID_PARAMETER_VALUE",
		"run_as object must have user_name, service_principal_name or group_name fields filled.")
	return &resp
}

// pipelineRunAsUserName returns what the Pipelines API reports as run_as_user_name: the user or
// service principal (its application ID) that run_as names, else the creator. A group in run_as
// is not modeled and leaves the creator.
func pipelineRunAsUserName(runAs *pipelines.RunAs, creator string) string {
	if runAs == nil {
		return creator
	}
	return cmp.Or(runAs.UserName, runAs.ServicePrincipalName, creator)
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
	// The backend stores channel and edition as canonical upper-case enums (CURRENT/PREVIEW,
	// CORE/PRO/ADVANCED) and catalog as a lower-case UC identifier, normalizing whatever case
	// the request used. A deploy that sends a different case then reads back the canonical
	// value; without case-insensitive diffing this drifts on every plan. Mirror that here.
	spec.Channel = strings.ToUpper(spec.Channel)
	spec.Edition = strings.ToUpper(spec.Edition)
	spec.Catalog = strings.ToLower(spec.Catalog)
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
	item.RunAsUserName = pipelineRunAsUserName(item.RunAs, item.CreatorUserName)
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
		PipelineId:                 pipelineId,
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
	if !updateExists || update.PipelineId != pipelineId {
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

func pipelineGraphKey(pipelineId, updateId string) string {
	return pipelineId + "/" + updateId
}

// PipelineGraphRecord records the graph of an update, as a pipeline does when the update
// finishes, since the fake has no engine to derive it from the pipeline's source.
func (s *FakeWorkspace) PipelineGraphRecord(req Request) Response {
	defer s.LockUnlock()()

	pipelineId, updateId := req.Vars["pipeline_id"], req.Vars["update_id"]
	if _, exists := s.Pipelines[pipelineId]; !exists {
		return Response{
			StatusCode: 404,
			Body: map[string]string{
				"message": fmt.Sprintf("The specified pipeline %s was not found.", pipelineId),
			},
		}
	}

	var graph pipelines.ListGraphElementsResponse
	if err := json.Unmarshal(req.Body, &graph); err != nil {
		return Response{
			Body:       fmt.Sprintf("cannot unmarshal request body: %s", err),
			StatusCode: 400,
		}
	}
	s.PipelineGraphs[pipelineGraphKey(pipelineId, updateId)] = graph.GraphElements
	return Response{Body: map[string]any{}}
}

// PipelineListGraphElements pages through the graph recorded for an update, page_size
// elements at a time. Tests stub the listing of updates, which the fake doesn't model,
// so it serves a recorded graph for any update ID. Without one, it answers not found
// for an update the pipeline didn't start, and GRAPH_NOT_READY for one it did.
func (s *FakeWorkspace) PipelineListGraphElements(req Request) Response {
	defer s.LockUnlock()()

	pipelineId, updateId := req.Vars["pipeline_id"], req.Vars["update_id"]
	if _, exists := s.Pipelines[pipelineId]; !exists {
		return Response{
			StatusCode: 404,
			Body: map[string]string{
				"message": fmt.Sprintf("The specified pipeline %s was not found.", pipelineId),
			},
		}
	}

	elements, ok := s.PipelineGraphs[pipelineGraphKey(pipelineId, updateId)]
	if !ok {
		update, exists := s.PipelineUpdates[updateId]
		if !exists || update.PipelineId != pipelineId {
			return Response{
				StatusCode: 404,
				Body: map[string]string{
					"message": fmt.Sprintf("The specified update %s was not found.", updateId),
				},
			}
		}
		// The status and the reason token that starts the message are those the API
		// documents for ListGraphElements; the rest of the message is assumed, since no
		// workspace was checked.
		return apiError(404, "NOT_FOUND",
			fmt.Sprintf("GRAPH_NOT_READY: The graph of update %s is not available.", updateId))
	}

	page, nextPageToken, invalid := pageByOffset(req, elements, "page_size")
	if invalid != nil {
		return *invalid
	}
	return Response{Body: pipelines.ListGraphElementsResponse{
		GraphElements: page,
		NextPageToken: nextPageToken,
	}}
}
