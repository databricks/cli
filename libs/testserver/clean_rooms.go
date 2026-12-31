package testserver

import (
	"encoding/json"
	"iter"
	"maps"
	"net/http"
	"slices"

	"github.com/databricks/databricks-sdk-go/service/cleanrooms"
	"github.com/databricks/databricks-sdk-go/service/jobs"
)

// CleanRoomAssetCreate adds an asset to a clean room, as its first revision.
func (s *FakeWorkspace) CleanRoomAssetCreate(req Request, cleanRoom string) Response {
	var asset cleanrooms.CleanRoomAsset
	if err := json.Unmarshal(req.Body, &asset); err != nil {
		return apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE", "Invalid request body: "+err.Error())
	}
	if asset.Name == "" || asset.AssetType == "" {
		return apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE", "name and asset_type are required")
	}

	defer s.LockUnlock()()

	if _, ok := s.CleanRooms[cleanRoom]; !ok {
		return cleanRoomNotFound(cleanRoom)
	}
	key := cleanRoomAssetKey(cleanRoom, string(asset.AssetType), asset.Name)
	if _, ok := s.CleanRoomAssets[key]; ok {
		return apiError(http.StatusConflict, "ALREADY_EXISTS", "Asset "+asset.Name+" already exists in clean room "+cleanRoom)
	}
	asset.CleanRoomName = cleanRoom
	asset.AddedAt = req.nowMilli()
	asset.Status = cleanrooms.CleanRoomAssetStatusEnumActive
	asset = withNewRevisionEtag(s, asset)
	s.CleanRoomAssets[key] = []cleanrooms.CleanRoomAsset{asset}
	return Response{Body: asset}
}

// CleanRoomAssetUpdate replaces the details of an asset with those of the request, as a new
// revision.
func (s *FakeWorkspace) CleanRoomAssetUpdate(req Request, cleanRoom, assetType, name string) Response {
	var asset cleanrooms.CleanRoomAsset
	if err := json.Unmarshal(req.Body, &asset); err != nil {
		return apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE", "Invalid request body: "+err.Error())
	}

	defer s.LockUnlock()()

	key := cleanRoomAssetKey(cleanRoom, assetType, name)
	revisions, ok := s.CleanRoomAssets[key]
	if !ok {
		return cleanRoomAssetNotFound(cleanRoom, name)
	}
	current := revisions[len(revisions)-1]
	asset.CleanRoomName = current.CleanRoomName
	asset.AssetType = current.AssetType
	asset.Name = current.Name
	asset.AddedAt = current.AddedAt
	asset.Status = current.Status
	asset = withNewRevisionEtag(s, asset)
	s.CleanRoomAssets[key] = append(revisions, asset)
	return Response{Body: asset}
}

// CleanRoomAssetRevisionsList lists the revisions of an asset, newest first, as the API
// documents.
func (s *FakeWorkspace) CleanRoomAssetRevisionsList(req Request, cleanRoom, assetType, name string) Response {
	defer s.LockUnlock()()

	revisions, ok := s.CleanRoomAssets[cleanRoomAssetKey(cleanRoom, assetType, name)]
	if !ok {
		return cleanRoomAssetNotFound(cleanRoom, name)
	}
	newestFirst := slices.Clone(revisions)
	slices.Reverse(newestFirst)
	page, nextPageToken, invalid := pageByOffset(req, newestFirst, "page_size")
	if invalid != nil {
		return *invalid
	}
	return Response{Body: cleanrooms.ListCleanRoomAssetRevisionsResponse{Revisions: page, NextPageToken: nextPageToken}}
}

func (s *FakeWorkspace) CleanRoomAssetRevisionGet(cleanRoom, assetType, name, etag string) Response {
	defer s.LockUnlock()()

	revisions, ok := s.CleanRoomAssets[cleanRoomAssetKey(cleanRoom, assetType, name)]
	if !ok {
		return cleanRoomAssetNotFound(cleanRoom, name)
	}
	for _, revision := range revisions {
		if etag != "" && revisionEtag(revision) == etag {
			return Response{Body: revision}
		}
	}
	return apiError(http.StatusNotFound, "RESOURCE_DOES_NOT_EXIST", "Asset "+name+" has no revision "+etag)
}

// CleanRoomNotebookTaskRunsList lists the runs of the clean room's notebooks, which are the
// clean rooms notebook tasks of the job runs.
func (s *FakeWorkspace) CleanRoomNotebookTaskRunsList(req Request, cleanRoom string) Response {
	defer s.LockUnlock()()

	notebookName := req.URL.Query().Get("notebook_name")
	var runs []cleanrooms.CleanRoomNotebookTaskRun
	for run, task := range s.cleanRoomTaskRuns(cleanRoom) {
		notebook := task.CleanRoomsNotebookTask
		if notebookName != "" && notebook.NotebookName != notebookName {
			continue
		}
		runs = append(runs, cleanrooms.CleanRoomNotebookTaskRun{
			NotebookName:           notebook.NotebookName,
			NotebookEtag:           notebook.Etag,
			NotebookJobRunState:    cleanRoomTaskRunState(task),
			CollaboratorJobRunInfo: collaboratorJobRunInfo(run, task),
		})
	}
	page, nextPageToken, invalid := pageByOffset(req, runs, "page_size")
	if invalid != nil {
		return *invalid
	}
	return Response{Body: cleanrooms.ListCleanRoomNotebookTaskRunsResponse{Runs: page, NextPageToken: nextPageToken}}
}

// CleanRoomTaskRunsList lists the task runs of the clean room by executable, which are the
// notebook runs, since the fake runs no JAR analysis.
func (s *FakeWorkspace) CleanRoomTaskRunsList(req Request, cleanRoom string) Response {
	defer s.LockUnlock()()

	query := req.URL.Query()
	var runs []cleanrooms.CleanRoomTaskRun
	for run, task := range s.cleanRoomTaskRuns(cleanRoom) {
		notebook := task.CleanRoomsNotebookTask
		if name := query.Get("name"); name != "" && notebook.NotebookName != name {
			continue
		}
		if taskType := query.Get("task_type"); taskType != "" && taskType != string(cleanrooms.CleanRoomTaskTypeNotebook) {
			continue
		}
		runs = append(runs, cleanrooms.CleanRoomTaskRun{
			Name:                   notebook.NotebookName,
			TaskType:               cleanrooms.CleanRoomTaskTypeNotebook,
			AnalysisDetails:        &cleanrooms.CleanRoomTaskRunCleanRoomTaskAnalysisDetails{Etag: notebook.Etag},
			TaskRunState:           cleanRoomTaskRunState(task),
			CollaboratorJobRunInfo: collaboratorJobRunInfo(run, task),
		})
	}
	page, nextPageToken, invalid := pageByOffset(req, runs, "page_size")
	if invalid != nil {
		return *invalid
	}
	return Response{Body: cleanrooms.ListCleanRoomTaskRunsResponse{Runs: page, NextPageToken: nextPageToken}}
}

// cleanRoomTaskRuns yields the job runs' tasks that ran a notebook of the clean room, in the
// order of the runs' IDs. Callers must hold the workspace lock.
func (s *FakeWorkspace) cleanRoomTaskRuns(cleanRoom string) iter.Seq2[jobs.Run, jobs.RunTask] {
	return func(yield func(jobs.Run, jobs.RunTask) bool) {
		for _, runID := range slices.Sorted(maps.Keys(s.JobRuns)) {
			run := s.JobRuns[runID]
			for _, task := range run.Tasks {
				if task.CleanRoomsNotebookTask == nil || task.CleanRoomsNotebookTask.CleanRoomName != cleanRoom {
					continue
				}
				if !yield(run, task) {
					return
				}
			}
		}
	}
}

func cleanRoomTaskRunState(task jobs.RunTask) *jobs.CleanRoomTaskRunState {
	return &jobs.CleanRoomTaskRunState{
		LifeCycleState: jobs.CleanRoomTaskRunLifeCycleState(task.State.LifeCycleState),
		ResultState:    jobs.CleanRoomTaskRunResultState(task.State.ResultState),
	}
}

func collaboratorJobRunInfo(run jobs.Run, task jobs.RunTask) *cleanrooms.CollaboratorJobRunInfo {
	return &cleanrooms.CollaboratorJobRunInfo{
		CollaboratorJobId:       run.JobId,
		CollaboratorJobRunId:    run.RunId,
		CollaboratorTaskRunId:   task.RunId,
		CollaboratorWorkspaceId: TestWorkspaceID,
	}
}

func cleanRoomAssetKey(cleanRoom, assetType, name string) string {
	return cleanRoom + "/" + assetType + "/" + name
}

// withNewRevisionEtag gives a notebook or a JAR analysis, the assets whose details carry the
// etag of their revision, a new etag.
func withNewRevisionEtag(s *FakeWorkspace, asset cleanrooms.CleanRoomAsset) cleanrooms.CleanRoomAsset {
	if asset.Notebook != nil {
		notebook := *asset.Notebook
		notebook.Etag = s.nextUUID()
		asset.Notebook = &notebook
	}
	if asset.JarAnalysis != nil {
		jarAnalysis := *asset.JarAnalysis
		jarAnalysis.Etag = s.nextUUID()
		asset.JarAnalysis = &jarAnalysis
	}
	return asset
}

func revisionEtag(asset cleanrooms.CleanRoomAsset) string {
	switch {
	case asset.Notebook != nil:
		return asset.Notebook.Etag
	case asset.JarAnalysis != nil:
		return asset.JarAnalysis.Etag
	}
	return ""
}

func cleanRoomAssetNotFound(cleanRoom, name string) Response {
	return apiError(http.StatusNotFound, "RESOURCE_DOES_NOT_EXIST", "Asset "+name+" does not exist in clean room "+cleanRoom)
}
