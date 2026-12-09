package testserver

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/databricks/cli/libs/gitwebhooks"
)

// Handlers for the git-webhooks API under /api/2.0/git-webhooks. Only DABs triggers are faked.

// fakeWebhookTrigger is a trigger and the webhook it is on. A repository has one webhook,
// which all its triggers share.
type fakeWebhookTrigger struct {
	webhookID string
	trigger   gitwebhooks.WebhookTrigger

	// creator is the user name of the caller that created the trigger. An update keeps it.
	creator string

	// attempts are the trigger's auto-deploy attempts, newest first. The service keeps them after
	// a delete, but then only workspace admins can read them, and the fake's caller is not one.
	attempts []gitwebhooks.AutoDeployAttempt
}

// gitWebhooksPageSize is small so that a list of two triggers already takes two pages.
const gitWebhooksPageSize = 1

func gitWebhooksBadRequest(message string) Response {
	return gitWebhooksError(400, "BAD_REQUEST", message)
}

func gitWebhooksError(statusCode int, errorCode, message string) Response {
	return Response{
		StatusCode: statusCode,
		Body:       map[string]string{"error_code": errorCode, "message": message},
	}
}

// GitWebhooksUpsert updates the trigger with the same repository, bundle path and target,
// or creates one.
func (s *FakeWorkspace) GitWebhooksUpsert(req Request) Response {
	var request gitwebhooks.UpsertWebhookTrigger
	if err := json.Unmarshal(req.Body, &request); err != nil {
		return gitWebhooksBadRequest(fmt.Sprintf("request parsing error: %s", err))
	}
	config := request.TriggerConfig
	if message := validateGitWebhookTrigger(request.RepoURL, request.GitProvider, config); message != "" {
		return gitWebhooksBadRequest(message)
	}

	stored := *config
	me := s.MeUser(req.Token).UserName
	if deployAs := config.DabsDeploy.DeployAs; deployAs != nil {
		if deployAs.UserEmail != "" && deployAs.UserEmail != me {
			return Response{StatusCode: 403, Body: map[string]string{
				"error_code": "PERMISSION_DENIED",
				"message":    "deploy_as.user_email must be your own email. To deploy as another identity, use a service principal you have the Service Principal User role on.",
			}}
		}
		// The service stores the caller, which reads show as an unset deploy_as.
		if deployAs.UserEmail == me || deployAs.ServicePrincipalClientID == me {
			dabs := *config.DabsDeploy
			dabs.DeployAs = nil
			stored.DabsDeploy = &dabs
		}
	}

	defer s.LockUnlock()()

	var webhookID, triggerID string
	for id, t := range s.GitWebhookTriggers {
		if t.trigger.RepoURL != request.RepoURL {
			continue
		}
		webhookID = t.webhookID
		if sameDabsTarget(t.trigger, config.DabsDeploy) {
			triggerID = id
		}
	}
	if webhookID == "" {
		webhookID = nextUUID()
	}
	isNew := triggerID == ""
	if isNew {
		triggerID = nextUUID()
	}

	// The service lets only a trigger's creator or a workspace admin change it, and the fake's
	// callers are not admins.
	creator := s.MeUser(req.Token).UserName
	existing, ok := s.GitWebhookTriggers[triggerID]
	if ok && existing.creator != creator {
		return gitWebhooksError(403, "PERMISSION_DENIED", "Only the trigger's creator or a workspace admin can change or delete it")
	}
	var attempts []gitwebhooks.AutoDeployAttempt
	if ok {
		attempts = existing.attempts
	}

	stored.TriggerID = triggerID
	trigger := gitwebhooks.WebhookTrigger{
		Name:          "webhook-triggers/" + triggerID,
		RepoURL:       request.RepoURL,
		GitProvider:   request.GitProvider,
		TriggerConfig: &stored,
	}
	// A new trigger deploys the branch's head right away. The fake has no runner, so the
	// attempt stays queued.
	if isNew {
		attemptID := nextUUID()
		attempts = []gitwebhooks.AutoDeployAttempt{{
			Name:          trigger.Name + "/attempts/" + attemptID,
			TriggerID:     triggerID,
			AttemptID:     attemptID,
			AttemptStatus: "ATTEMPT_STATUS_QUEUED",
			CreateTime:    nextTimestamp(),
			RepoURL:       trigger.RepoURL,
			GitProvider:   trigger.GitProvider,
			TriggerConfig: &stored,
			// The service names the runner job of every DABs attempt, from when it is queued.
			DabsResult: &gitwebhooks.DabsAttemptResult{JobID: nextID()},
		}}
	}
	s.GitWebhookTriggers[triggerID] = &fakeWebhookTrigger{webhookID: webhookID, trigger: trigger, creator: creator, attempts: attempts}
	return Response{Body: gitwebhooks.UpsertWebhookTriggerResponse{WebhookID: webhookID, TriggerID: triggerID}}
}

// GitWebhooksDelete deletes the trigger with the same repository, bundle path and target. Like the
// service, it succeeds when there is none.
func (s *FakeWorkspace) GitWebhooksDelete(req Request) Response {
	var request gitwebhooks.DeleteWebhookTrigger
	if err := json.Unmarshal(req.Body, &request); err != nil {
		return gitWebhooksBadRequest(fmt.Sprintf("request parsing error: %s", err))
	}
	if message := validateGitWebhookTrigger(request.RepoURL, request.GitProvider, request.TriggerConfig); message != "" {
		return gitWebhooksBadRequest(message)
	}

	caller := s.MeUser(req.Token).UserName

	defer s.LockUnlock()()

	for id, t := range s.GitWebhookTriggers {
		if t.trigger.RepoURL != request.RepoURL || !sameDabsTarget(t.trigger, request.TriggerConfig.DabsDeploy) {
			continue
		}
		// The same check as the upsert's: the fake's callers are not admins.
		if t.creator != caller {
			return gitWebhooksError(403, "PERMISSION_DENIED", "Only the trigger's creator or a workspace admin can change or delete it")
		}
		delete(s.GitWebhookTriggers, id)
	}
	// Like the service, a delete that matches nothing succeeds.
	return Response{Body: map[string]any{}}
}

// validateGitWebhookTrigger returns what an upsert or delete request is missing, or "" if nothing.
// Both require the repo event, which delete does not match on.
func validateGitWebhookTrigger(repoURL string, provider gitwebhooks.GitProvider, config *gitwebhooks.DeploymentTriggerConfig) string {
	if repoURL == "" || provider == "" || config == nil || config.PushEvent == nil || config.DabsDeploy == nil {
		return "repo_url, git_provider, trigger_config.push_event and trigger_config.dabs_deploy are required"
	}
	if config.DabsDeploy.BundleYmlRepoPath == "" || config.DabsDeploy.DeploymentMode == "" {
		return "bundle_yml_repo_path and deployment_mode are required"
	}
	return ""
}

func sameDabsTarget(t gitwebhooks.WebhookTrigger, target *gitwebhooks.DabsDeployTarget) bool {
	stored := t.TriggerConfig.DabsDeploy
	return stored.BundleYmlRepoPath == target.BundleYmlRepoPath && stored.DeploymentMode == target.DeploymentMode
}

// GitWebhooksList pages over the triggers in name order, and returns the ones on the page that
// match the filter and that the caller created. Like the service for a caller that isn't an admin,
// a page can have no matches and still have a next page.
func (s *FakeWorkspace) GitWebhooksList(req Request) Response {
	query := req.URL.Query()
	terms, err := parseGitWebhooksFilter(query.Get("filter"))
	if err != nil {
		return gitWebhooksError(400, "INVALID_PARAMETER_VALUE", err.Error())
	}
	offset := 0
	if token := query.Get("page_token"); token != "" {
		offset, err = strconv.Atoi(token)
		if err != nil || offset < 0 {
			return gitWebhooksError(400, "INVALID_PARAMETER_VALUE", "invalid page_token")
		}
	}
	caller := s.MeUser(req.Token).UserName

	defer s.LockUnlock()()

	all := slices.SortedFunc(maps.Values(s.GitWebhookTriggers), func(a, b *fakeWebhookTrigger) int {
		return strings.Compare(a.trigger.Name, b.trigger.Name)
	})
	offset = min(offset, len(all))
	end := min(offset+gitWebhooksPageSize, len(all))

	var resp gitwebhooks.ListWebhookTriggersResponse
	for _, t := range all[offset:end] {
		if t.creator == caller && gitWebhookTriggerMatches(t.trigger, terms) {
			resp.WebhookTriggers = append(resp.WebhookTriggers, t.trigger)
		}
	}
	if end < len(all) {
		resp.NextPageToken = strconv.Itoa(end)
	}
	return Response{Body: resp}
}

// GitWebhooksListAttempts lists the attempts of a trigger, newest first, in pages like GitWebhooksList.
func (s *FakeWorkspace) GitWebhooksListAttempts(req Request) Response {
	offset := 0
	if token := req.URL.Query().Get("page_token"); token != "" {
		var err error
		offset, err = strconv.Atoi(token)
		if err != nil || offset < 0 {
			return gitWebhooksError(400, "INVALID_PARAMETER_VALUE", "invalid page_token")
		}
	}

	defer s.LockUnlock()()

	triggerID := req.Vars["trigger_id"]
	t, ok := s.GitWebhookTriggers[triggerID]
	if !ok {
		return gitWebhookTriggerNotFound(triggerID)
	}
	offset = min(offset, len(t.attempts))
	end := min(offset+gitWebhooksPageSize, len(t.attempts))
	// A copy, since the response is encoded after the lock is released and a push rewrites statuses.
	resp := gitwebhooks.ListAutoDeployAttemptsResponse{AutoDeployAttempts: slices.Clone(t.attempts[offset:end])}
	if end < len(t.attempts) {
		resp.NextPageToken = strconv.Itoa(end)
	}
	return Response{Body: resp}
}

// GitWebhooksPush simulates a push to the trigger's branch whose deploy has finished, since the
// fake has no runner. The body sets the attempt's outcome: attempt_status, error_message,
// resolved_commit_sha and dabs_result. The fake sets the rest. Like the service, the push supersedes the queued attempts.
func (s *FakeWorkspace) GitWebhooksPush(req Request) Response {
	var attempt gitwebhooks.AutoDeployAttempt
	if err := json.Unmarshal(req.Body, &attempt); err != nil {
		return gitWebhooksBadRequest(fmt.Sprintf("request parsing error: %s", err))
	}

	defer s.LockUnlock()()

	triggerID := req.Vars["trigger_id"]
	t, ok := s.GitWebhookTriggers[triggerID]
	if !ok {
		return gitWebhookTriggerNotFound(triggerID)
	}
	for i := range t.attempts {
		if t.attempts[i].AttemptStatus == "ATTEMPT_STATUS_QUEUED" {
			t.attempts[i].AttemptStatus = "ATTEMPT_STATUS_SUPERSEDED"
		}
	}
	attempt.AttemptID = nextUUID()
	attempt.Name = t.trigger.Name + "/attempts/" + attempt.AttemptID
	attempt.TriggerID = triggerID
	attempt.CreateTime = nextTimestamp()
	attempt.CompleteTime = nextTimestamp()
	attempt.RepoURL = t.trigger.RepoURL
	attempt.GitProvider = t.trigger.GitProvider
	attempt.TriggerConfig = t.trigger.TriggerConfig
	t.attempts = append([]gitwebhooks.AutoDeployAttempt{attempt}, t.attempts...)
	return Response{Body: attempt}
}

// GitWebhooksGetAttempt returns an attempt of a trigger.
func (s *FakeWorkspace) GitWebhooksGetAttempt(triggerID, attemptID string) Response {
	defer s.LockUnlock()()

	t, ok := s.GitWebhookTriggers[triggerID]
	if !ok {
		return gitWebhookTriggerNotFound(triggerID)
	}
	for _, attempt := range t.attempts {
		if attempt.AttemptID == attemptID {
			return Response{Body: attempt}
		}
	}
	return gitWebhooksError(404, "NOT_FOUND", fmt.Sprintf("Auto-deploy attempt 'webhook-triggers/%s/attempts/%s' does not exist", triggerID, attemptID))
}

func gitWebhookTriggerNotFound(triggerID string) Response {
	return gitWebhooksError(404, "NOT_FOUND", fmt.Sprintf("Webhook trigger 'webhook-triggers/%s' does not exist", triggerID))
}

// parseGitWebhooksFilter parses the subset of AIP-160 that the service supports: `field = value`
// terms joined by AND, each field at most once, with values in double quotes.
func parseGitWebhooksFilter(filter string) (map[string]string, error) {
	terms := map[string]string{}
	rest := filter
	for rest != "" {
		field, after, ok := strings.Cut(rest, " = ")
		if !ok {
			return nil, fmt.Errorf("unsupported filter term: %s", rest)
		}
		if _, ok := gitWebhookFilterFields[field]; !ok {
			return nil, fmt.Errorf("unsupported filter field: %s", field)
		}
		if _, ok := terms[field]; ok {
			return nil, fmt.Errorf("filter field %s appears more than once", field)
		}
		value, after, err := readGitWebhooksFilterString(after)
		if err != nil {
			return nil, err
		}
		terms[field] = value
		if after == "" {
			break
		}
		rest, ok = strings.CutPrefix(after, " AND ")
		if !ok || rest == "" {
			return nil, fmt.Errorf("expected a term after the value of %s", field)
		}
	}
	return terms, nil
}

// readGitWebhooksFilterString reads the quoted string at the start of s, which takes only \" and \\
// as escapes, and returns it with the rest of s.
func readGitWebhooksFilterString(s string) (string, string, error) {
	if !strings.HasPrefix(s, `"`) {
		return "", "", fmt.Errorf("filter value is not a quoted string: %s", s)
	}
	var value strings.Builder
	for i := 1; i < len(s); i++ {
		switch s[i] {
		case '"':
			return value.String(), s[i+1:], nil
		case '\\':
			if i+1 < len(s) && (s[i+1] == '"' || s[i+1] == '\\') {
				i++
				value.WriteByte(s[i])
				continue
			}
			return "", "", fmt.Errorf("unsupported escape in filter value: %s", s)
		default:
			value.WriteByte(s[i])
		}
	}
	return "", "", fmt.Errorf("unterminated string in filter: %s", s)
}

func gitWebhookTriggerMatches(t gitwebhooks.WebhookTrigger, terms map[string]string) bool {
	for field, value := range terms {
		if gitWebhookFilterFields[field](t) != value {
			return false
		}
	}
	return true
}

// gitWebhookFilterFields are the filter fields that the fake supports. The fake only stores DABs
// triggers, so their DABs target is always set.
var gitWebhookFilterFields = map[string]func(gitwebhooks.WebhookTrigger) string{
	"repo_url": func(t gitwebhooks.WebhookTrigger) string {
		return t.RepoURL
	},
	"trigger_config.dabs_deploy.bundle_yml_repo_path": func(t gitwebhooks.WebhookTrigger) string {
		return t.TriggerConfig.DabsDeploy.BundleYmlRepoPath
	},
	"trigger_config.dabs_deploy.deployment_mode": func(t gitwebhooks.WebhookTrigger) string {
		return t.TriggerConfig.DabsDeploy.DeploymentMode
	},
}
