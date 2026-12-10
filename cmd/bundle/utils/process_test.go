package utils

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/databricks/cli/libs/dms"
	"github.com/databricks/cli/libs/telemetry/protos"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/service/bundledeployments"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCheckAutoEnrollmentGivesUpAfterTheTimeout(t *testing.T) {
	server := testserver.New(t)
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	server.Handle("GET", "/api/2.0/bundle/enrollments:check", func(testserver.Request) any {
		select {
		case entered <- struct{}{}:
		default:
		}
		<-release
		return map[string]any{"enrollments": map[string]bool{dms.FeatureRecordHistoryAuto: true}}
	})
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token"})
	require.NoError(t, err)

	result := checkAutoEnrollment(t.Context(), w, time.Second)
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the check never reached the server")
	}
	// The handler is still blocked, so only the timeout can have produced an answer.
	choice := <-result
	assert.False(t, choice.enabled)
	assert.Equal(t, protos.DeploymentHistoryCheckTimeout, choice.check)
	assert.ErrorIs(t, choice.err, context.DeadlineExceeded)
}

func TestCheckAutoEnrollmentReportsHowItDecided(t *testing.T) {
	tests := []struct {
		name      string
		status    int
		body      any
		enabled   bool
		check     protos.DeploymentHistoryCheck
		wantError bool
	}{
		{
			name:    "enrolled",
			status:  http.StatusOK,
			body:    map[string]any{"enrollments": map[string]bool{dms.FeatureRecordHistoryAuto: true}},
			enabled: true,
			check:   protos.DeploymentHistoryCheckEnrolled,
		},
		{
			name:   "not enrolled",
			status: http.StatusOK,
			body:   map[string]any{"enrollments": map[string]bool{}},
			check:  protos.DeploymentHistoryCheckNotEnrolled,
		},
		{
			name:   "workspace not in the preview",
			status: http.StatusForbidden,
			body:   map[string]string{"error_code": "PERMISSION_DENIED", "message": "not opted in"},
			check:  protos.DeploymentHistoryCheckNotInPreview,
		},
		{
			name:   "service not in the region",
			status: http.StatusNotFound,
			body:   map[string]string{"error_code": "NOT_FOUND", "message": "no such route"},
			check:  protos.DeploymentHistoryCheckDMSNotAvailable,
		},
		{
			name:      "unexpected failure",
			status:    http.StatusBadRequest,
			body:      map[string]string{"error_code": "INVALID_PARAMETER_VALUE", "message": "bad"},
			check:     protos.DeploymentHistoryCheckError,
			wantError: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := testserver.New(t)
			server.Handle("GET", "/api/2.0/bundle/enrollments:check", func(testserver.Request) any {
				return testserver.Response{
					StatusCode: tt.status,
					Headers:    map[string][]string{"Content-Type": {"application/json"}},
					Body:       tt.body,
				}
			})
			w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token"})
			require.NoError(t, err)

			choice := <-checkAutoEnrollment(t.Context(), w, 10*time.Second)
			assert.Equal(t, tt.enabled, choice.enabled)
			assert.Equal(t, tt.check, choice.check)
			if tt.wantError {
				assert.Error(t, choice.err)
			} else {
				assert.NoError(t, choice.err)
			}
		})
	}
}

func TestIsNewerVersion(t *testing.T) {
	tests := []struct {
		name    string
		state   string
		current string
		want    bool
	}{
		{"state newer major", "1.0.0", "0.300.0", true},
		{"state newer minor", "0.301.0", "0.300.0", true},
		{"state newer patch", "0.300.1", "0.300.0", true},
		{"same version", "0.300.0", "0.300.0", false},
		{"state older", "0.299.0", "0.300.0", false},
		// A dev build is built from main, so its version is the next release with a
		// -dev prerelease: newer than the last release, older than the release it
		// will become. Deploying with a dev build after a state written by the last
		// release is the normal case for a CLI developer and must not warn.
		{"state from last release, dev current", "0.300.0", "0.301.0-dev+abc123", false},
		// A released CLI reading a state written by a dev build of the same upcoming
		// release does warn: that build may have written fields this CLI lacks.
		{"dev state, released current", "0.301.0-dev+abc123", "0.300.0", true},
		// A prerelease sorts below its own release per semver.
		{"prerelease below release", "0.300.0-rc1", "0.300.0", false},
		{"release above prerelease", "0.300.0", "0.300.0-rc1", true},
		// Missing or malformed data must never produce a warning.
		{"empty state version", "", "0.300.0", false},
		{"empty current version", "0.300.0", "", false},
		{"malformed state version", "not-a-version", "0.300.0", false},
		{"malformed current version", "0.300.0", "not-a-version", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, isNewerVersion(tt.state, tt.current))
		})
	}
}

func TestParseLastVersionID(t *testing.T) {
	tests := []struct {
		name       string
		deployment *bundledeployments.Deployment
		want       int
		wantErr    bool
	}{
		{"nil deployment", nil, 0, false},
		{"empty version", &bundledeployments.Deployment{}, 0, false},
		{"version zero", &bundledeployments.Deployment{LastVersionId: "0"}, 0, false},
		{"valid version", &bundledeployments.Deployment{LastVersionId: "7"}, 7, false},
		{"invalid version", &bundledeployments.Deployment{LastVersionId: "abc"}, 0, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseLastVersionID(tt.deployment)
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}
