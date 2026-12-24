package testserver

import (
	"encoding/json"
	"net/http"

	"github.com/databricks/databricks-sdk-go/service/cleanrooms"
)

func (s *FakeWorkspace) CleanRoomAsset(req Request) Response {
	defer s.LockUnlock()()

	room, name := req.Vars["clean_room"], req.Vars["name"]
	key := cleanRoomAssetKey(room, req.Vars["asset_type"], name)
	revisions, ok := s.CleanRoomAssets[key]
	if !ok {
		return cleanRoomAssetNotFound(room, name)
	}
	if req.Method == http.MethodDelete {
		delete(s.CleanRoomAssets, key)
		return Response{}
	}
	return Response{Body: revisions[len(revisions)-1]}
}

func (s *FakeWorkspace) CleanRoomAssetsList(req Request, name string) Response {
	defer s.LockUnlock()()

	if _, ok := s.CleanRooms[name]; !ok {
		return cleanRoomNotFound(name)
	}
	// List returns only the metadata of the latest revision, without type details.
	var assets []cleanrooms.CleanRoomAsset
	for _, revisions := range listChildren(s.CleanRoomAssets, name+"/") {
		asset := revisions[len(revisions)-1]
		assets = append(assets, cleanrooms.CleanRoomAsset{
			AddedAt:                asset.AddedAt,
			AssetType:              asset.AssetType,
			CleanRoomName:          asset.CleanRoomName,
			Name:                   asset.Name,
			OwnerCollaboratorAlias: asset.OwnerCollaboratorAlias,
			Status:                 asset.Status,
		})
	}
	page, next, invalid := pageAtOffset(req, assets, 100)
	if invalid != nil {
		return *invalid
	}
	return Response{Body: cleanrooms.ListCleanRoomAssetsResponse{
		Assets:        page,
		NextPageToken: next,
	}}
}

func (s *FakeWorkspace) CleanRoomAssetReview(req Request) Response {
	var review cleanrooms.CreateCleanRoomAssetReviewRequest
	if err := json.Unmarshal(req.Body, &review); err != nil {
		return cleanRoomInvalid(err.Error())
	}

	defer s.LockUnlock()()

	room, ok := s.CleanRooms[req.Vars["clean_room"]]
	if !ok {
		return cleanRoomNotFound(req.Vars["clean_room"])
	}
	kind, name := req.Vars["asset_type"], req.Vars["name"]
	key := cleanRoomAssetKey(room.Name, kind, name)
	revisions, ok := s.CleanRoomAssets[key]
	if !ok {
		return cleanRoomAssetNotFound(room.Name, name)
	}
	asset := &revisions[len(revisions)-1]
	notebook, jar := review.NotebookReview, review.JarAnalysisReview
	var etag, latest, decision string
	if (notebook == nil) == (jar == nil) {
		return cleanRoomInvalid("Supply exactly one review")
	}
	switch {
	case kind == "NOTEBOOK_FILE" && asset.Notebook != nil && notebook != nil:
		latest = asset.Notebook.Etag
		etag, decision = notebook.Etag, string(notebook.ReviewState)
	case kind == "JAR_ANALYSIS" && asset.JarAnalysis != nil && jar != nil:
		latest = asset.JarAnalysis.Etag
		etag, decision = jar.Etag, string(jar.ReviewState)
	default:
		return cleanRoomInvalid("Supply one review matching the asset type")
	}
	if etag == "" || etag != latest {
		return cleanRoomInvalid("The etag must match the latest revision")
	}
	if decision != "APPROVED" && decision != "REJECTED" {
		return cleanRoomInvalid("review_state must be APPROVED or REJECTED")
	}

	// Only the local collaborator reviews in this workspace. Its latest review
	// replaces the previous one. Other collaborators' approvals remain pending.
	state := decision
	if decision == "APPROVED" && len(room.RemoteDetailedInfo.Collaborators) > 1 {
		state = "PENDING"
	}
	var result cleanrooms.CreateCleanRoomAssetReviewResponse
	if notebook != nil {
		details := *asset.Notebook
		details.Reviews = []cleanrooms.CleanRoomNotebookReview{{
			Comment:                   notebook.Comment,
			CreatedAtMillis:           req.nowMilli(),
			ReviewState:               notebook.ReviewState,
			ReviewerCollaboratorAlias: room.LocalCollaboratorAlias,
		}}
		details.ReviewState = cleanrooms.CleanRoomNotebookReviewNotebookReviewState(state)
		asset.Notebook = &details
		result.NotebookReviews = details.Reviews
		result.NotebookReviewState = details.ReviewState
	} else {
		details := *asset.JarAnalysis
		details.Reviews = []cleanrooms.CleanRoomJarAnalysisReview{{
			Comment:                   jar.Comment,
			CreatedAtMillis:           req.nowMilli(),
			ReviewState:               jar.ReviewState,
			ReviewerCollaboratorAlias: room.LocalCollaboratorAlias,
		}}
		details.ReviewState = cleanrooms.CleanRoomJarAnalysisReviewJarAnalysisReviewState(state)
		asset.JarAnalysis = &details
		result.JarAnalysisReviews = details.Reviews
		result.JarAnalysisReviewState = details.ReviewState
	}
	return Response{Body: result}
}
