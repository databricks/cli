package testserver

import (
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/databricks/databricks-sdk-go/service/networking"
)

func (s *FakeWorkspace) NetworkingEndpointsCreate(req Request, accountID string) Response {
	var endpoint networking.Endpoint
	if err := json.Unmarshal(req.Body, &endpoint); err != nil {
		return Response{StatusCode: http.StatusBadRequest, Body: fmt.Sprintf("request parsing error: %s", err)}
	}

	defer s.LockUnlock()()

	endpoint.AccountId = accountID
	endpoint.EndpointId = s.nextUUID()
	endpoint.Name = "accounts/" + accountID + "/endpoints/" + endpoint.EndpointId
	endpoint.CreateTime = nowTime(s)
	endpoint.State = networking.EndpointStatePending
	s.NetworkingEndpoints[endpoint.Name] = endpoint
	return Response{Body: endpoint}
}

func (s *FakeWorkspace) NetworkingEndpointsList(req Request, accountID string) Response {
	defer s.LockUnlock()()

	endpoints := listChildren(s.NetworkingEndpoints, "accounts/"+accountID+"/endpoints/")
	page, nextPageToken, invalid := pageByOffset(req, endpoints, "page_size")
	if invalid != nil {
		return *invalid
	}
	return Response{Body: networking.ListEndpointsResponse{Items: page, NextPageToken: nextPageToken}}
}
