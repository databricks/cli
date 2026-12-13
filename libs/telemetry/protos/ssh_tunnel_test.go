package protos

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A failed connection is the zero value of every bool, so omitempty would drop
// the fields entirely and make the failure indistinguishable from an unreported
// one. This pins the wire payload for that case.
func TestSshTunnelEventEncodesFailureExplicitly(t *testing.T) {
	b, err := json.Marshal(SshTunnelEvent{})
	require.NoError(t, err)

	var got map[string]any
	require.NoError(t, json.Unmarshal(b, &got))

	for _, field := range []string{
		"is_success",
		"is_reconnect",
		"auto_start_cluster",
		"has_base_environment",
		"has_usage_policy",
		"keep_detached_requested",
	} {
		assert.Equal(t, false, got[field], "%s must be sent as false, not omitted", field)
	}
}

// The binary upload fields are sent only with a BINARY_UPLOAD_FAILED event, so any other event
// leaves them out rather than sending empty strings.
func TestSshTunnelEventEncodesBinaryUploadFailure(t *testing.T) {
	b, err := json.Marshal(SshTunnelEvent{})
	require.NoError(t, err)
	var got map[string]any
	require.NoError(t, json.Unmarshal(b, &got))
	assert.NotContains(t, got, "binary_upload_step")
	assert.NotContains(t, got, "binary_upload_error")

	b, err = json.Marshal(SshTunnelEvent{
		ErrorCategory:     SshTunnelErrorCategoryBinaryUploadFailed,
		BinaryUploadStep:  SshTunnelBinaryUploadStepUpload,
		BinaryUploadError: SshTunnelBinaryUploadErrorPermissionDenied,
	})
	require.NoError(t, err)
	got = nil
	require.NoError(t, json.Unmarshal(b, &got))
	assert.Equal(t, "UPLOAD", got["binary_upload_step"])
	assert.Equal(t, "PERMISSION_DENIED", got["binary_upload_error"])
}

// The teardown event's whole purpose is counting how often detached work is destroyed, so a
// "nothing was left behind" teardown has to arrive as false rather than as an absent field.
func TestSshTunnelTeardownEventEncodesFalseExplicitly(t *testing.T) {
	b, err := json.Marshal(SshTunnelTeardownEvent{})
	require.NoError(t, err)

	var got map[string]any
	require.NoError(t, json.Unmarshal(b, &got))

	for _, field := range []string{
		"keep_detached_requested",
		"had_detached_descendants_at_teardown",
	} {
		assert.Equal(t, false, got[field], "%s must be sent as false, not omitted", field)
	}
}

// Whatever the local ssh client probe could not observe is left out of the payload, so an
// unavailable value never arrives as an empty string that looks like a reported one.
func TestSshLocalClientOmitsUnavailableData(t *testing.T) {
	b, err := json.Marshal(SshTunnelEvent{})
	require.NoError(t, err)
	var got map[string]any
	require.NoError(t, json.Unmarshal(b, &got))
	assert.NotContains(t, got, "local_ssh_client")

	b, err = json.Marshal(SshSetupEvent{})
	require.NoError(t, err)
	assert.JSONEq(t, `{}`, string(b))

	b, err = json.Marshal(SshLocalClient{})
	require.NoError(t, err)
	assert.JSONEq(t, `{}`, string(b))
}

// Guards fields added later: a bool that can legitimately be false must not
// carry omitempty, or its false case arrives as NULL and cannot be counted.
func TestSshTunnelEventBoolFieldsOmitOmitempty(t *testing.T) {
	for _, typ := range []reflect.Type{
		reflect.TypeFor[SshTunnelEvent](),
		reflect.TypeFor[SshTunnelTeardownEvent](),
		reflect.TypeFor[SshSetupEvent](),
		reflect.TypeFor[SshLocalClient](),
	} {
		for field := range typ.Fields() {
			if field.Type.Kind() != reflect.Bool {
				continue
			}
			tag := field.Tag.Get("json")
			assert.NotContains(t, tag, "omitempty",
				"%s.%s has omitempty; a false value would be indistinguishable from not reported", typ.Name(), field.Name)
		}
	}
}

// The install-failure reason applies only to IDE_SSH_EXTENSION_INSTALL_FAILED events, so it is
// absent from every other event. This pins both that and its wire name.
func TestSshTunnelEventEncodesExtensionInstallFailure(t *testing.T) {
	b, err := json.Marshal(SshTunnelEvent{})
	require.NoError(t, err)
	assert.NotContains(t, string(b), "ssh_extension_install_failure")

	b, err = json.Marshal(SshTunnelEvent{SshExtensionInstallFailure: SshTunnelExtensionInstallFailureNetwork})
	require.NoError(t, err)
	assert.Contains(t, string(b), `"ssh_extension_install_failure":"NETWORK"`)
}

// The server-start failure step applies only to SERVER_START_TIMEOUT events, so it is absent from
// every other event. This pins both that and its wire name.
func TestSshTunnelEventEncodesServerStartFailure(t *testing.T) {
	b, err := json.Marshal(SshTunnelEvent{})
	require.NoError(t, err)
	assert.NotContains(t, string(b), "server_start_failure")

	b, err = json.Marshal(SshTunnelEvent{ServerStartFailure: SshTunnelServerStartFailureTaskStartTimeout})
	require.NoError(t, err)
	assert.Contains(t, string(b), `"server_start_failure":"TASK_START_TIMEOUT"`)
}
