package testserver

import (
	"encoding/json"
	"net/http"

	"github.com/databricks/databricks-sdk-go/service/zeroops"
)

func (s *FakeWorkspace) ZeroOpsNotificationSubscription(req Request) Response {
	defer s.LockUnlock()()

	id := req.Vars["zero_ops_agent_id"]
	if _, ok := s.ZeroOpsAgents[id]; !ok {
		return zeroOpsAgentNotFound()
	}
	if req.Method == http.MethodGet {
		return Response{Body: s.ZeroOpsNotifications[id]}
	}

	mask := req.URL.Query().Get("update_mask")
	if mask != "event_subscriptions" && mask != "*" {
		return zeroOpsAgentInvalidRequest("update_mask must be event_subscriptions or *")
	}
	var subscription zeroops.ZeroOpsAgentNotificationSubscription
	if err := json.Unmarshal(req.Body, &subscription); err != nil {
		return zeroOpsAgentInvalidRequest("invalid request body: " + err.Error())
	}
	subscription.Name = zeroOpsAgentNamePrefix + id + "/notificationSubscription"
	s.ZeroOpsNotifications[id] = subscription
	return Response{Body: subscription}
}
