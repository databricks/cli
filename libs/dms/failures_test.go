package dms

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"testing"

	"github.com/databricks/cli/libs/telemetry/protos"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/stretchr/testify/assert"
)

func TestFailuresClassifyTheError(t *testing.T) {
	apiErr := &apierr.APIError{
		ErrorCode:  "INVALID_PARAMETER_VALUE",
		StatusCode: 400,
		Message:    "workspace_info.root_path must not have a trailing slash",
	}
	tests := []struct {
		name string
		err  error
		want protos.DeploymentHistoryError
	}{
		{
			name: "api error keeps the service's message",
			err:  fmt.Errorf("failed to create deployment: %w", apiErr),
			want: protos.DeploymentHistoryError{ErrorCode: "INVALID_PARAMETER_VALUE", HTTPStatus: 400, ErrorMessage: apiErr.Message},
		},
		{
			name: "api error code the enum does not name",
			err:  &apierr.APIError{ErrorCode: "INJECTED", StatusCode: 500, Message: "Fault injected by test."},
			want: protos.DeploymentHistoryError{ErrorCode: protos.DeploymentHistoryErrorCodeOtherAPI, HTTPStatus: 500, ErrorMessage: "Fault injected by test."},
		},
		{
			name: "timeout",
			err:  &url.Error{Op: "Get", URL: "https://host/api", Err: context.DeadlineExceeded},
			want: protos.DeploymentHistoryError{ErrorCode: protos.DeploymentHistoryErrorCodeTimeout, ErrorMessage: `Get "https://host/api": context deadline exceeded`},
		},
		{
			name: "canceled",
			err:  fmt.Errorf("upload: %w", context.Canceled),
			want: protos.DeploymentHistoryError{ErrorCode: protos.DeploymentHistoryErrorCodeCanceled, ErrorMessage: "upload: context canceled"},
		},
		{
			name: "transport",
			err:  &url.Error{Op: "Post", URL: "https://host/api", Err: errors.New("connection reset by peer")},
			want: protos.DeploymentHistoryError{ErrorCode: protos.DeploymentHistoryErrorCodeTransport, ErrorMessage: `Post "https://host/api": connection reset by peer`},
		},
		{
			name: "anything else",
			err:  errors.New("serialized state is too large"),
			want: protos.DeploymentHistoryError{ErrorCode: protos.DeploymentHistoryErrorCodeClient, ErrorMessage: "serialized state is too large"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var f Failures
			f.Record(protos.DeploymentHistoryOperationCreateDeployment, tt.err, true)
			tt.want.Operation = protos.DeploymentHistoryOperationCreateDeployment
			tt.want.Fatal = true
			assert.Equal(t, []protos.DeploymentHistoryError{tt.want}, f.Entries())
		})
	}
}

func TestFailuresIgnoreNoError(t *testing.T) {
	var f Failures
	f.Record(protos.DeploymentHistoryOperationCreateVersion, nil, false)
	assert.Empty(t, f.Entries())

	var none *Failures
	none.Record(protos.DeploymentHistoryOperationCreateVersion, errors.New("x"), false)
	assert.Nil(t, none.Entries())
}

func TestFailuresKeepOtherCallsOverUploadsWhenFull(t *testing.T) {
	var f Failures
	f.Record(protos.DeploymentHistoryOperationCreateVersion, errors.New("first"), false)
	for i := range maxFailures + 5 {
		f.Record(protos.DeploymentHistoryOperationRecordOperation, fmt.Errorf("upload %d", i), false)
	}
	entries := f.Entries()
	assert.Len(t, entries, maxFailures)
	assert.Equal(t, "upload 18", entries[maxFailures-1].ErrorMessage, "uploads past the cap are dropped")

	// A call other than an upload still gets in, in place of the latest upload.
	f.Record(protos.DeploymentHistoryOperationCompleteVersion, errors.New("last"), false)
	entries = f.Entries()
	assert.Len(t, entries, maxFailures)
	assert.Equal(t, "first", entries[0].ErrorMessage)
	assert.Equal(t, "upload 17", entries[maxFailures-2].ErrorMessage)
	assert.Equal(t, protos.DeploymentHistoryOperationCompleteVersion, entries[maxFailures-1].Operation)

	// Once only other calls are left there is nothing to give way.
	var full Failures
	for i := range maxFailures + 1 {
		full.Record(protos.DeploymentHistoryOperationGetDeployment, fmt.Errorf("get %d", i), false)
	}
	assert.Len(t, full.Entries(), maxFailures)
	assert.Equal(t, "get 19", full.Entries()[maxFailures-1].ErrorMessage)
}
