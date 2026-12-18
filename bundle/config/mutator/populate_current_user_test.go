package mutator

import (
	"testing"
	"time"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/libs/cache"
	"github.com/databricks/cli/libs/httptransport"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	sdkconfig "github.com/databricks/databricks-sdk-go/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newCurrentUserTestClient builds a workspace client the way the bundle's
// workspace client is built, with the health-checked transport that repeats a
// failing read.
func newCurrentUserTestClient(t *testing.T, host string) *databricks.WorkspaceClient {
	cfg := &sdkconfig.Config{
		Host:  host,
		Token: testserver.UserNameTokenPrefix + "test",
	}
	cfg.HTTPTransport = httptransport.HealthChecked(cfg.InsecureSkipVerify)
	httptransport.RetryReads(cfg)

	w, err := databricks.NewWorkspaceClient((*databricks.Config)(cfg))
	require.NoError(t, err)
	return w
}

// setupCurrentUserTest returns a bundle wired to a fresh test server and the
// server, with the user cache writing to a temporary directory. The bundle
// measures the identity/me call, as a deploy does; the test that covers the
// field left unset turns it off again.
func setupCurrentUserTest(t *testing.T) (*bundle.Bundle, *testserver.Server) {
	t.Setenv("DATABRICKS_CACHE_DIR", t.TempDir())

	server := testserver.New(t)
	w := newCurrentUserTestClient(t, server.URL)

	b := &bundle.Bundle{}
	b.Config.Workspace.Host = server.URL
	b.SetWorkpaceClient(w)
	b.Cache = cache.NewCache(t.Context(), "user", 30*time.Minute, &b.Metrics)
	b.MeasureIdentityMe = true
	return b, server
}

func TestPopulateCurrentUserRecordsScimRead(t *testing.T) {
	b, server := setupCurrentUserTest(t)
	testserver.AddDefaultHandlers(server)

	diags := bundle.Apply(t.Context(), b, PopulateCurrentUser())
	require.NoError(t, diags.Error())
	require.NotNil(t, b.Config.Workspace.CurrentUser)

	// The read went to the service, so the deploy measuring it starts the
	// identity/me shadow call after the lineage is attached.
	assert.True(t, b.CurrentUserReadFromSCIM)
}

func TestPopulateCurrentUserCacheHitRecordsNothing(t *testing.T) {
	t.Setenv("DATABRICKS_CACHE_ENABLED", "true")
	b, server := setupCurrentUserTest(t)
	testserver.AddDefaultHandlers(server)

	diags := bundle.Apply(t.Context(), b, PopulateCurrentUser())
	require.NoError(t, diags.Error())
	assert.True(t, b.CurrentUserReadFromSCIM)

	// A second bundle with the same fingerprint hits the cache: it records no
	// read, even with the measurement on.
	b2 := &bundle.Bundle{}
	b2.Config.Workspace.Host = b.Config.Workspace.Host
	b2.SetWorkpaceClient(b.WorkspaceClient(t.Context()))
	b2.Cache = cache.NewCache(t.Context(), "user", 30*time.Minute, &b2.Metrics)
	b2.MeasureIdentityMe = true

	diags = bundle.Apply(t.Context(), b2, PopulateCurrentUser())
	require.NoError(t, diags.Error())
	require.NotNil(t, b2.Config.Workspace.CurrentUser)

	assert.False(t, b2.CurrentUserReadFromSCIM)
}

func TestPopulateCurrentUserWithoutMeasureRecordsNothing(t *testing.T) {
	// Commands other than deploy never read the outcome, so their current-user
	// read records nothing for a measurement to cover.
	b, server := setupCurrentUserTest(t)
	b.MeasureIdentityMe = false
	testserver.AddDefaultHandlers(server)

	diags := bundle.Apply(t.Context(), b, PopulateCurrentUser())
	require.NoError(t, diags.Error())
	require.NotNil(t, b.Config.Workspace.CurrentUser)

	assert.False(t, b.CurrentUserReadFromSCIM)
}
