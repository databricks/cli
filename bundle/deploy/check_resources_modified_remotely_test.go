package deploy

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/direct/dstate"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/exitcode"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/experimental/mocks"
	"github.com/databricks/databricks-sdk-go/service/dashboards"
	"github.com/databricks/databricks-sdk-go/service/genieagents"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func TestCheckResourcesModifiedRemotely(t *testing.T) {
	for _, resourceType := range []string{"dashboards", "genie_agents"} {
		kind := "dashboard"
		if resourceType == "genie_agents" {
			kind = "genie agent"
		}
		for _, testCase := range []struct {
			name         string
			baseline     string
			remoteEtag   string
			isPlan       bool
			force        bool
			removed      bool
			firstDeploy  bool
			getError     error
			wantSeverity diag.Severity
			wantSummary  string
			wantDetail   string
			// wantStatus is the exit status of a failing deploy; it defaults to exitcode.Failure.
			wantStatus int
		}{
			{
				name:       "unchanged",
				baseline:   "v1",
				remoteEtag: "v1",
			},
			{
				name:         "plan warns",
				baseline:     "v1",
				remoteEtag:   "v2",
				isPlan:       true,
				wantSeverity: diag.Warning,
				wantSummary:  "has been modified remotely",
			},
			{
				name:         "deploy refuses",
				baseline:     "v1",
				remoteEtag:   "v2",
				wantSeverity: diag.Error,
				wantSummary:  "has been modified remotely",
			},
			{
				name:     "force acknowledges drift",
				baseline: "v1",
				force:    true,
			},
			{
				name: "legacy state has no etag",
			},
			{
				name:        "first deployment",
				firstDeploy: true,
			},
			{
				name:     "removed resource",
				baseline: "v1",
				removed:  true,
			},
			{
				name:     "missing remote",
				baseline: "v1",
				getError: apierr.ErrResourceDoesNotExist,
			},
			{
				name:         "get failure",
				baseline:     "v1",
				getError:     errors.New("failure"),
				wantSeverity: diag.Error,
				wantSummary:  "failed to read etag for",
				wantDetail:   "failure",
			},
			{
				name:         "get failure from the service",
				baseline:     "v1",
				getError:     &apierr.APIError{StatusCode: 503, ErrorCode: "TEMPORARILY_UNAVAILABLE", Message: "unavailable"},
				wantSeverity: diag.Error,
				wantSummary:  "failed to read etag for",
				wantStatus:   exitcode.Transient,
			},
			{
				name:         "get failure during plan",
				baseline:     "v1",
				isPlan:       true,
				getError:     errors.New("failure"),
				wantSeverity: diag.Error,
				wantSummary:  "failed to read etag for",
				wantDetail:   "failure",
			},
			{
				name:         "remote omits etag",
				baseline:     "v1",
				wantSeverity: diag.Error,
				wantSummary:  "failed to read etag for",
				wantDetail:   "remote state etag is missing or empty",
			},
			{
				name:         "remote omits etag during plan",
				baseline:     "v1",
				isPlan:       true,
				wantSeverity: diag.Error,
				wantSummary:  "failed to read etag for",
				wantDetail:   "remote state etag is missing or empty",
			},
		} {
			t.Run(resourceType+"/"+testCase.name, func(t *testing.T) {
				bundleConfig := &bundle.Bundle{Config: config.Root{Bundle: config.Bundle{Force: testCase.force}}}
				name := "resource"
				if testCase.removed {
					name = "other"
				}
				if resourceType == "dashboards" {
					bundleConfig.Config.Resources.Dashboards = map[string]*resources.Dashboard{name: {}}
				} else {
					bundleConfig.Config.Resources.GenieAgents = map[string]*resources.GenieAgent{name: {}}
				}
				bundleConfig.Config.Resources.GenieSpaces = map[string]*resources.GenieSpace{"space": {}}
				key := "resources." + resourceType + ".resource"
				data := dstate.NewDatabase("lineage", 1)
				if !testCase.firstDeploy {
					state, err := json.Marshal(map[string]string{"etag": testCase.baseline})
					require.NoError(t, err)
					data.State[key] = dstate.ResourceEntry{ID: "id1", State: state}
				}
				data.State[key+".permissions"] = dstate.ResourceEntry{ID: "id1", State: json.RawMessage(`{"etag":"permissions"}`)}
				data.State["resources.genie_spaces.space"] = dstate.ResourceEntry{ID: "space-id", State: json.RawMessage(`{"etag":"space"}`)}
				data.State["resources.jobs.job"] = dstate.ResourceEntry{ID: "job-id", State: json.RawMessage(`{}`)}
				bundleConfig.DeploymentBundle.StateDB.OpenWithData(filepath.Join(t.TempDir(), "resources.json"), data)
				client := mocks.NewMockWorkspaceClient(t)
				if testCase.baseline != "" && !testCase.force && !testCase.removed && !testCase.firstDeploy {
					if resourceType == "dashboards" {
						client.GetMockLakeviewAPI().EXPECT().Get(mock.Anything, dashboards.GetDashboardRequest{DashboardId: "id1"}).
							Return(&dashboards.Dashboard{Etag: testCase.remoteEtag}, testCase.getError).Once()
					} else {
						client.GetMockGenieAgentsAPI().EXPECT().GetGenieAgent(mock.Anything, genieagents.GetGenieAgentRequest{Name: "agents/id1"}).
							Return(&genieagents.GenieAgent{Etag: testCase.remoteEtag}, testCase.getError).Once()
					}
				}
				bundleConfig.SetWorkpaceClient(client.WorkspaceClient)
				diagnostics := bundle.Apply(t.Context(), bundleConfig, CheckResourcesModifiedRemotely(testCase.isPlan))
				if testCase.wantSummary == "" {
					assert.Empty(t, diagnostics)
				} else {
					require.Len(t, diagnostics, 1)
					assert.Contains(t, diagnostics[0].Summary, testCase.wantSummary)
					assert.Contains(t, diagnostics[0].Summary, kind+` "resource"`)
					if testCase.wantDetail != "" {
						assert.Equal(t, testCase.wantDetail, diagnostics[0].Detail)
					}
					if testCase.wantSummary == "has been modified remotely" {
						assert.Equal(t, kind+` "resource" has been modified remotely`, diagnostics[0].Summary)
						assert.Contains(t, diagnostics[0].Detail, "These modifications are untracked and will be overwritten on deploy.")
						assert.Contains(t, diagnostics[0].Detail, "The remote modifications will be lost.")
					}
					assert.Equal(t, testCase.wantSeverity, diagnostics[0].Severity)
					assert.Equal(t, key, diagnostics[0].Paths[0].String())
					// The diagnostic points into the configuration, so only its cause keeps it from exiting as a usage
					// error.
					wantStatus := testCase.wantStatus
					if wantStatus == 0 {
						wantStatus = exitcode.Failure
					}
					require.Error(t, diagnostics[0].Err)
					assert.Equal(t, wantStatus, exitcode.FromError(diagnostics[0].Err))
				}
			})
		}
	}
}

func TestCheckResourcesModifiedRemotelyNoResources(t *testing.T) {
	assert.Empty(t, CheckResourcesModifiedRemotely(false).Apply(t.Context(), &bundle.Bundle{}))
}
