package utils

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/direct/dstate"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/service/bundledeployments"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/databricks/databricks-sdk-go/service/pipelines"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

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

func TestWorthRetrying(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{
			name: "bad request",
			err:  &apierr.APIError{StatusCode: http.StatusBadRequest},
		},
		{
			name: "request timeout",
			err:  &apierr.APIError{StatusCode: http.StatusRequestTimeout},
			want: true,
		},
		{
			name: "rate limited",
			err:  &apierr.APIError{StatusCode: http.StatusTooManyRequests},
			want: true,
		},
		{
			name: "server error",
			err:  &apierr.APIError{StatusCode: http.StatusServiceUnavailable},
			want: true,
		},
		{
			name: "network failure",
			err:  &url.Error{Op: "Get", URL: "https://databricks.test", Err: errors.New("connection reset by peer")},
			want: true,
		},
		{
			name: "cut-off body",
			err:  fmt.Errorf("response body: %w", io.ErrUnexpectedEOF),
			want: true,
		},
		{
			name: "plain error",
			err:  errors.New("something failed"),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, worthRetrying(t.Context(), tt.err))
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

func TestKeepRecordedDeploymentID(t *testing.T) {
	saved := func(id string) dstate.ResourceEntry {
		return dstate.ResourceEntry{State: json.RawMessage(`{"deployment":{"kind":"BUNDLE","deployment_id":"` + id + `"}}`)}
	}
	newBundle := func(state map[string]dstate.ResourceEntry) *bundle.Bundle {
		b := &bundle.Bundle{Config: config.Root{Resources: config.Resources{
			Jobs: map[string]*resources.Job{
				"a": {JobSettings: jobs.JobSettings{Deployment: &jobs.JobDeployment{}}},
				"b": {JobSettings: jobs.JobSettings{Deployment: &jobs.JobDeployment{}}},
			},
			Pipelines: map[string]*resources.Pipeline{
				"p": {CreatePipeline: pipelines.CreatePipeline{Deployment: &pipelines.PipelineDeployment{}}},
			},
		}}}
		b.DeploymentBundle.StateDB.Data.State = state
		return b
	}

	t.Run("each resource keeps its own id; an unrecorded one takes the shared id", func(t *testing.T) {
		b := newBundle(map[string]dstate.ResourceEntry{
			"resources.jobs.a":      saved("one"),
			"resources.pipelines.p": saved("one"),
		})
		keepRecordedDeploymentID(t.Context(), b)
		assert.Equal(t, "one", b.Config.Resources.Jobs["a"].Deployment.DeploymentId)
		assert.Equal(t, "one", b.Config.Resources.Jobs["b"].Deployment.DeploymentId)
		assert.Equal(t, "one", b.Config.Resources.Pipelines["p"].Deployment.DeploymentId)
	})

	t.Run("distinct ids stay per resource and leave an unrecorded one empty", func(t *testing.T) {
		b := newBundle(map[string]dstate.ResourceEntry{
			"resources.jobs.a":      saved("one"),
			"resources.pipelines.p": saved("two"),
		})
		keepRecordedDeploymentID(t.Context(), b)
		assert.Equal(t, "one", b.Config.Resources.Jobs["a"].Deployment.DeploymentId)
		assert.Empty(t, b.Config.Resources.Jobs["b"].Deployment.DeploymentId)
		assert.Equal(t, "two", b.Config.Resources.Pipelines["p"].Deployment.DeploymentId)
	})
}
