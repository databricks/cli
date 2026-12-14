package testserver

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	"github.com/databricks/databricks-sdk-go/service/settingsv2"
)

// portFwdServerlessSetting lets an administrator disable port forwarding to serverless compute,
// which the driver proxy enforces for the SSH tunnel.
const portFwdServerlessSetting = "port_fwd_serverless_enabled"

func (s *FakeWorkspace) WorkspaceSettingGet(req Request) Response {
	defer s.LockUnlock()()

	name := req.Vars["name"]
	if setting, ok := s.WorkspaceSettings[name]; ok {
		return Response{Body: setting}
	}
	// The setting's own default is true: port forwarding stays on until an administrator turns it off.
	if name == portFwdServerlessSetting {
		enabled := &settingsv2.BooleanMessage{Value: true}
		return Response{Body: settingsv2.Setting{Name: name, EffectiveBooleanVal: enabled}}
	}
	return Response{
		StatusCode: 404,
		Body:       map[string]string{"error_code": "RESOURCE_DOES_NOT_EXIST", "message": fmt.Sprintf("Setting %s does not exist", name)},
	}
}

func (s *FakeWorkspace) WorkspaceSettingPatch(req Request) Response {
	var setting settingsv2.Setting
	if err := json.Unmarshal(req.Body, &setting); err != nil {
		return Response{
			StatusCode: 400,
			Body:       fmt.Sprintf("request parsing error: %s", err),
		}
	}

	// The backend decodes the body as a protobuf message, in which false is the default value, so a
	// body that carries only {"boolean_val": {"value": false}} arrives empty and is rejected.
	if setting.Name == "" && (setting.BooleanVal == nil || !setting.BooleanVal.Value) {
		return Response{
			StatusCode: 400,
			Body: map[string]string{
				"error_code": "INVALID_PARAMETER_VALUE",
				"message":    "Field 'setting' is required and must contain at least one subfield with a non-default value!",
			},
		}
	}

	defer s.LockUnlock()()

	setting.Name = req.Vars["name"]
	// Account-level values are not modeled, so the workspace value is the effective one.
	setting.EffectiveBooleanVal = setting.BooleanVal
	s.WorkspaceSettings[setting.Name] = setting
	return Response{Body: setting}
}

// settingType names the message that holds a setting's value. The API documents the field only
// as a sample of the type, so the message name is assumed.
func settingType(setting settingsv2.Setting) string {
	switch {
	case setting.BooleanVal != nil:
		return "BooleanMessage"
	case setting.IntegerVal != nil:
		return "IntegerMessage"
	case setting.StringVal != nil:
		return "StringMessage"
	}
	return ""
}

// WorkspaceSettingsMetadataList lists the settings that the fake knows: port forwarding to
// serverless compute and each setting a test wrote.
func (s *FakeWorkspace) WorkspaceSettingsMetadataList(req Request) Response {
	defer s.LockUnlock()()

	metadata := map[string]settingsv2.SettingsMetadata{
		portFwdServerlessSetting: {
			Name:        portFwdServerlessSetting,
			DisplayName: "Port forwarding to serverless compute",
			Description: "Whether users can forward ports to serverless compute, such as for an SSH tunnel.",
			Type:        "BooleanMessage",
		},
	}
	for name, setting := range s.WorkspaceSettings {
		if _, ok := metadata[name]; !ok {
			metadata[name] = settingsv2.SettingsMetadata{Name: name, Type: settingType(setting)}
		}
	}
	var items []settingsv2.SettingsMetadata
	for _, name := range slices.Sorted(maps.Keys(metadata)) {
		items = append(items, metadata[name])
	}
	page, nextPageToken, errResponse := pageByOffset(req, items, "page_size")
	if errResponse != nil {
		return *errResponse
	}
	return Response{Body: settingsv2.ListWorkspaceSettingsMetadataResponse{
		SettingsMetadata: page,
		NextPageToken:    nextPageToken,
	}}
}

// portForwardingToServerlessDisabled reports whether port_fwd_serverless_enabled was set to false.
// Callers must hold the workspace lock.
func (s *FakeWorkspace) portForwardingToServerlessDisabled() bool {
	setting, ok := s.WorkspaceSettings[portFwdServerlessSetting]
	return ok && setting.EffectiveBooleanVal != nil && !setting.EffectiveBooleanVal.Value
}
