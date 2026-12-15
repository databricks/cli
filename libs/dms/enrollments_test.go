package dms

import (
	"net/http"
	"testing"

	"github.com/databricks/cli/libs/auth"
	"github.com/databricks/cli/libs/databrickscfg/profile"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const checkEnrollmentsPath = "/api/2.0/bundle/enrollments:check"

func enrollmentsClient(t *testing.T, server *testserver.Server) *databricks.WorkspaceClient {
	t.Helper()
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token"})
	require.NoError(t, err)
	return w
}

func TestCheckEnrollmentsOmitsUnknownFeatures(t *testing.T) {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)

	got, err := CheckEnrollments(t.Context(), enrollmentsClient(t, server), FeatureRecordHistoryAuto, "not_a_feature")
	require.NoError(t, err)
	assert.Equal(t, map[string]bool{FeatureRecordHistoryAuto: false}, got)
}

func TestCheckEnrollmentsSendsEachFeatureAsItsOwnParameter(t *testing.T) {
	server := testserver.New(t)
	var features []string
	server.Handle("GET", checkEnrollmentsPath, func(req testserver.Request) any {
		features = req.URL.Query()["features"]
		return map[string]any{"enrollments": map[string]bool{FeatureRecordHistoryAuto: true}}
	})

	got, err := CheckEnrollments(t.Context(), enrollmentsClient(t, server), FeatureRecordHistoryAuto, "another")
	require.NoError(t, err)
	assert.Equal(t, []string{FeatureRecordHistoryAuto, "another"}, features)
	assert.Equal(t, map[string]bool{FeatureRecordHistoryAuto: true}, got)
}

func TestCheckEnrollmentsWithNoFeaturesMakesNoRequest(t *testing.T) {
	server := testserver.New(t)
	server.Handle("GET", checkEnrollmentsPath, func(testserver.Request) any {
		t.Error("unexpected request")
		return nil
	})

	got, err := CheckEnrollments(t.Context(), enrollmentsClient(t, server))
	require.NoError(t, err)
	assert.Empty(t, got)
}

func checkEnrollmentsWorkspaceIDHeader(t *testing.T, workspaceID string) []string {
	t.Helper()
	server := testserver.New(t)
	var header []string
	server.Handle("GET", checkEnrollmentsPath, func(req testserver.Request) any {
		header = req.Headers.Values("X-Databricks-Workspace-Id")
		return map[string]any{"enrollments": map[string]bool{FeatureRecordHistoryAuto: true}}
	})

	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token", WorkspaceID: workspaceID})
	require.NoError(t, err)
	// CheckEnrollments relies on the CLI's client constructors, such as the bundle's
	// Workspace.Client, to clear "none"; bundle/config's tests cover that they do.
	auth.StripWorkspaceIDNone(w.Config)
	got, err := CheckEnrollments(t.Context(), w, FeatureRecordHistoryAuto)
	require.NoError(t, err)
	assert.Equal(t, map[string]bool{FeatureRecordHistoryAuto: true}, got)
	return header
}

func TestCheckEnrollmentsSendsTheWorkspaceID(t *testing.T) {
	assert.Equal(t, []string{"1234567890"}, checkEnrollmentsWorkspaceIDHeader(t, "1234567890"))
}

func TestCheckEnrollmentsLeavesOutTheNoneWorkspaceID(t *testing.T) {
	assert.Empty(t, checkEnrollmentsWorkspaceIDHeader(t, profile.WorkspaceIDNone))
}

func TestCheckEnrollmentsReturnsTheServiceError(t *testing.T) {
	server := testserver.New(t)
	server.Handle("GET", checkEnrollmentsPath, func(testserver.Request) any {
		return testserver.Response{
			StatusCode: http.StatusForbidden,
			Headers:    map[string][]string{"Content-Type": {"application/json"}},
			Body:       map[string]string{"error_code": "PERMISSION_DENIED", "message": "not opted in"},
		}
	})

	_, err := CheckEnrollments(t.Context(), enrollmentsClient(t, server), FeatureRecordHistoryAuto)
	assert.ErrorIs(t, err, apierr.ErrPermissionDenied)
}
