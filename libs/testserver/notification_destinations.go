package testserver

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/databricks/databricks-sdk-go/service/settings"
)

// The workspace's notification destinations: create, get, delete and a paged list.

func addNotificationDestinationHandlers(server *Server) {
	server.Handle("POST", "/api/2.0/notification-destinations", func(req Request) any {
		return req.Workspace.NotificationDestinationsCreate(req)
	})
	server.Handle("GET", "/api/2.0/notification-destinations", func(req Request) any {
		return req.Workspace.NotificationDestinationsList(req)
	})
	server.Handle("GET", "/api/2.0/notification-destinations/{id}", func(req Request) any {
		return req.Workspace.NotificationDestinationsGet(req.Vars["id"])
	})
	server.Handle("DELETE", "/api/2.0/notification-destinations/{id}", func(req Request) any {
		return req.Workspace.NotificationDestinationsDelete(req.Vars["id"])
	})
}

// destinationType is the type of a destination: that of the one config it wraps.
func destinationType(config json.RawMessage) (settings.DestinationType, bool) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(config, &fields); err != nil || len(fields) != 1 {
		return "", false
	}
	for name := range fields {
		if name == "generic_webhook" {
			return settings.DestinationTypeWebhook, true
		}
		return settings.DestinationType(strings.ToUpper(name)), true
	}
	return "", false
}

func notificationDestinationError(status int, code, message string) Response {
	return Response{StatusCode: status, Body: map[string]string{"error_code": code, "message": message}}
}

func (s *FakeWorkspace) NotificationDestinationsCreate(req Request) Response {
	var request struct {
		Config      json.RawMessage `json:"config"`
		DisplayName string          `json:"display_name"`
	}
	if err := json.Unmarshal(req.Body, &request); err != nil {
		return notificationDestinationError(http.StatusBadRequest, "MALFORMED_REQUEST", err.Error())
	}
	kind, ok := destinationType(request.Config)
	if !ok {
		return notificationDestinationError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE", "config must wrap exactly one destination config")
	}
	var config settings.Config
	if err := json.Unmarshal(request.Config, &config); err != nil {
		return notificationDestinationError(http.StatusBadRequest, "MALFORMED_REQUEST", err.Error())
	}

	defer s.LockUnlock()()

	destination := settings.NotificationDestination{
		Id:              nextUUID(),
		DisplayName:     request.DisplayName,
		DestinationType: kind,
		Config:          &config,
	}
	if s.NotificationDestinations == nil {
		s.NotificationDestinations = map[string]settings.NotificationDestination{}
	}
	s.NotificationDestinations[destination.Id] = destination
	return Response{Body: destination}
}

func (s *FakeWorkspace) NotificationDestinationsGet(id string) Response {
	defer s.LockUnlock()()

	destination, ok := s.NotificationDestinations[id]
	if !ok {
		return notificationDestinationError(http.StatusNotFound, "RESOURCE_DOES_NOT_EXIST", fmt.Sprintf("Notification destination %s does not exist.", id))
	}
	return Response{Body: destination}
}

func (s *FakeWorkspace) NotificationDestinationsDelete(id string) Response {
	defer s.LockUnlock()()

	if _, ok := s.NotificationDestinations[id]; !ok {
		return notificationDestinationError(http.StatusNotFound, "RESOURCE_DOES_NOT_EXIST", fmt.Sprintf("Notification destination %s does not exist.", id))
	}
	delete(s.NotificationDestinations, id)
	return Response{}
}

// NotificationDestinationsList answers a page of the list, in the order of the IDs. The page
// token is the index of the page's first destination.
func (s *FakeWorkspace) NotificationDestinationsList(req Request) Response {
	query := req.URL.Query()
	size := 20
	if v, err := strconv.Atoi(query.Get("page_size")); err == nil && v > 0 {
		size = v
	}
	start := 0
	if token := query.Get("page_token"); token != "" {
		v, err := strconv.Atoi(token)
		if err != nil || v < 0 {
			return notificationDestinationError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE", "invalid page_token")
		}
		start = v
	}

	defer s.LockUnlock()()

	ids := slices.Sorted(maps.Keys(s.NotificationDestinations))
	var resp settings.ListNotificationDestinationsResponse
	for _, id := range ids[min(start, len(ids)):min(start+size, len(ids))] {
		d := s.NotificationDestinations[id]
		resp.Results = append(resp.Results, settings.ListNotificationDestinationsResult{
			Id:              d.Id,
			DisplayName:     d.DisplayName,
			DestinationType: d.DestinationType,
		})
	}
	if start+size < len(ids) {
		resp.NextPageToken = strconv.Itoa(start + size)
	}
	return Response{Body: resp}
}
