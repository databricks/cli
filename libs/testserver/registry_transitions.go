package testserver

import (
	"slices"

	"github.com/databricks/databricks-sdk-go/service/ml"
)

func validModelStage(stage string) bool {
	switch stage {
	case "None", "Staging", "Production", "Archived":
		return true
	}
	return false
}

func (m *registryModel) transition(v *registryVersion, stage string, archive bool) {
	if archive {
		for _, other := range m.versions {
			if other.CurrentStage == stage {
				other.CurrentStage = "Archived"
			}
		}
	}
	v.CurrentStage = stage
	v.requests = slices.DeleteFunc(v.requests, func(r ml.Activity) bool {
		return r.ToStage == stage
	})
}

func transitionStage(
	req Request, body ml.TransitionModelVersionStageDatabricks,
) Response {
	s := req.Workspace
	v, missing := s.registryVersion(body.Name, body.Version)
	if missing != nil {
		return *missing
	}
	if !validModelStage(body.Stage) {
		return apiError(400, "INVALID_PARAMETER_VALUE", "Invalid stage: "+body.Stage)
	}
	s.ModelRegistryModels[v.Name].transition(v, body.Stage, body.ArchiveExistingVersions)
	return Response{Body: ml.TransitionStageResponse{
		ModelVersionDatabricks: &ml.ModelVersionDatabricks{
			Name:         v.Name,
			Version:      v.Version,
			CurrentStage: v.CurrentStage,
			Status:       ml.Status(v.Status),
			Description:  v.Description,
			RunId:        v.RunId,
			RunLink:      v.RunLink,
			Source:       v.Source,
			Tags:         v.Tags,
			OpenRequests: v.requests,
		},
	}}
}

func createTransitionRequest(req Request, body ml.CreateTransitionRequest) Response {
	v, missing := req.Workspace.registryVersion(body.Name, body.Version)
	if missing != nil {
		return *missing
	}
	if !validModelStage(body.Stage) {
		return apiError(400, "INVALID_PARAMETER_VALUE", "Invalid stage: "+body.Stage)
	}
	creator := userForToken(req.Token).UserName
	for _, r := range v.requests {
		if r.UserId == creator && r.ToStage == body.Stage {
			return apiError(409, "RESOURCE_ALREADY_EXISTS",
				"A request already exists for this stage.")
		}
	}
	r := ml.Activity{
		ActivityType: ml.ActivityTypeRequestedTransition,
		Id:           req.Workspace.nextUUID(),
		FromStage:    v.CurrentStage,
		ToStage:      body.Stage,
		Comment:      body.Comment,
		UserId:       creator,
	}
	v.requests = append(v.requests, r)
	return Response{Body: ml.CreateTransitionRequestResponse{Request: &ml.TransitionRequest{
		UserId:  r.UserId,
		Comment: r.Comment,
		ToStage: r.ToStage,
	}}}
}

func listTransitionRequests(req Request) Response {
	v, missing := req.Workspace.versionFromQuery(req)
	if missing != nil {
		return *missing
	}
	return Response{Body: ml.ListTransitionRequestsResponse{Requests: v.requests}}
}

func (v *registryVersion) resolveRequest(
	stage, creator, comment, user, id string, action ml.ActivityType,
) (*ml.Activity, *Response) {
	i := slices.IndexFunc(v.requests, func(r ml.Activity) bool {
		return r.ToStage == stage && (creator == "" || r.UserId == creator)
	})
	if i < 0 {
		resp := apiError(404, "RESOURCE_DOES_NOT_EXIST",
			"No pending transition request for "+stage+".")
		return nil, &resp
	}
	v.requests = slices.Delete(v.requests, i, i+1)
	return &ml.Activity{
		ActivityType: action,
		Id:           id,
		FromStage:    v.CurrentStage,
		ToStage:      stage,
		Comment:      comment,
		UserId:       user,
	}, nil
}

func approveTransitionRequest(req Request, body ml.ApproveTransitionRequest) Response {
	s := req.Workspace
	v, missing := s.registryVersion(body.Name, body.Version)
	if missing != nil {
		return *missing
	}
	activity, missing := v.resolveRequest(body.Stage, "", body.Comment,
		userForToken(req.Token).UserName, s.nextUUID(), ml.ActivityTypeApprovedRequest)
	if missing != nil {
		return *missing
	}
	s.ModelRegistryModels[v.Name].transition(v, body.Stage, body.ArchiveExistingVersions)
	return Response{Body: ml.ApproveTransitionRequestResponse{Activity: activity}}
}

func rejectTransitionRequest(req Request, body ml.RejectTransitionRequest) Response {
	v, missing := req.Workspace.registryVersion(body.Name, body.Version)
	if missing != nil {
		return *missing
	}
	activity, missing := v.resolveRequest(body.Stage, "", body.Comment,
		userForToken(req.Token).UserName, req.Workspace.nextUUID(), ml.ActivityTypeRejectedRequest)
	if missing != nil {
		return *missing
	}
	return Response{Body: ml.RejectTransitionRequestResponse{Activity: activity}}
}

func deleteTransitionRequest(req Request) Response {
	v, missing := req.Workspace.versionFromQuery(req)
	if missing != nil {
		return *missing
	}
	q := req.URL.Query()
	activity, missing := v.resolveRequest(q.Get("stage"), q.Get("creator"), q.Get("comment"),
		userForToken(req.Token).UserName, req.Workspace.nextUUID(), ml.ActivityTypeCancelledRequest)
	if missing != nil {
		return *missing
	}
	return Response{Body: ml.DeleteTransitionRequestResponse{Activity: activity}}
}

func createModelComment(req Request, body ml.CreateComment) Response {
	v, missing := req.Workspace.registryVersion(body.Name, body.Version)
	if missing != nil {
		return *missing
	}
	comment := ml.CommentObject{
		Id:      req.Workspace.nextUUID(),
		Comment: body.Comment,
		UserId:  userForToken(req.Token).UserName,
	}
	v.comments[comment.Id] = comment
	return Response{Body: ml.CreateCommentResponse{Comment: &comment}}
}

// Comment edits and deletes identify the comment without naming its model or version.
func (s *FakeWorkspace) commentOwner(id string) *registryVersion {
	for _, model := range s.ModelRegistryModels {
		for _, v := range model.versions {
			if _, ok := v.comments[id]; ok {
				return v
			}
		}
	}
	return nil
}

func updateModelComment(req Request, body ml.UpdateComment) Response {
	v := req.Workspace.commentOwner(body.Id)
	if v == nil {
		return apiError(404, "RESOURCE_DOES_NOT_EXIST", "Comment not found: "+body.Id)
	}
	comment := v.comments[body.Id]
	comment.Comment = body.Comment
	v.comments[body.Id] = comment
	return Response{Body: ml.UpdateCommentResponse{Comment: &comment}}
}

func deleteModelComment(req Request) Response {
	id := req.URL.Query().Get("id")
	v := req.Workspace.commentOwner(id)
	if v == nil {
		return apiError(404, "RESOURCE_DOES_NOT_EXIST", "Comment not found: "+id)
	}
	delete(v.comments, id)
	return Response{}
}
