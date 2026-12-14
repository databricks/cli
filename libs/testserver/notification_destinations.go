package testserver

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strings"

	"github.com/databricks/databricks-sdk-go/service/settings"
)

// notificationDestinationType returns the type of the one destination that config configures,
// or "" when it configures none, several, or one without the fields it needs: any field, and
// those that the API documents as required.
func notificationDestinationType(config *settings.Config) settings.DestinationType {
	if config == nil {
		return ""
	}
	switch {
	case config.Email != nil && len(config.Email.Addresses) == 0,
		config.Slack != nil && config.Slack.Url == "",
		config.MicrosoftTeams != nil && config.MicrosoftTeams.Url == "":
		return ""
	}
	kinds := map[settings.DestinationType]any{
		settings.DestinationTypeAsana:              config.Asana,
		settings.DestinationTypeDatabricksAppSlack: config.DatabricksAppSlack,
		settings.DestinationTypeDatabricksAppTeams: config.DatabricksAppTeams,
		settings.DestinationTypeEmail:              config.Email,
		settings.DestinationTypeEventBridge:        config.EventBridge,
		settings.DestinationTypeWebhook:            config.GenericWebhook,
		settings.DestinationTypeMicrosoftTeams:     config.MicrosoftTeams,
		settings.DestinationTypePagerduty:          config.Pagerduty,
		settings.DestinationTypeServiceNow:         config.ServiceNow,
		settings.DestinationTypeSlack:              config.Slack,
	}
	var found settings.DestinationType
	for kind, value := range kinds {
		if reflect.ValueOf(value).IsNil() {
			continue
		}
		// The config types leave out unset fields, so one with none set encodes as {}.
		if raw, _ := json.Marshal(value); found != "" || string(raw) == "{}" {
			return ""
		}
		found = kind
	}
	return found
}

// rewriteInputOnlyFields returns config with a copy of each destination config it holds, in
// which rewrite changed each pair of an input-only field and its output-only flag: a string
// field named input that comes with a boolean field named set, input + "Set". Matching the
// pairs by name covers every config type.
func rewriteInputOnlyFields(config settings.Config, rewrite func(destination reflect.Value, input, set string)) *settings.Config {
	for _, field := range reflect.ValueOf(&config).Elem().Fields() {
		if field.Kind() != reflect.Pointer || field.IsNil() {
			continue
		}
		destination := reflect.New(field.Type().Elem()).Elem()
		destination.Set(field.Elem())
		for _, flag := range reflect.VisibleFields(destination.Type()) {
			input, ok := strings.CutSuffix(flag.Name, "Set")
			if inputField := destination.FieldByName(input); ok && flag.Type.Kind() == reflect.Bool && inputField.Kind() == reflect.String {
				rewrite(destination, input, flag.Name)
			}
		}
		field.Set(destination.Addr())
	}
	return &config
}

// dropForceSendField removes name from the ForceSendFields of destination, which the SDK sets
// for each field a decoded request carried.
func dropForceSendField(destination reflect.Value, name string) {
	forceSend := destination.FieldByName("ForceSendFields")
	fields := slices.DeleteFunc(slices.Clone(forceSend.Interface().([]string)), func(field string) bool {
		return field == name
	})
	forceSend.Set(reflect.ValueOf(fields))
}

// withoutOutputOnlyFields returns config without the output-only flags, which the API ignores
// in a request.
func withoutOutputOnlyFields(config *settings.Config) *settings.Config {
	if config == nil {
		return nil
	}
	return rewriteInputOnlyFields(*config, func(destination reflect.Value, _, set string) {
		destination.FieldByName(set).SetBool(false)
		dropForceSendField(destination, set)
	})
}

// maskNotificationDestination returns destination as the API returns it: each input-only field
// is left out, and its flag says whether it is set.
func maskNotificationDestination(destination settings.NotificationDestination) settings.NotificationDestination {
	if destination.Config == nil {
		return destination
	}
	destination.Config = rewriteInputOnlyFields(*destination.Config, func(destination reflect.Value, input, set string) {
		destination.FieldByName(set).SetBool(destination.FieldByName(input).String() != "")
		destination.FieldByName(input).SetString("")
		dropForceSendField(destination, input)
	})
	return destination
}

func notificationDestinationNotFound(id string) Response {
	return Response{
		StatusCode: http.StatusNotFound,
		Body: map[string]string{
			"error_code": "RESOURCE_DOES_NOT_EXIST",
			"message":    fmt.Sprintf("Notification destination %s does not exist.", id),
		},
	}
}

func invalidNotificationDestinationConfig() Response {
	return Response{
		StatusCode: http.StatusBadRequest,
		Body: map[string]string{
			"error_code": "INVALID_PARAMETER_VALUE",
			"message":    "Config must configure exactly one destination type, with the fields it requires.",
		},
	}
}

func (s *FakeWorkspace) NotificationDestinationCreate(req Request) Response {
	var request settings.CreateNotificationDestinationRequest
	if err := json.Unmarshal(req.Body, &request); err != nil {
		return Response{
			StatusCode: http.StatusBadRequest,
			Body:       fmt.Sprintf("request parsing error: %s", err),
		}
	}
	request.Config = withoutOutputOnlyFields(request.Config)
	destinationType := notificationDestinationType(request.Config)
	if destinationType == "" {
		return invalidNotificationDestinationConfig()
	}

	defer s.LockUnlock()()

	destination := settings.NotificationDestination{
		Id:              nextUUID(),
		DisplayName:     request.DisplayName,
		DestinationType: destinationType,
		Config:          request.Config,
	}
	s.NotificationDestinations[destination.Id] = destination
	return Response{Body: maskNotificationDestination(destination)}
}

func (s *FakeWorkspace) NotificationDestinationGet(req Request) Response {
	defer s.LockUnlock()()

	destination, ok := s.NotificationDestinations[req.Vars["id"]]
	if !ok {
		return notificationDestinationNotFound(req.Vars["id"])
	}
	return Response{Body: maskNotificationDestination(destination)}
}

func (s *FakeWorkspace) NotificationDestinationList(req Request) Response {
	defer s.LockUnlock()()

	// IDs grow with creation time, so sorting by them lists destinations as they were created.
	var results []settings.ListNotificationDestinationsResult
	for _, id := range slices.Sorted(maps.Keys(s.NotificationDestinations)) {
		destination := s.NotificationDestinations[id]
		results = append(results, settings.ListNotificationDestinationsResult{
			Id:              destination.Id,
			DisplayName:     destination.DisplayName,
			DestinationType: destination.DestinationType,
		})
	}
	page, nextPageToken, errResponse := pageByOffset(req, results, "page_size")
	if errResponse != nil {
		return *errResponse
	}
	return Response{Body: settings.ListNotificationDestinationsResponse{
		Results:       page,
		NextPageToken: nextPageToken,
	}}
}

// NotificationDestinationUpdate changes the fields the request names. A destination keeps its
// type, so a new config must configure the same one.
func (s *FakeWorkspace) NotificationDestinationUpdate(req Request) Response {
	var request settings.UpdateNotificationDestinationRequest
	if err := json.Unmarshal(req.Body, &request); err != nil {
		return Response{
			StatusCode: http.StatusBadRequest,
			Body:       fmt.Sprintf("request parsing error: %s", err),
		}
	}
	fields, errResponse := parseUpdateFields(req.Body)
	if errResponse != nil {
		return *errResponse
	}
	// The modular Go SDK also sends id in the body. This assumes, pending KD-20 of
	// libs/sdkgo/KNOWN_DIFFERENCES.md, that the server ignores it, as no workspace run
	// has checked.
	_, setsDisplayName := fields["display_name"]
	_, setsConfig := fields["config"]
	if !setsDisplayName && !setsConfig {
		return Response{
			StatusCode: http.StatusBadRequest,
			Body: map[string]string{
				"error_code": "INVALID_PARAMETER_VALUE",
				"message":    "An update must set display_name or config.",
			},
		}
	}

	defer s.LockUnlock()()

	destination, ok := s.NotificationDestinations[req.Vars["id"]]
	if !ok {
		return notificationDestinationNotFound(req.Vars["id"])
	}
	if _, ok := fields["config"]; ok {
		request.Config = withoutOutputOnlyFields(request.Config)
		destinationType := notificationDestinationType(request.Config)
		if destinationType == "" {
			return invalidNotificationDestinationConfig()
		}
		if destinationType != destination.DestinationType {
			return Response{
				StatusCode: http.StatusBadRequest,
				Body: map[string]string{
					"error_code": "INVALID_PARAMETER_VALUE",
					"message":    fmt.Sprintf("Cannot change the destination type from %s to %s.", destination.DestinationType, destinationType),
				},
			}
		}
		destination.Config = request.Config
	}
	if _, ok := fields["display_name"]; ok {
		destination.DisplayName = request.DisplayName
	}
	s.NotificationDestinations[destination.Id] = destination
	return Response{Body: maskNotificationDestination(destination)}
}

func (s *FakeWorkspace) NotificationDestinationDelete(req Request) Response {
	defer s.LockUnlock()()

	id := req.Vars["id"]
	if _, ok := s.NotificationDestinations[id]; !ok {
		return notificationDestinationNotFound(id)
	}
	delete(s.NotificationDestinations, id)
	return Response{Body: map[string]any{}}
}
