package testserver_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go/service/ml"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWorkspaceSnapshot(t *testing.T) {
	s := testserver.New(t)
	token := testserver.UserNameTokenPrefix + "snapshot"
	other := testserver.UserNameTokenPrefix + "other"
	s.Handle("POST", "/api/2.0/items", func(req testserver.Request) any {
		req.Workspace.Experiments["x"] = ml.GetExperimentResponse{Experiment: &ml.Experiment{Name: "x"}}
		return map[string]string{}
	})
	req, err := http.NewRequest(http.MethodPost, s.URL+"/api/2.0/items", strings.NewReader("{}"))
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	resp.Body.Close()

	snapshot, err := s.WorkspaceSnapshot(token)
	require.NoError(t, err)
	assert.Contains(t, string(snapshot), `"Experiments":{"x":{"experiment":{"name":"x"}}}`)
	otherSnapshot, err := s.WorkspaceSnapshot(other)
	require.NoError(t, err)
	assert.Contains(t, string(otherSnapshot), `"Experiments":{}`)
	_, err = s.WorkspaceSnapshot("")
	assert.Error(t, err)
}
