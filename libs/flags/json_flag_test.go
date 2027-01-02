package flags

import (
	"errors"
	"io"
	"os"
	"path"
	"slices"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestJsonFlagValidate(t *testing.T) {
	var unset JsonFlag
	assert.NoError(t, unset.Validate())

	var valid JsonFlag
	require.NoError(t, valid.Set(`{"job_id": 18000000000000000123}`))
	assert.NoError(t, valid.Validate())

	var invalid JsonFlag
	require.NoError(t, invalid.Set(`{"a": 1,}`))
	assert.EqualError(t, invalid.Validate(), "error decoding JSON at (inline):1:8: invalid character ',' looking for beginning of value")
}

func TestJsonFlagEmpty(t *testing.T) {
	var body JsonFlag

	var request any
	diags := body.Unmarshal(&request)

	assert.Equal(t, "JSON (0 bytes)", body.String())
	assert.NoError(t, diags.Error())
	assert.Empty(t, diags)
	assert.Nil(t, request)
}

func TestJsonFlagEmptyValue(t *testing.T) {
	var body JsonFlag

	err := body.Set("")
	assert.EqualError(t, err, "expected inline JSON or @path/to/file, got an empty string")
}

func TestJsonFlagInline(t *testing.T) {
	var body JsonFlag

	err := body.Set(`{"foo": "bar"}`)
	assert.NoError(t, err)

	var request any
	diags := body.Unmarshal(&request)
	assert.NoError(t, diags.Error())
	assert.Empty(t, diags)

	assert.Equal(t, "JSON (14 bytes)", body.String())
	assert.Equal(t, map[string]any{"foo": "bar"}, request)
}

func TestJsonFlagError(t *testing.T) {
	var body JsonFlag

	err := body.Set(`{"foo":`)
	assert.NoError(t, err)

	var request any
	diags := body.Unmarshal(&request)
	assert.EqualError(t, diags.Error(), "error decoding JSON at (inline):1:8: unexpected end of JSON input")
	assert.Equal(t, "JSON (7 bytes)", body.String())
}

func TestJsonFlagFile(t *testing.T) {
	var body JsonFlag
	var request any

	var fpath string
	payload := []byte(`{"foo": "bar"}`)

	{
		f, err := os.Create(path.Join(t.TempDir(), "file"))
		require.NoError(t, err)
		_, err = f.Write(payload)
		require.NoError(t, err)
		f.Close()
		fpath = f.Name()
	}

	err := body.Set("@" + fpath)
	require.NoError(t, err)

	diags := body.Unmarshal(&request)
	assert.NoError(t, diags.Error())
	assert.Empty(t, diags)

	assert.Equal(t, map[string]any{"foo": "bar"}, request)
}

const jsonData = `
{
    "job_id": 123,
    "new_settings": {
        "name": "new job",
        "email_notifications": {
            "on_start": [],
            "on_success": [],
            "on_failure": []
        },
        "notification_settings": {
            "no_alert_for_canceled_runs": false
        },
        "timeout_seconds": 0,
        "max_concurrent_runs": 1,
        "tasks": [
            {
                "task_key": "new task",
                "email_notifications": {},
                "notification_settings": {},
                "timeout_seconds": 0,
                "max_retries": 0,
                "min_retry_interval_millis": 0,
                "retry_on_timeout": "true"
            }
        ]
    }
}
`

// countingReader counts reads, to show when "@-" reads its input.
type countingReader struct {
	io.Reader
	reads int
}

func (r *countingReader) Read(p []byte) (int, error) {
	r.reads++
	return r.Reader.Read(p)
}

func TestJsonFlagStdin(t *testing.T) {
	in := &countingReader{Reader: strings.NewReader(`{"foo": "bar"}`)}
	var body JsonFlag
	require.NoError(t, body.Set("@-"))
	body.SetStdin(in)
	// Reading is deferred to the first use, so --help and completion don't
	// wait for EOF.
	assert.Zero(t, in.reads)

	var request any
	diags := body.Unmarshal(&request)
	assert.NoError(t, diags.Error())
	assert.Equal(t, map[string]any{"foo": "bar"}, request)
	raw, err := body.Raw()
	require.NoError(t, err)
	assert.Equal(t, []byte(`{"foo": "bar"}`), raw)
	assert.NoError(t, body.Validate())
}

func TestJsonFlagStdinReplacedByLaterValue(t *testing.T) {
	var body JsonFlag
	body.SetStdin(strings.NewReader(`{"from": "stdin"}`))
	require.NoError(t, body.Set("@-"))
	require.NoError(t, body.Set(`{"from": "inline"}`))
	raw, err := body.Raw()
	require.NoError(t, err)
	assert.Equal(t, []byte(`{"from": "inline"}`), raw)
}

func TestJsonFlagStdinReadError(t *testing.T) {
	in := &countingReader{Reader: iotest.ErrReader(errors.New("boom"))}
	var body JsonFlag
	body.SetStdin(in)
	require.NoError(t, body.Set("@-"))
	assert.EqualError(t, body.Validate(), "read stdin: boom")
	// The failed read is sticky: Raw and Unmarshal report it without reading again.
	_, err := body.Raw()
	assert.EqualError(t, err, "read stdin: boom")
	var request any
	assert.EqualError(t, body.Unmarshal(&request).Error(), "read stdin: boom")
	assert.Equal(t, 1, in.reads)
}

func TestJsonFlagStdinReadErrorFromRaw(t *testing.T) {
	var body JsonFlag
	body.SetStdin(iotest.ErrReader(errors.New("boom")))
	require.NoError(t, body.Set("@-"))
	raw, err := body.Raw()
	assert.EqualError(t, err, "read stdin: boom")
	assert.Nil(t, raw)
}

func TestRejectWrappedJSONStdinReadError(t *testing.T) {
	var body JsonFlag
	body.SetStdin(iotest.ErrReader(errors.New("boom")))
	require.NoError(t, body.Set("@-"))
	assert.EqualError(t, body.RejectWrappedJSON("role", ""), "read stdin: boom")
}

func TestJsonUnmarshalForRequest(t *testing.T) {
	var body JsonFlag

	var r jobs.ResetJob
	err := body.Set(jsonData)
	require.NoError(t, err)

	diags := body.Unmarshal(&r)
	assert.NoError(t, diags.Error())
	assert.Empty(t, diags)

	assert.Equal(t, int64(123), r.JobId)
	assert.Equal(t, "new job", r.NewSettings.Name)
	assert.Equal(t, 0, r.NewSettings.TimeoutSeconds)
	assert.Equal(t, 1, r.NewSettings.MaxConcurrentRuns)
	assert.Len(t, r.NewSettings.Tasks, 1)
	assert.Equal(t, "new task", r.NewSettings.Tasks[0].TaskKey)
	assert.Equal(t, 0, r.NewSettings.Tasks[0].TimeoutSeconds)
	assert.Equal(t, 0, r.NewSettings.Tasks[0].MaxRetries)
	assert.Equal(t, 0, r.NewSettings.Tasks[0].MinRetryIntervalMillis)
	assert.True(t, r.NewSettings.Tasks[0].RetryOnTimeout)
}

const incorrectJsonData = `{
    "job_id": 123,
    "settings": {
        "name": "new job",
        "email_notifications": {
            "on_start": [],
            "on_success": [],
            "on_failure": []
        },
        "notification_settings": {
            "no_alert_for_skipped_runs": true,
            "no_alert_for_canceled_runs": true
        },
        "timeout_seconds": {},
        "max_concurrent_runs": {},
        "tasks": [
            {
                "task_key": "new task",
                "email_notifications": {},
                "notification_settings": {},
                "timeout_seconds": 0,
                "max_retries": 0,
                "min_retry_interval_millis": 0,
                "retry_on_timeout": "true"
            }
        ]
    }
}
`

func TestJsonUnmarshalRequestMismatch(t *testing.T) {
	var body JsonFlag

	var r jobs.ResetJob
	err := body.Set(incorrectJsonData)
	require.NoError(t, err)

	diags := body.Unmarshal(&r)
	assert.NoError(t, diags.Error())
	assert.NotEmpty(t, diags)

	assert.Contains(t, diags, diag.Diagnostic{
		Severity: diag.Warning,
		Summary:  "unknown field: settings",
		Locations: []diag.Location{
			{
				File:   "(inline)",
				Line:   3,
				Column: 6,
			},
		},
		Paths: []*structpath.PathNode{nil},
	})
}

const wrontTypeJsonData = `{
    "job_id": 123,
    "new_settings": {
        "name": "new job",
        "email_notifications": {
            "on_start": [],
            "on_success": [],
            "on_failure": []
        },
        "notification_settings": {
            "no_alert_for_skipped_runs": true,
            "no_alert_for_canceled_runs": true
        },
        "timeout_seconds": "wrong_type",
        "max_concurrent_runs": {},
        "tasks": [
            {
                "task_key": "new task",
                "email_notifications": {},
                "notification_settings": {},
                "timeout_seconds": 0,
                "max_retries": 0,
                "min_retry_interval_millis": 0,
                "retry_on_timeout": "true"
            }
        ]
    }
}
`

func TestJsonUnmarshalWrongTypeReportsCorrectLocation(t *testing.T) {
	var body JsonFlag

	var r jobs.ResetJob
	err := body.Set(`{
    "job_id": [1, 2, 3]
}
`)
	require.NoError(t, err)

	diags := body.Unmarshal(&r)
	assert.NoError(t, diags.Error())
	assert.NotEmpty(t, diags)

	assert.Contains(t, diags, diag.Diagnostic{
		Severity: diag.Warning,
		Summary:  "expected int, found sequence",
		Locations: []diag.Location{
			{
				File:   "(inline)",
				Line:   2,
				Column: 15,
			},
		},
		Paths: structpath.NewPathSlice("job_id"),
	})
}

func TestJsonUnmarshalArrayInsteadOfIntReportsCorrectLocation(t *testing.T) {
	var body JsonFlag

	var r jobs.ResetJob
	err := body.Set(wrontTypeJsonData)
	require.NoError(t, err)

	diags := body.Unmarshal(&r)
	assert.NoError(t, diags.Error())
	assert.NotEmpty(t, diags)

	assert.Contains(t, diags, diag.Diagnostic{
		Severity: diag.Warning,
		Summary:  "cannot parse \"wrong_type\" as an integer",
		Locations: []diag.Location{
			{
				File:   "(inline)",
				Line:   14,
				Column: 40,
			},
		},
		Paths: structpath.NewPathSlice("new_settings", "timeout_seconds"),
	})
}

func TestJsonUnmarshalForRequestWithForceSendFields(t *testing.T) {
	var body JsonFlag

	var r jobs.ResetJob
	err := body.Set(jsonData)
	require.NoError(t, err)

	diags := body.Unmarshal(&r)
	assert.NoError(t, diags.Error())
	assert.Empty(t, diags)

	assert.False(t, r.NewSettings.NotificationSettings.NoAlertForSkippedRuns)
	assert.False(t, r.NewSettings.NotificationSettings.NoAlertForCanceledRuns)
	assert.NotContains(t, r.NewSettings.NotificationSettings.ForceSendFields, "NoAlertForSkippedRuns")
	assert.Contains(t, r.NewSettings.NotificationSettings.ForceSendFields, "NoAlertForCanceledRuns")
}

func TestRejectWrappedJSON(t *testing.T) {
	tests := []struct {
		name     string
		raw      string
		outerKey string
		wantErr  string
	}{
		{name: "empty body passes", raw: "", outerKey: "role"},
		{name: "non-object body passes", raw: `"not-an-object"`, outerKey: "role"},
		{name: "object without outer key passes", raw: `{"spec":{"foo":"bar"}}`, outerKey: "role"},
		{name: "object with outer key rejected", raw: `{"role":{"spec":{"foo":"bar"}}}`, outerKey: "role", wantErr: `should NOT be wrapped`},
		{name: "object with outer key plus siblings still rejected", raw: `{"role":{},"other":1}`, outerKey: "role", wantErr: `should NOT be wrapped`},
		{name: "outer key differs from body's outer", raw: `{"branch":{}}`, outerKey: "role"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var jf JsonFlag
			if tt.raw != "" {
				require.NoError(t, jf.Set(tt.raw))
			}
			err := jf.RejectWrappedJSON(tt.outerKey, "")
			if tt.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.wantErr)
				return
			}
			assert.NoError(t, err)
		})
	}
}

func TestRejectWrappedJSONIncludesExample(t *testing.T) {
	var jf JsonFlag
	require.NoError(t, jf.Set(`{"role":{}}`))
	err := jf.RejectWrappedJSON("role", "databricks postgres create-role --json '{\"spec\":{}}'")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Example:")
	assert.Contains(t, err.Error(), `--json '{"spec":{}}'`)
}

func TestJsonFlagScalarOfTheWrongKind(t *testing.T) {
	var body JsonFlag
	require.NoError(t, body.Set(`null`))

	var request string
	diags := body.Unmarshal(&request)
	require.True(t, diags.HasError())
	errs := slices.DeleteFunc(diags, func(d diag.Diagnostic) bool { return d.Severity != diag.Error })
	require.Len(t, errs, 1)
	assert.Equal(t, "Invalid command input", errs[0].Summary)
	assert.Equal(t, "expected JSON string, received nil", errs[0].Detail)
}
