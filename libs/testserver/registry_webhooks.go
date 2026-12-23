package testserver

import (
	"maps"
	"slices"

	"github.com/databricks/databricks-sdk-go/service/ml"
)

func registryWebhookMissing(id string) Response {
	return apiError(404, "RESOURCE_DOES_NOT_EXIST", "Webhook not found: "+id)
}

// The registry never returns credentials from either kind of destination.
func setRegistryDestination(
	hook *ml.RegistryWebhook, url *ml.HttpUrlSpec, job *ml.JobSpec,
) *Response {
	if (url == nil) == (job == nil) {
		resp := apiError(400, "INVALID_PARAMETER_VALUE",
			"Specify exactly one of http_url_spec or job_spec.")
		return &resp
	}
	if url != nil {
		hook.JobSpec = nil
		hook.HttpUrlSpec = &ml.HttpUrlSpecWithoutSecret{
			Url: url.Url,
			EnableSslVerification: url.EnableSslVerification ||
				!slices.Contains(url.ForceSendFields, "EnableSslVerification"),
		}
	} else {
		hook.HttpUrlSpec = nil
		hook.JobSpec = &ml.JobSpecWithoutSecret{
			JobId:        job.JobId,
			WorkspaceUrl: job.WorkspaceUrl,
		}
	}
	return nil
}

func createRegistryWebhook(req Request, body ml.CreateRegistryWebhook) any {
	s := req.Workspace
	if body.ModelName != "" && s.ModelRegistryModels[body.ModelName] == nil {
		return registryModelMissing(body.ModelName)
	}
	if len(body.Events) == 0 {
		return apiError(400, "INVALID_PARAMETER_VALUE", "Specify at least one event.")
	}
	if body.ModelName != "" &&
		slices.Contains(body.Events, ml.RegistryWebhookEventRegisteredModelCreated) {
		return apiError(400, "INVALID_PARAMETER_VALUE",
			"REGISTERED_MODEL_CREATED requires a registry-wide webhook.")
	}

	hook := ml.RegistryWebhook{
		Id:          nextUUID(),
		ModelName:   body.ModelName,
		Description: body.Description,
		Status:      body.Status,
		Events:      body.Events,
	}
	if hook.Status == "" {
		hook.Status = ml.RegistryWebhookStatusActive
	}
	invalid := setRegistryDestination(&hook, body.HttpUrlSpec, body.JobSpec)
	if invalid != nil {
		return *invalid
	}
	s.ModelRegistryWebhooks[hook.Id] = hook
	return ml.CreateWebhookResponse{Webhook: &hook}
}

func listRegistryWebhooks(req Request) any {
	defer req.Workspace.LockUnlock()()

	model := req.URL.Query().Get("model_name")
	hooks := req.Workspace.ModelRegistryWebhooks
	var results []ml.RegistryWebhook
	for _, id := range slices.Sorted(maps.Keys(hooks)) {
		if model == "" || hooks[id].ModelName == model {
			results = append(results, hooks[id])
		}
	}
	page, token, invalid := pageByOffset(req, results, "max_results")
	if invalid != nil {
		return *invalid
	}
	return ml.ListRegistryWebhooks{Webhooks: page, NextPageToken: token}
}

func updateRegistryWebhook(req Request, body ml.UpdateRegistryWebhook) any {
	hook, ok := req.Workspace.ModelRegistryWebhooks[body.Id]
	if !ok {
		return registryWebhookMissing(body.Id)
	}
	fields, invalid := parseUpdateFields(req.Body)
	if invalid != nil {
		return *invalid
	}
	applyUpdatedFields(&hook, body, fields)
	if body.HttpUrlSpec != nil || body.JobSpec != nil {
		invalid := setRegistryDestination(&hook, body.HttpUrlSpec, body.JobSpec)
		if invalid != nil {
			return *invalid
		}
	}
	if len(hook.Events) == 0 {
		return apiError(400, "INVALID_PARAMETER_VALUE", "Specify at least one event.")
	}
	req.Workspace.ModelRegistryWebhooks[hook.Id] = hook
	return ml.UpdateWebhookResponse{Webhook: &hook}
}

func deleteRegistryWebhook(req Request) any {
	defer req.Workspace.LockUnlock()()

	id := req.URL.Query().Get("id")
	if _, ok := req.Workspace.ModelRegistryWebhooks[id]; !ok {
		return registryWebhookMissing(id)
	}
	delete(req.Workspace.ModelRegistryWebhooks, id)
	return Response{}
}

func testRegistryWebhook(req Request, body ml.TestRegistryWebhookRequest) any {
	hook, ok := req.Workspace.ModelRegistryWebhooks[body.Id]
	if !ok {
		return registryWebhookMissing(body.Id)
	}
	// Simulate an echo endpoint locally and choose the first event deterministically.
	event := body.Event
	if event == "" {
		event = hook.Events[0]
	}
	return ml.TestRegistryWebhookResponse{StatusCode: 200, Body: string(event)}
}
